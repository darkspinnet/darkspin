package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	contentsqlite "github.com/darkspinnet/darkspin/content/sqlite"
	"github.com/darkspinnet/darkspin/server/game"
	navigationstore "github.com/darkspinnet/darkspin/server/navigation/contentsqlite"
)

type AddonPreference struct {
	IsSporeEnabled  bool     `toml:"is_spore_enabled" json:"isSporeEnabled"`
	SourcePath      string   `toml:"source_path" json:"-"`
	SourcePaths     []string `toml:"source_paths" json:"sourcePaths"`
	IsPalaceEnabled bool     `toml:"is_palace_enabled" json:"isPalaceEnabled"`
}

type AddonConfiguration struct {
	Preference    AddonPreference `json:"preference"`
	DataPath      string          `json:"dataPath"`
	SporePath     string          `json:"sporePath"`
	AutomaticPath string          `json:"automaticPath"`
	AddonPath     string          `json:"addonPath"`
	IsDetected    bool            `json:"isDetected"`
	IsActive      bool            `json:"isActive"`
}

var addonMu sync.Mutex

func (e AddonPreference) selection() game.LevelAddons {
	return game.LevelAddons{IsPalaceEnabled: e.IsPalaceEnabled}
}

func (e AddonPreference) selectedLevels() []string {
	if e.IsPalaceEnabled {
		return []string{game.PalaceLevel}
	}
	return nil
}

func (e AddonPreference) apply(contents []byte) ([]byte, error) {
	sections, err := decodeLauncherSections(contents)
	if err != nil {
		return nil, fmt.Errorf("addonDecode: %w", err)
	}
	launcher, err := launcherSection(sections, "launcher")
	if err != nil {
		return nil, fmt.Errorf("addonLauncher: %w", err)
	}
	fields, err := launcherSection(launcher, "addon")
	if err != nil {
		return nil, fmt.Errorf("addonSection: %w", err)
	}
	delete(fields, "source_path")
	fields["source_paths"] = e.SourcePaths
	fields["is_spore_enabled"] = e.IsSporeEnabled
	fields["is_palace_enabled"] = e.IsPalaceEnabled
	delete(fields, "is_arena_enabled")
	delete(fields, "is_tutorial_enabled")
	encoded, err := encodeLauncherSections(sections)
	if err != nil {
		return nil, fmt.Errorf("addonEncode: %w", err)
	}
	return encoded, nil
}

func isAddonPackage(dir, name string, size int64) bool {
	fi, err := os.Stat(filepath.Join(dir, name))
	return err == nil && fi.Mode().IsRegular() && fi.Size() == size
}

// GetAddonConfiguration discovers candidate packages without enabling them.
func (e *App) GetAddonConfiguration() (AddonConfiguration, error) {
	e.serverMu.Lock()
	defer e.serverMu.Unlock()
	paths, err := e.spinnerPaths()
	if err != nil {
		return AddonConfiguration{}, fmt.Errorf("addonPath: %w", err)
	}
	settings, err := readLauncherSettingsReadOnly(paths.configPath)
	if err != nil {
		return AddonConfiguration{}, fmt.Errorf("addonRead: %w", err)
	}
	config := detectAddon(paths, settings)
	e.mu.Lock()
	config.IsActive = e.serviceSet.gameServer != nil && e.status.IsServerOnline && e.serviceSet.levelSelection == settings.Addon.selection() && e.serviceSet.isSporeEnabled == settings.Addon.IsSporeEnabled
	e.mu.Unlock()
	return config, nil
}

