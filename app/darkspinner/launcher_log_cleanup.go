package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/darkspinnet/darkspin/server/diagnostic/dailylog"
	"github.com/darkspinnet/darkspin/server/diagnostic/retention"
)

// Retain raw tails across midnight for /bug's preceding one-minute window.
const launcherLogArchiveGrace = 2 * time.Minute

type launcherLogMaintenance struct {
	runtimePath string
	cancel      context.CancelFunc
}

func launcherLogRuntime(path string) string {
	if !filepath.IsAbs(path) {
		return ""
	}
	date, isDaily := dailylog.FileDate(filepath.Base(path))
	if !isDaily || filepath.Base(path) != date.Format(time.DateOnly)+".log" {
		return ""
	}
	directory := filepath.Dir(path)
	if filepath.Base(directory) != "logs" {
		return ""
	}
	return filepath.Dir(directory)
}

func startLauncherLogMaintenance(runtimePath string) *launcherLogMaintenance {
	ctx, cancel := context.WithCancel(context.Background())
	e := &launcherLogMaintenance{runtimePath: runtimePath, cancel: cancel}
	go e.run(ctx)
	return e
}

func stopLauncherLogMaintenances(maintenances map[string]*launcherLogMaintenance) {
	for _, maintenance := range maintenances {
		maintenance.cancel()
	}
}

// Compression is independent of both gameplay locks and the log-output queue.
func (e *launcherLogMaintenance) run(ctx context.Context) {
	err := migrateLauncherLog(e.runtimePath)
	if err != nil {
		launcherLogFailure(err)
	}
	e.sweep(ctx)
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.sweep(ctx)
		}
	}
}

func (e *launcherLogMaintenance) sweep(ctx context.Context) {
	protectedPaths, err := recentLauncherLogPaths(e.runtimePath)
	if err != nil {
		launcherLogFailure(err)
		return
	}
	// A legacy multi-gigabyte log may need longer than the server's sweep.
	sweepCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	err = retention.SweepLogs(sweepCtx, e.runtimePath, protectedPaths...)
	cancel()
	if err != nil && !errors.Is(err, context.Canceled) {
		launcherLogFailure(err)
	}
}

func recentLauncherLogPaths(runtimePath string) ([]string, error) {
	directory := filepath.Join(runtimePath, "logs")
	entries, err := os.ReadDir(directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("recentLogList: %w", err)
	}
	cutoff := time.Now().Add(-launcherLogArchiveGrace)
	paths := make([]string, 0)
	for _, entry := range entries {
		date, isDaily := dailylog.FileDate(entry.Name())
		if !isDaily || date.IsZero() || filepath.Ext(entry.Name()) != ".log" || !entry.Type().IsRegular() {
			continue
		}
		fi, statErr := entry.Info()
		if statErr != nil {
			return nil, fmt.Errorf("recentLogStat: %w", statErr)
		}
		if !fi.ModTime().Before(cutoff) {
			paths = append(paths, filepath.Join(directory, entry.Name()))
		}
	}
	return paths, nil
}

// Link then unlink avoids copying a large old log or replacing existing daily
// output. Failure leaves the old log available rather than truncating it.
func migrateLauncherLog(runtimePath string) error {
	directory := filepath.Join(runtimePath, "logs")
	err := os.MkdirAll(directory, 0o700)
	if err != nil {
		return fmt.Errorf("legacyLogDirectory: %w", err)
	}
	root, err := os.OpenRoot(filepath.Join(runtimePath, "logs"))
	if err != nil {
		return fmt.Errorf("legacyLogRoot: %w", err)
	}
	migrationErr := moveLegacyLauncherLog(root)
	closeErr := root.Close()
	if migrationErr != nil || closeErr != nil {
		return fmt.Errorf("legacyLogMove: %w", errors.Join(migrationErr, closeErr))
	}
	return nil
}

func moveLegacyLauncherLog(root *os.Root) error {
	const name = "darkspinner.log"
	fi, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("legacyLogStat: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return errors.New("legacy launcher log is not a regular file")
	}
	archiveName := fi.ModTime().UTC().Format(time.DateOnly) + "-launcher-legacy-" + rand.Text() + ".log"
	err = root.Link(name, archiveName)
	if err != nil {
		return fmt.Errorf("legacyLogLink: %w", err)
	}
	currentFI, statErr := root.Lstat(name)
	linkedFI, linkStatErr := root.Lstat(archiveName)
	if statErr != nil || linkStatErr != nil || !sameLegacyLauncherLog(fi, currentFI) || !sameLegacyLauncherLog(fi, linkedFI) {
		removeErr := root.Remove(archiveName)
		return fmt.Errorf("legacyLogIdentity: %w", errors.Join(errors.New("legacy launcher log changed during migration"), statErr, linkStatErr, removeErr))
	}
	err = root.Remove(name)
	if err != nil {
		return fmt.Errorf("legacyLogRemove: %w", err)
	}
	return nil
}

func sameLegacyLauncherLog(previous, current os.FileInfo) bool {
	return current != nil && current.Mode().IsRegular() && os.SameFile(previous, current) &&
		previous.Size() == current.Size() && previous.ModTime().Equal(current.ModTime())
}
