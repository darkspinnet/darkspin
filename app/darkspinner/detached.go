package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
)

const detachedGameArgument = "detached-game"

// StartDetachedGameInstance starts an independently supervised client while
// the current launcher and its local services remain online.
func (e *App) StartDetachedGameInstance(identity string) error {
	e.serverMu.Lock()
	defer e.serverMu.Unlock()
	identity = strings.TrimSpace(identity)
	err := validateProfileIdentity(identity)
	if err != nil {
		return fmt.Errorf("detachedIdentity: %w", err)
	}
	e.mu.Lock()
	isReady := e.status.IsAuthOnline && e.status.IsServerOnline &&
		e.status.IsPatchComplete && e.status.IsGameReady
	arguments := append([]string(nil), e.arguments...)
	gameServer := e.serviceSet.gameServer
	ctx := e.lifecycleCtx
	e.mu.Unlock()
	if !isReady {
		return errors.New("authentication, server, patch, and game must be ready")
	}
	if ctx == nil {
		return errors.New("launcher lifetime is unavailable")
	}
	serverAddress, err := localServerAddress(gameServer)
	if err != nil {
		return fmt.Errorf("detachedServer: %w", err)
	}
	profiles, err := e.GetProfiles()
	if err != nil {
		return fmt.Errorf("detachedProfiles: %w", err)
	}
	isFound := false
	for _, profile := range profiles {
		if profile.LoginName == identity {
			isFound = true
			break
		}
	}
	if !isFound {
		return errors.New("selected Crogenitor does not exist")
	}
	arguments, err = e.localAddonArguments(arguments, identity, serverAddress)
	if err != nil {
		return fmt.Errorf("detachedAddons: %w", err)
	}
	err = e.recordProfileConnection(identity)
	if err != nil {
		return fmt.Errorf("detachedConnection: %w", err)
	}
	err = e.startDetachedGame(ctx, detachedGameRequest{
		account: identity, clientProfile: identity, serverAddress: serverAddress,
		arguments: arguments,
	})
	if err != nil {
		return fmt.Errorf("detachedLaunch: %w", err)
	}
	e.log("Detached game instance requested for " + identity)
	return nil
}

type detachedGameRequest struct {
	account       string
	clientProfile string
	serverAddress string
	token         string
	arguments     []string
}

func (e *App) startDetachedGame(ctx context.Context, req detachedGameRequest) error {
	executablePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("executable: %w", err)
	}
	basePath := filepath.Dir(executablePath)
	isProfileRunning, err := e.isClientProfileRunning(req.clientProfile)
	if err != nil {
		return fmt.Errorf("profileCheck: %w", err)
	}
	if isProfileRunning {
		return fmt.Errorf("Crogenitor %s already has a managed game client running", req.account)
	}
	userDataPath, err := prepareClientConfig(basePath, req.clientProfile)
	if err != nil {
		return fmt.Errorf("userData: %w", err)
	}
	arguments := append([]string(nil), req.arguments...)
	arguments = append(
		arguments,
		"--client-trace", detachedTraceName(clientProfilePathName(req.clientProfile), time.Now().UTC()),
	)
	launchID, resultPath, err := newClientFailureTarget(basePath)
	if err != nil {
		return fmt.Errorf("failureTarget: %w", err)
	}
	e.clientSession.Track(launchID, req.clientProfile, "detached")
	e.recordReportSession(gameLaunchRequest{
		account: req.account, serverAddress: req.serverAddress,
	}, launchID)
	launchArguments := gameLaunchArguments(arguments, req.token)
	prefixArguments := []string{
		"--" + detachedGameArgument, "--multiple-instances",
		"--user-data-dir", userDataPath,
		"--client-profile", req.clientProfile,
		"--client-account", req.account,
		"--server-address", req.serverAddress,
		"--launch-id", launchID, "--client-result", resultPath,
	}
	if req.token == "" {
		prefixArguments = append(prefixArguments, "--account", req.account)
	}
	launchArguments = append(prefixArguments, launchArguments...)
	e.mu.Lock()
	gameServer := e.serviceSet.gameServer
	e.mu.Unlock()
	connection := snapshotControlConnection{}
	if gameServer != nil {
		connection.endpoint, connection.token, err = gameServer.SnapshotClientControl(ctx, req.account)
		if err != nil {
			return fmt.Errorf("snapshotControl: %w", err)
		}
		connection.directory = gameServer.SnapshotControlDirectory()
	}
	environmentEntries := connection.environmentEntries(os.Environ())
	err = startDetachedProcess(executablePath, launchArguments, environmentEntries)
	if err != nil {
		e.clientSession.Close(launchID)
		return fmt.Errorf("processStart: %w", err)
	}
	return nil
}

