package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/darkspinnet/darkspin/content/creation"
)

// OpenAddonFolder reveals the implicit source without adding it to the user's list.
func (e *App) OpenAddonFolder() error {
	paths, err := e.spinnerPaths()
	if err != nil {
		return fmt.Errorf("addonPath: %w", err)
	}
	dir := filepath.Join(paths.runtimePath, "addons")
	err = os.MkdirAll(dir, 0755)
	if err != nil {
		return fmt.Errorf("addonMkdir: %w", err)
	}
	err = revealReportDirectory(dir)
	if err != nil {
		return fmt.Errorf("addonReveal: %w", err)
	}
	return nil
}

// ScanAddonPaths previews a new set of directories without restarting the server.
func (e *App) ScanAddonPaths(req AddonPreference) (AddonConfiguration, error) {
	paths, err := e.spinnerPaths()
	if err != nil {
		return AddonConfiguration{}, fmt.Errorf("addonPath: %w", err)
	}
	config, err := scanAddonPaths(paths, req)
	if err != nil {
		return AddonConfiguration{}, fmt.Errorf("addonScan: %w", err)
	}
	return config, nil
}

func scanAddonPaths(paths *spinnerPathSet, req AddonPreference) (AddonConfiguration, error) {
	if req.SourcePaths == nil {
		req.SourcePaths = []string{}
	}
	for _, dir := range req.SourcePaths {
		if !filepath.IsAbs(strings.TrimSpace(dir)) {
			return AddonConfiguration{}, errors.New("addonPath: expected absolute directory")
		}
	}
	return detectAddon(paths, launcherSettings{Addon: req}), nil
}

func detectAddon(paths *spinnerPathSet, settings launcherSettings) AddonConfiguration {
	pref := settings.Addon
	config := AddonConfiguration{
		Preference:    pref,
		AddonPath:     filepath.Join(paths.runtimePath, "addons"),
		AutomaticPath: detectSporeInstallation(),
	}
	roots := pref.SourcePaths
	if roots == nil {
		// An explicitly empty list must stay empty after removing a migrated path.
		roots = []string{pref.SourcePath, settings.Mod.SporePath}
	}
	config.Preference.SourcePaths = []string{}
	seenPaths := map[string]bool{strings.ToLower(config.AddonPath): true, strings.ToLower(config.AutomaticPath): true}
	for _, root := range roots {
		root = filepath.Clean(strings.TrimSpace(root))
		key := strings.ToLower(root)
		if !filepath.IsAbs(root) || seenPaths[key] {
			continue
		}
		seenPaths[key] = true
		config.Preference.SourcePaths = append(config.Preference.SourcePaths, root)
		config.inspectRoot(root)
		config.inspectRoot(filepath.Join(root, "Darkspore"))
	}
	config.scanFolder(config.AddonPath)
	config.inspectRoot(filepath.Join(paths.runtimePath, "addon", "127"))
	if config.SporePath == "" {
		config.SporePath = config.AutomaticPath
	}
	return config
}

func (e *AddonConfiguration) scanFolder(dir string) {
	if e.SporePath != "" && e.IsDetected {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	e.inspectRoot(dir)
	for _, entry := range entries {
		if entry.IsDir() && entry.Type()&os.ModeSymlink == 0 {
			e.scanFolder(filepath.Join(dir, entry.Name()))
		}
	}
}

func (e *AddonConfiguration) inspectRoot(root string) {
	if e.SporePath == "" {
		source := root
		if strings.EqualFold(filepath.Base(root), "Data") {
			source = filepath.Dir(root)
		}
		path, err := creation.Installation(source)
		if err == nil {
			e.SporePath = path
		}
	}
	if e.IsDetected {
		return
	}
	for _, dir := range []string{filepath.Join(root, "Data"), root} {
		if isAddonPackage(dir, "Levels.package", 237168015) && isAddonPackage(dir, "AssetData_Binary.package", 11790876) &&
			isAddonPackage(dir, "BMDL_environments.package", 552131819) {
			e.DataPath = dir
			e.IsDetected = true
			return
		}
	}
}
