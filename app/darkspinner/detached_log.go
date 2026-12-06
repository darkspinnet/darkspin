package main

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/darkspinnet/darkspin/server/diagnostic/retention"
)

// A fresh launcher expires only diagnostics older than the shared seven-day
// retention window. Restarting must preserve recent detached logs and obsolete
// default chat/protocol files for reports of an earlier session. Daily launcher
// logs have their own background compression and dated retention.
// Detached children do not call this; their current logs remain available to
// /bug and Send report throughout the launcher session.
func cleanupDetachedLogs(basePath string) error {
	logDirectory := filepath.Join(basePath, "darkspin", "logs")
	launchErr := cleanupDetachedLogDirectory(logDirectory, "detached-launch-", ".log")
	traceErr := cleanupDetachedLogDirectory(filepath.Join(logDirectory, "traces"), "game-detached-", ".jsonl")
	resultDirectory := filepath.Join(logDirectory, clientFailureDirectory)
	resultErr := cleanupDetachedLogDirectory(resultDirectory, "", ".json")
	temporaryErr := cleanupDetachedLogDirectory(resultDirectory, "", ".tmp")
	consoleErr := cleanupPreviousLuaConsoleLogs(basePath)
	bugErr := cleanupOldBugReports(basePath)
	var legacyErr error
	legacyPaths := []string{
		filepath.Join(logDirectory, "chat.log"),
		filepath.Join(basePath, "darkspin", "mod", "logs", "chat.log"),
		filepath.Join(logDirectory, "traces", "server.jsonl"),
		filepath.Join(basePath, "darkspin", "mod", "logs", "traces", "server.jsonl"),
	}
	for _, path := range legacyPaths {
		isRemoved, err := removeExpiredLauncherDiagnostic(path)
		if !isRemoved && err == nil {
			continue
		}
		if err != nil {
			legacyErr = errors.Join(legacyErr, fmt.Errorf("legacyRemove: %w", err))
		}
	}
	if launchErr != nil || traceErr != nil || resultErr != nil || temporaryErr != nil || consoleErr != nil || bugErr != nil || legacyErr != nil {
		return fmt.Errorf("clientLogs: %w", errors.Join(launchErr, traceErr, resultErr, temporaryErr, consoleErr, bugErr, legacyErr))
	}
	return nil
}

func cleanupPreviousLuaConsoleLogs(basePath string) error {
	directory := filepath.Join(basePath, "logs", "scenarios")
	entries, err := os.ReadDir(directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("consoleList: %w", err)
	}
	var cleanupErr error
	for _, entry := range entries {
		if !entry.IsDir() || entry.Type()&(os.ModeSymlink|os.ModeIrregular) != 0 || !strings.HasPrefix(entry.Name(), "launcher-") {
			continue
		}
		identity, decodeErr := hex.DecodeString(strings.TrimPrefix(entry.Name(), "launcher-"))
		if decodeErr != nil || len(identity) != 12 {
			continue
		}
		path := filepath.Join(directory, entry.Name())
		isRemoved, removeErr := removeExpiredLauncherDiagnostic(filepath.Join(path, "console.log"))
		if removeErr != nil {
			cleanupErr = errors.Join(cleanupErr, fmt.Errorf("consoleRemove[%s]: %w", entry.Name(), removeErr))
			continue
		}
		if !isRemoved {
			continue
		}
		// Remove only an empty legacy directory; never recurse into artifacts.
		err = os.Remove(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			cleanupErr = errors.Join(cleanupErr, fmt.Errorf("consoleDirectory[%s]: %w", entry.Name(), err))
		}
	}
	if cleanupErr != nil {
		return fmt.Errorf("consoleCleanup: %w", cleanupErr)
	}
	return nil
}

func cleanupDetachedLogDirectory(directory, prefix, suffix string) error {
	entries, err := os.ReadDir(directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("logList: %w", err)
	}
	var cleanupErr error
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasPrefix(entry.Name(), prefix) || !strings.HasSuffix(entry.Name(), suffix) {
			continue
		}
		isRemoved, removeErr := removeExpiredLauncherDiagnostic(filepath.Join(directory, entry.Name()))
		if !isRemoved && removeErr == nil {
			continue
		}
		if removeErr != nil {
			cleanupErr = errors.Join(cleanupErr, fmt.Errorf("logRemove[%s]: %w", entry.Name(), removeErr))
		}
	}
	if cleanupErr != nil {
		return fmt.Errorf("logCleanup: %w", cleanupErr)
	}
	return nil
}

func removeExpiredLauncherDiagnostic(path string) (bool, error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("diagnosticStat: %w", err)
	}
	cutoff := time.Now().Add(-retention.ArtifactAge)
	if !fi.Mode().IsRegular() || !fi.ModTime().Before(cutoff) {
		return false, nil
	}
	currentFI, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("diagnosticRecheck: %w", err)
	}
	if !currentFI.Mode().IsRegular() || !os.SameFile(fi, currentFI) ||
		fi.Size() != currentFI.Size() || !fi.ModTime().Equal(currentFI.ModTime()) {
		return false, nil
	}
	err = os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("diagnosticRemove: %w", err)
	}
	return true, nil
}