func clientConfigPath(basePath, identity string) string {
	identityHash := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(identity))))
	profileName := fmt.Sprintf("%s-%x", clientProfilePathName(identity), identityHash[:8])
	return filepath.Join(basePath, "darkspin", "config", "profiles", profileName)
}

// GetLongGamePath returns the install folder if a hero portrait may exceed MAX_PATH.
func (e *App) GetLongGamePath(identity, serverAddress string) (string, error) {
	if runtime.GOOS != "windows" {
		return "", nil
	}
	basePath, err := executableDirectory()
	if err != nil {
		return "", fmt.Errorf("portraitBase: %w", err)
	}
	if serverAddress != "" {
		address, addressErr := normalizeRemoteServerAddress(serverAddress)
		if addressErr != nil {
			return "", fmt.Errorf("portraitAddress: %w", addressErr)
		}
		host, port, splitErr := net.SplitHostPort(address)
		if splitErr != nil {
			return "", fmt.Errorf("portraitHost: %w", splitErr)
		}
		if port == "" {
			return "", errors.New("remote server port is required")
		}
		identity += "@" + host
	}
	// Build 103 includes the localized hero title and resource key in the PNG filename.
	const portraitNameBudget = 80
	directory := filepath.Join(clientConfigPath(basePath, identity), "AppData", "Roaming", "DarksporeData", "Creatures")
	if len(utf16.Encode([]rune(directory)))+1+portraitNameBudget+1 > 260 {
		return basePath, nil
	}
	return "", nil
}

func prepareClientConfig(basePath, identity string) (string, error) {
	path := clientConfigPath(basePath, identity)
	legacyPath := filepath.Join(basePath, "darkspin", "client-data", "detached", filepath.Base(path))
	err := migrateClientConfig(legacyPath, path)
	if err != nil {
		return "", fmt.Errorf("configMigrate: %w", err)
	}
	err = os.MkdirAll(path, 0o755)
	if err != nil {
		return "", fmt.Errorf("configMkdir: %w", err)
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("configPath: %w", err)
	}
	return path, nil
}

