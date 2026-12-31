package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	creationreader "github.com/darkspinnet/darkspin/content/creation"
	contentsqlite "github.com/darkspinnet/darkspin/content/sqlite"
	"github.com/darkspinnet/darkspin/server/modprofile"
	sporenetsqlite "github.com/darkspinnet/darkspin/server/sporenet/sqlite"
)

type ModCreature struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	IsPersonal bool   `json:"isPersonal"`
}

type modState struct {
	userPath  string
	creations []creationreader.Creation
}

type ModHero struct {
	Noun         uint32  `json:"noun"`
	Name         string  `json:"name"`
	PortraitURL  string  `json:"portraitUrl"`
	Category     string  `json:"category"`
	NounName     string  `json:"nounName"`
	NominalScale float64 `json:"nominalScale"`
	TargetExtent float64 `json:"targetExtent"`
}

type ModBinding struct {
	HeroNoun   uint32 `json:"heroNoun"`
	CreationID string `json:"creationId"`
}

type ModConfiguration struct {
	SporePath   string        `json:"sporePath"`
	Creatures   []ModCreature `json:"creatures"`
	Heroes      []ModHero     `json:"heroes"`
	Bindings    []ModBinding  `json:"bindings"`
	SourceError string        `json:"sourceError"`
}

type ModProfileRequest struct {
	LoginName         string       `json:"loginName"`
	AvatarID          uint32       `json:"avatarId"`
	IsTutorialSkipped bool         `json:"isTutorialSkipped"`
	IsNew             bool         `json:"isNew"`
	IsResyncRequested bool         `json:"isResyncRequested"`
	Bindings          []ModBinding `json:"bindings"`
}

func modRuntimePath(paths *spinnerPathSet) string { return filepath.Join(paths.runtimePath, "mod") }
func modDatabasePath(paths *spinnerPathSet) string {
	return filepath.Join(modRuntimePath(paths), "saves", "mod.db")
}

func (a *App) modPaths() (*spinnerPathSet, error) {
	base, err := executableDirectory()
	if err != nil {
		return nil, fmt.Errorf("modBase: %w", err)
	}
	paths, err := resolveSpinnerPaths(base)
	if err != nil {
		return nil, fmt.Errorf("modPaths: %w", err)
	}
	return paths, nil
}

func (a *App) modContext() context.Context {
	a.mu.Lock()
	ctx := a.lifecycleCtx
	a.mu.Unlock()
	if ctx == nil {
		return context.TODO()
	}
	return ctx
}

func detectSporeInstallation() string {
	libraries := discoverSteamRoots()
	for _, root := range append([]string(nil), libraries...) {
		payload, err := os.ReadFile(filepath.Join(root, "steamapps", "libraryfolders.vdf"))
		if err != nil {
			continue
		}
		libraries = append(libraries, parseSteamLibraryRoots(payload)...)
	}
	for _, library := range libraries {
		root, err := creationreader.Installation(filepath.Join(library, "steamapps", "common", "Spore"))
		if err == nil {
			return root
		}
	}
	return ""
}

// GetModConfiguration uses the same installation as the addon list and game.
func (a *App) GetModConfiguration(loginName string) (ModConfiguration, error) {
	a.serverMu.Lock()
	defer a.serverMu.Unlock()
	if !a.isSporeActive() {
		return ModConfiguration{}, errors.New("Spore addon is inactive")
	}
	a.modMu.Lock()
	defer a.modMu.Unlock()
	paths, err := a.modPaths()
	if err != nil {
		return ModConfiguration{}, fmt.Errorf("modResolve: %w", err)
	}
	settings, err := readLauncherSettings(paths.configPath)
	if err != nil {
		return ModConfiguration{}, fmt.Errorf("modSettings: %w", err)
	}
	configuration := ModConfiguration{SporePath: detectAddon(paths, settings).SporePath, Creatures: []ModCreature{}, Heroes: []ModHero{}, Bindings: []ModBinding{}}
	if configuration.SporePath != "" {
		creations, scanErr := a.scanModCreations(configuration.SporePath)
		if scanErr != nil {
			configuration.SourceError = scanErr.Error()
		}
		for _, creation := range creations {
			configuration.Creatures = append(configuration.Creatures, ModCreature{ID: creation.ID, Name: creation.Name, IsPersonal: creation.IsPersonal})
		}
	}
	configuration.Heroes, err = a.modHeroes(paths)
	if err != nil {
		return configuration, fmt.Errorf("heroList: %w", err)
	}
	ctx := a.modContext()
	repository, err := a.openProfileRepositoryAt(ctx, paths.userPath)
	if err != nil {
		return ModConfiguration{}, fmt.Errorf("profileOpen: %w", err)
	}
	defer a.closeModRepository(repository)
	record, err := repository.LoadByLoginName(ctx, loginName)
	if err != nil {
		return ModConfiguration{}, fmt.Errorf("profileLoad: %w", err)
	}
	bindings, err := modprofile.Bindings(record)
	if err != nil {
		return ModConfiguration{}, fmt.Errorf("profileBindings: %w", err)
	}
	for _, binding := range bindings {
		configuration.Bindings = append(configuration.Bindings, ModBinding{HeroNoun: binding.HeroNoun, CreationID: binding.CreationID})
	}
	return configuration, nil
}