// SaveAddonConfiguration imports only opted-in maps before publishing preferences.
func (e *App) SaveAddonConfiguration(req AddonPreference) (AddonConfiguration, error) {
	e.serverMu.Lock()
	defer e.serverMu.Unlock()
	e.mu.Lock()
	server := e.serviceSet.gameServer
	isBusy := e.isShuttingDown || e.cancel != nil || e.gameDone != nil || e.status.Server == "Starting"
	e.mu.Unlock()
	if isBusy || e.clientSession.HasOpenClient() {
		return AddonConfiguration{}, errors.New("addonBusy: close running clients before changing addons")
	}
	result, err := e.saveLevelSelection(req)
	if err != nil {
		return AddonConfiguration{}, fmt.Errorf("addonSelection: %w", err)
	}
	if server != nil {
		paths, err := e.spinnerPaths()
		if err != nil {
			return AddonConfiguration{}, fmt.Errorf("restartPaths: %w", err)
		}
		err = e.restartGameServer(paths)
		if err != nil {
			return AddonConfiguration{}, fmt.Errorf("addonRestart: %w", err)
		}
		e.mu.Lock()
		result.IsActive = e.serviceSet.levelSelection == req.selection() && e.serviceSet.isSporeEnabled == req.IsSporeEnabled
		e.mu.Unlock()
		if !result.IsActive {
			return AddonConfiguration{}, errors.New("addonActivation: server started with a different catalog")
		}
	}
	return result, nil
}

func (e *App) saveLevelSelection(req AddonPreference) (AddonConfiguration, error) {
	addonMu.Lock()
	defer addonMu.Unlock()
	paths, err := e.spinnerPaths()
	if err != nil {
		return AddonConfiguration{}, fmt.Errorf("addonPath: %w", err)
	}
	result, err := scanAddonPaths(paths, req)
	if err != nil {
		return AddonConfiguration{}, fmt.Errorf("addonScan: %w", err)
	}
	req = result.Preference
	if req.IsSporeEnabled && result.SporePath == "" {
		return AddonConfiguration{}, errors.New("sporeSource: installation unavailable")
	}
	levels := req.selectedLevels()
	if len(levels) > 0 {
		if !result.IsDetected {
			return AddonConfiguration{}, errors.New("addonSource: build 127 packages unavailable")
		}
		e.mu.Lock()
		ctx := e.lifecycleCtx
		e.mu.Unlock()
		if ctx == nil {
			return AddonConfiguration{}, errors.New("addonContext: launcher unavailable")
		}
		_, err = prepareAddonContent(ctx, paths, result, filepath.Join(paths.runtimePath, "cache", "addon", "127"))
		if err != nil {
			e.log(fmt.Sprintf("Build 127 import failed: %v", err))
			return AddonConfiguration{}, fmt.Errorf("addonImport: %w", err)
		}
	}
	launcherConfigMu.Lock()
	defer launcherConfigMu.Unlock()
	err = game.WithConfiguration(paths.configPath, req.apply)
	if err != nil {
		return AddonConfiguration{}, fmt.Errorf("addonSave: %w", err)
	}
	return result, nil
}

func prepareAddonContent(ctx context.Context, paths *spinnerPathSet, config AddonConfiguration, root string) (string, error) {
	levels := config.Preference.selectedLevels()
	if len(levels) == 0 || !config.IsDetected {
		return paths.contentPath, nil
	}
	err := importAddon(ctx, paths, config.DataPath, root, levels)
	if err != nil {
		return "", fmt.Errorf("packageCache: %w", err)
	}
	tmp, err := os.CreateTemp(root, "catalog-*.db")
	if err != nil {
		return "", fmt.Errorf("catalogCreate: %w", err)
	}
	err = tmp.Close()
	if err != nil {
		return "", fmt.Errorf("catalogClose: %w", err)
	}
	defer removeCatalogSidecars(tmp.Name())
	path := filepath.Join(root, "levels.db")
	err = contentsqlite.BuildLevelAddon(ctx, paths.contentPath, tmp.Name(), root, levels)
	if err == nil {
		err = validateAddonLevels(ctx, tmp.Name(), levels)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		removeErr := os.Remove(tmp.Name())
		if removeErr != nil {
			return "", fmt.Errorf("catalogCleanup: %w", errors.Join(err, removeErr))
		}
		return "", fmt.Errorf("catalogBuild: %w", err)
	}
	return path, nil
}

func removeCatalogSidecars(path string) {
	for _, suffix := range []string{"-wal", "-shm"} {
		err := os.Remove(path + suffix)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(os.Stderr, "addon catalog cleanup: %v\n", err)
		}
	}
}

