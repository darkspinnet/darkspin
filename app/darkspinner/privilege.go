package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strconv"

	"github.com/darkspinnet/darkspin/server/game"
)

var errElevatedLaunch = errors.New("Darkspinner cannot run as an administrator")

const elevatedLaunchKey = "is_elevated_launch_allowed"

func (e *App) configureElevatedLaunch() {
	if runtime.GOOS != "windows" {
		return
	}
	basePath, pathErr := executableDirectory()
	if pathErr == nil && isLocalGameRoot(basePath) && hasLaunchArgument(e.installationArguments, "allow-elevated-launch-once") {
		// Only the copied destination saves the installer's acknowledgement.
		pathErr = writeLauncherConfigLine(filepath.Join(basePath, game.DefaultConfigFilename), elevatedLaunchKey, elevatedLaunchKey+" = true")
	}
	if pathErr != nil {
		writeStartupDiagnostic("DarkSpinner administrator acknowledgement", pathErr)
	}
	isAllowed, err := readElevatedLaunchPreference()
	if err != nil {
		writeStartupDiagnostic("DarkSpinner administrator launch preference", err)
	}
	e.status.IsElevatedLaunchSupported = true
	e.status.IsElevatedLaunchAllowed = isAllowed
	e.status.IsStartupBlocked = ensureStandardUser() != nil && !isAllowed
}

func readElevatedLaunchPreference() (bool, error) {
	basePath, err := executableDirectory()
	if err != nil {
		return false, fmt.Errorf("elevationDirectory: %w", err)
	}
	paths, err := resolveSpinnerBasePaths(basePath)
	if err != nil {
		return false, fmt.Errorf("elevationPaths: %w", err)
	}
	settings, err := readLauncherSettingsReadOnly(paths.configPath)
	if err != nil {
		return false, fmt.Errorf("elevationRead: %w", err)
	}
	return settings.IsElevatedLaunchAllowed, nil
}

// Installed launchers save the choice; the installer carries it in memory
// until relocation. Either can resume after administrator acknowledgement.
func (e *App) SetElevatedLaunchAllowed(isAllowed bool) error {
	if runtime.GOOS != "windows" {
		return errors.New("administrator launch preference is only available on Windows")
	}
	basePath, err := executableDirectory()
	if err != nil {
		return fmt.Errorf("elevationDirectory: %w", err)
	}
	paths, err := resolveSpinnerBasePaths(basePath)
	if err != nil {
		return fmt.Errorf("elevationConfigPath: %w", err)
	}
	e.mu.Lock()
	if e.ctx == nil || e.isShuttingDown {
		e.mu.Unlock()
		return errors.New("launcher is unavailable")
	}
	if e.status.IsStartupBlocked && !isAllowed {
		e.mu.Unlock()
		return errors.New("launcher startup is waiting for administrator acknowledgement")
	}
	if isLocalGameRoot(basePath) {
		err = writeLauncherConfigLine(paths.configPath, elevatedLaunchKey, elevatedLaunchKey+" = "+strconv.FormatBool(isAllowed))
		if err != nil {
			e.mu.Unlock()
			writeStartupDiagnostic("DarkSpinner administrator launch preference", err)
			return fmt.Errorf("elevationSave: %w", err)
		}
	}
	isResuming := isAllowed && e.status.IsStartupBlocked && !e.status.IsElevatedLaunchAllowed
	ctx := e.ctx
	e.status.IsElevatedLaunchAllowed = isAllowed
	e.emitStatusLocked()
	e.mu.Unlock()
	if isResuming {
		e.startLauncher(ctx)
		e.mu.Lock()
		e.status.IsStartupBlocked = false
		e.emitStatusLocked()
		e.mu.Unlock()
	}
	return nil
}