func (a *App) scanModCreations(root string) ([]creationreader.Creation, error) {
	validated, err := creationreader.Installation(root)
	if err != nil {
		return nil, fmt.Errorf("sporeSource: %w", err)
	}
	creations, err := creationreader.Scan(a.modContext(), validated, a.modState.userPath)
	if err != nil {
		return nil, fmt.Errorf("sporeScan: %w", err)
	}
	a.modState.creations = creations
	return creations, nil
}

func (e *App) isSporeActive() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.status.IsServerOnline && e.serviceSet.isSporeEnabled
}

// SaveModProfile caches the original creation bytes before accepting a binding.
func (a *App) SaveModProfile(req ModProfileRequest) error {
	a.serverMu.Lock()
	defer a.serverMu.Unlock()
	if !a.isSporeActive() {
		return errors.New("Spore addon is inactive")
	}
	a.modMu.Lock()
	defer a.modMu.Unlock()
	err := validateNewProfileIdentity(req.LoginName)
	if err != nil {
		return fmt.Errorf("modIdentity: %w", err)
	}
	if req.IsNew {
		return errors.New("create a local Crogenitor before editing bindings")
	}
	err = a.requireModIdle()
	if err != nil {
		return fmt.Errorf("modIdle: %w", err)
	}
	paths, err := a.modPaths()
	if err != nil {
		return fmt.Errorf("modResolve: %w", err)
	}
	heroes, err := a.modHeroes(paths)
	if err != nil {
		return fmt.Errorf("heroList: %w", err)
	}
	bindings := make([]modprofile.Binding, 0, len(req.Bindings))
	for _, binding := range req.Bindings {
		isKnown := false
		heroName := ""
		for _, hero := range heroes {
			if hero.Noun == binding.HeroNoun {
				isKnown = true
				heroName = hero.Name
				break
			}
		}
		if !isKnown {
			return fmt.Errorf("unknown character %d", binding.HeroNoun)
		}
		err = a.cacheModCreation(paths, binding.CreationID)
		if err != nil {
			return fmt.Errorf("bindingCache: %w", err)
		}
		bindings = append(bindings, modprofile.Binding{HeroNoun: binding.HeroNoun, CreationID: binding.CreationID, HeroName: heroName})
	}
	repository, err := a.openProfileRepositoryAt(a.modContext(), paths.userPath)
	if err != nil {
		return fmt.Errorf("modOpen: %w", err)
	}
	defer a.closeModRepository(repository)
	err = modprofile.Save(a.modContext(), repository, modprofile.SaveRequest{LoginName: req.LoginName, AvatarID: req.AvatarID, IsTutorialSkipped: req.IsTutorialSkipped, IsNew: req.IsNew, IsResyncRequested: req.IsResyncRequested, Bindings: bindings})
	if err != nil {
		return fmt.Errorf("modSave: %w", err)
	}
	return nil
}

type ModDirectory struct {
	Path        string   `json:"path"`
	Parent      string   `json:"parent"`
	Directories []string `json:"directories"`
}

func (a *App) closeModContent(store *contentsqlite.Store) {
	err := store.Close()
	if err != nil {
		a.log("Mod content close: " + err.Error())
	}
}

func (a *App) closeModRepository(repository *sporenetsqlite.Repository) {
	err := repository.Close()
	if err != nil {
		a.log("Mod profile close: " + err.Error())
	}
}

// BrowseAddonDirectory backs the themed in-window folder picker.
func (e *App) BrowseAddonDirectory(path string) (ModDirectory, error) {
	if strings.TrimSpace(path) == "" {
		roots, err := addonRoots()
		if err != nil {
			return ModDirectory{}, fmt.Errorf("browseRoots: %w", err)
		}
		return roots, nil
	}
	dir, err := browseAddonDirectory(path)
	if err != nil {
		return ModDirectory{}, fmt.Errorf("browseFolder: %w", err)
	}
	return dir, nil
}

func browseAddonDirectory(path string) (ModDirectory, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return ModDirectory{}, fmt.Errorf("browsePath: %w", err)
	}
	fi, statErr := os.Stat(absolute)
	if statErr == nil && !fi.IsDir() {
		absolute = filepath.Dir(absolute)
	}
	entries, err := os.ReadDir(absolute)
	if err != nil {
		return ModDirectory{}, fmt.Errorf("browseRead: %w", err)
	}
	directory := ModDirectory{Path: absolute, Parent: filepath.Dir(absolute), Directories: []string{}}
	if directory.Parent == absolute && filepath.VolumeName(absolute) != "" {
		directory.Parent = ""
	}
	for _, entry := range entries {
		if entry.IsDir() {
			directory.Directories = append(directory.Directories, filepath.Join(absolute, entry.Name()))
		}
	}
	return directory, nil
}