func validateAddonLevels(ctx context.Context, path string, levels []string) (result error) {
	store, err := contentsqlite.New(ctx, path)
	if err != nil {
		return fmt.Errorf("catalogOpen: %w", err)
	}
	defer func() {
		err := store.Close()
		if err != nil {
			result = errors.Join(result, fmt.Errorf("catalogClose: %w", err))
		}
	}()
	source, err := navigationstore.NewSource(store)
	if err != nil {
		return fmt.Errorf("navigationSource: %w", err)
	}
	for _, level := range levels {
		director, err := store.LevelDirector(ctx, level+"_127")
		if err != nil {
			return fmt.Errorf("director[%s]: %w", level, err)
		}
		if director.Name != level || !strings.EqualFold(director.CatalogAssetName, level+".Level") {
			return fmt.Errorf("unexpected addon level %q", director.Name)
		}
		mesh, err := source.LoadCampaignNavigation(ctx, level)
		if err != nil {
			return fmt.Errorf("navigation[%s]: %w", level, err)
		}
		if mesh == nil {
			return fmt.Errorf("missing navigation for %s", level)
		}
	}
	return nil
}

type levelAddon struct {
	databasePath string
	manifestPath string
	selection    game.LevelAddons
}

func loadLevelAddon(ctx context.Context, paths *spinnerPathSet, root string) (levelAddon, error) {
	addonMu.Lock()
	defer addonMu.Unlock()
	settings, err := readLauncherSettingsReadOnly(paths.configPath)
	if err != nil {
		return levelAddon{}, fmt.Errorf("addonPreferences: %w", err)
	}
	pref := settings.Addon
	levels := pref.selectedLevels()
	if len(levels) == 0 {
		return levelAddon{databasePath: paths.contentPath}, nil
	}
	config := detectAddon(paths, settings)
	if !config.IsDetected {
		return levelAddon{}, errors.New("build 127 source missing")
	}
	databasePath, err := prepareAddonContent(ctx, paths, config, root)
	if err != nil {
		return levelAddon{}, fmt.Errorf("addonContent: %w", err)
	}
	manifest := "[mod]\nversion=1\n" + levelManifest(root, levels) + "only=1\n"
	path := filepath.Join(root, "levels.ini")
	err = writePackageManifest(path, manifest)
	if err != nil {
		return levelAddon{}, fmt.Errorf("addonManifest: %w", err)
	}
	return levelAddon{databasePath: databasePath, manifestPath: path, selection: pref.selection()}, nil
}

func levelManifest(root string, levels []string) string {
	manifest := "[levels]\n"
	for index, level := range levels {
		dir := filepath.Join(root, level)
		for offset, name := range []string{"AssetData_Binary.package", "Levels.package", "BMDL_environments.package"} {
			manifest += fmt.Sprintf("package%d=%s\n", index*3+offset+1, filepath.Join(dir, name))
		}
		manifest += fmt.Sprintf("catalog%d=%s\n", index+1, filepath.Join(dir, "catalog.bin"))
	}
	return manifest
}

func validateSporeSource(paths *spinnerPathSet) error {
	settings, err := readLauncherSettingsReadOnly(paths.configPath)
	if err != nil {
		return fmt.Errorf("sporeSettings: %w", err)
	}
	if detectAddon(paths, settings).SporePath == "" {
		return errors.New("sporePath: installation unavailable")
	}
	return nil
}

func (e *App) localAddonArguments(arguments []string, identity, address string) ([]string, error) {
	e.mu.Lock()
	manifest := e.serviceSet.addonManifest
	isSporeEnabled := e.serviceSet.isSporeEnabled
	selection := e.serviceSet.levelSelection
	e.mu.Unlock()
	if isSporeEnabled {
		e.modMu.Lock()
		defer e.modMu.Unlock()
		paths, err := e.spinnerPaths()
		if err != nil {
			return nil, fmt.Errorf("sporePaths: %w", err)
		}
		levels := ""
		if manifest != "" {
			pref := AddonPreference{IsPalaceEnabled: selection.IsPalaceEnabled}
			levels = levelManifest(filepath.Dir(manifest), pref.selectedLevels())
		}
		manifest, err = e.prepareModAppearance(paths, identity, address, levels)
		if err != nil {
			return nil, fmt.Errorf("sporeAppearance: %w", err)
		}
	}
	if manifest != "" {
		arguments = append(arguments, "--mod-manifest", manifest)
	}
	return arguments, nil
}