func ensureWindowedClientPreference(rootPath string) error {
	const preference = "OptionVersion 5\r\nOptionFullScreen 0\r\n" +
		"AudioMasterVolume 1\r\n" +
		"AudioMusicVolume 0.7\r\n" +
		"AudioSFXVolume 0.8\r\n" +
		"AudioAmbiencevolume 0.5\r\n" +
		"AudioVOXVolume 0.9\r\n" +
		"AudioSpeakerMode 2\r\n" +
		"AudioMuteAll false\r\n"
	preferencePath := filepath.Join(
		rootPath, "AppData", "Roaming", "DarksporeData", "Preferences", "Preferences.prop",
	)
	err := os.MkdirAll(filepath.Dir(preferencePath), 0o755)
	if err != nil {
		return fmt.Errorf("windowedMkdir: %w", err)
	}
	// Seed new profiles and fill only absent audio keys in existing client preferences.
	w, err := os.OpenFile(preferencePath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, os.ErrExist) {
		currentPreference, readErr := os.ReadFile(preferencePath)
		if readErr != nil {
			return fmt.Errorf("preferenceRead: %w", readErr)
		}
		missingAudio := ""
		for _, audioSetting := range []struct{ key, line string }{
			{"AudioMasterVolume", "AudioMasterVolume 1\r\n"},
			{"AudioMusicVolume", "AudioMusicVolume 0.7\r\n"},
			{"AudioSFXVolume", "AudioSFXVolume 0.8\r\n"},
			{"AudioAmbiencevolume", "AudioAmbiencevolume 0.5\r\n"},
			{"AudioVOXVolume", "AudioVOXVolume 0.9\r\n"},
			{"AudioSpeakerMode", "AudioSpeakerMode 2\r\n"},
			{"AudioMuteAll", "AudioMuteAll false\r\n"},
		} {
			if !strings.Contains("\n"+string(currentPreference), "\n"+audioSetting.key+" ") {
				missingAudio += audioSetting.line
			}
		}
		if missingAudio != "" {
			if len(currentPreference) > 0 && currentPreference[len(currentPreference)-1] != '\n' {
				currentPreference = append(currentPreference, '\r', '\n')
			}
			currentPreference = append(currentPreference, missingAudio...)
			writeErr := os.WriteFile(preferencePath, currentPreference, 0o600)
			if writeErr != nil {
				return fmt.Errorf("preferenceUpgrade: %w", writeErr)
			}
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("windowedCreate: %w", err)
	}
	// Build 103 discards preferences without the current format version.
	written, writeErr := w.WriteString(preference)
	closeErr := w.Close()
	if writeErr != nil {
		return fmt.Errorf("windowedWrite: %w", errors.Join(writeErr, closeErr))
	}
	if closeErr != nil {
		return fmt.Errorf("windowedClose: %w", closeErr)
	}
	if written != len(preference) {
		return fmt.Errorf("windowedSize: wrote %d of %d bytes", written, len(preference))
	}
	return nil
}

func migrateClientConfig(legacyPath, path string) error {
	_, err := os.Stat(path)
	if err == nil {
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("targetStat: %w", err)
	}
	_, err = os.Stat(legacyPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("legacyStat: %w", err)
	}
	err = os.MkdirAll(filepath.Dir(path), 0o755)
	if err != nil {
		return fmt.Errorf("targetMkdir: %w", err)
	}
	err = os.Rename(legacyPath, path)
	if err != nil {
		return fmt.Errorf("legacyMove: %w", err)
	}
	return nil
}

func clientProfilePathName(identity string) string {
	var name strings.Builder
	for _, character := range strings.TrimSpace(identity) {
		if unicode.IsLetter(character) || unicode.IsDigit(character) || character == '-' || character == '_' {
			name.WriteRune(character)
		} else {
			name.WriteByte('_')
		}
		if name.Len() >= 32 {
			break
		}
	}
	if name.Len() == 0 {
		return "profile"
	}
	return name.String()
}

func configureClientEnvironment(rootPath string) (string, error) {
	profilePath := rootPath
	roamingPath := filepath.Join(profilePath, "AppData", "Roaming")
	localPath := filepath.Join(profilePath, "AppData", "Local")
	directoryPaths := []string{
		profilePath,
		roamingPath,
		localPath,
		filepath.Join(profilePath, "Documents"),
	}
	for _, directoryPath := range directoryPaths {
		err := os.MkdirAll(directoryPath, 0o755)
		if err != nil {
			return "", fmt.Errorf("profileMkdir: %w", err)
		}
	}
	environmentPaths := map[string]string{
		"APPDATA":      roamingPath,
		"LOCALAPPDATA": localPath,
		"USERPROFILE":  profilePath,
	}
	volumeName := filepath.VolumeName(profilePath)
	if volumeName != "" {
		environmentPaths["HOMEDRIVE"] = volumeName
		environmentPaths["HOMEPATH"] = strings.TrimPrefix(profilePath, volumeName)
	}
	for environmentName, environmentPath := range environmentPaths {
		err := os.Setenv(environmentName, environmentPath)
		if err != nil {
			return "", fmt.Errorf("profileEnvironment[%s]: %w", environmentName, err)
		}
	}
	return profilePath, nil
}

func runDetachedGame(arguments []string) error {
	return runDetachedGameContext(context.Background(), arguments)
}

func runDetachedGameContext(ctx context.Context, arguments []string) error {
	filteredArguments := make([]string, 0, len(arguments))
	for _, argument := range arguments {
		if argument == "--"+detachedGameArgument || argument == "-"+detachedGameArgument {
			continue
		}
		filteredArguments = append(filteredArguments, argument)
	}
	err := prepareRuntime()
	if err != nil {
		return fmt.Errorf("detachedRuntime: %w", err)
	}
	err = run(ctx, filteredArguments)
	if err != nil {
		writeDetachedLaunchError(err)
		return fmt.Errorf("detachedLaunch: %w", err)
	}
	return nil
}

func writeDetachedLaunchError(launchErr error) {
	executablePath, err := os.Executable()
	if err != nil {
		return
	}
	logPath := filepath.Join(filepath.Dir(executablePath), "darkspin", "logs")
	err = os.MkdirAll(logPath, 0o755)
	if err != nil {
		return
	}
	writer, err := os.OpenFile(
		filepath.Join(logPath, fmt.Sprintf(
			"detached-launch-%d-%s.log",
			os.Getpid(), time.Now().UTC().Format("20060102T150405.000000000Z"),
		)),
		os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600,
	)
	if err != nil {
		return
	}
	defer writer.Close()
	_, _ = fmt.Fprintf(writer, "%s %v\n", time.Now().UTC().Format(time.RFC3339), launchErr)
}

func detachedTraceName(identity string, launchTime time.Time) string {
	return fmt.Sprintf(
		"game-detached-%s-%s.jsonl",
		identity, launchTime.Format("20060102T150405.000000000Z"),
	)
}
