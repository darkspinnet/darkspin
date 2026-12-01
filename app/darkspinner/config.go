package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/darkspinnet/darkspin/server/game"
	server "github.com/darkspinnet/darkspin/server/runtime"
	"github.com/darkspinnet/darkspin/server/snapshot"
)

// ServerConfiguration is the launcher-editable server and client configuration.
type ServerConfiguration struct {
	BindHost       string         `json:"bindHost"`
	AdvertisedHost string         `json:"advertisedHost"`
	Port           uint16         `json:"port"`
	Locale         string         `json:"locale"`
	Locales        []ClientLocale `json:"locales"`
	SnapshotMode   string         `json:"snapshotMode"`
}

// GetServerConfiguration returns the persisted local network configuration.
func (e *App) GetServerConfiguration() (ServerConfiguration, error) {
	e.serverMu.Lock()
	defer e.serverMu.Unlock()
	pathSet, err := e.spinnerPaths()
	if err != nil {
		return ServerConfiguration{}, fmt.Errorf("configPath: %w", err)
	}
	e.mu.Lock()
	gameServer := e.serviceSet.gameServer
	isOfflineConfigurationReady := !e.isInitializing && e.status.IsProfileStoreReady && e.status.Server != "Starting"
	e.mu.Unlock()
	config, _, err := game.LoadConfig(pathSet.configPath)
	if err != nil {
		return ServerConfiguration{}, fmt.Errorf("configLoad: %w", err)
	}
	if gameServer != nil {
		for _, key := range []game.ConfigKey{game.ConfigServerPort, game.ConfigServerBindHost, game.ConfigServerAdvertisedHost} {
			err = config.Set(key, gameServer.Config().String(key))
			if err != nil {
				return ServerConfiguration{}, fmt.Errorf("serverSetting: %w", err)
			}
		}
	} else if isOfflineConfigurationReady {
		config, _, err = server.LoadLocalConfiguration(pathSet.configPath)
		if err != nil {
			return ServerConfiguration{}, fmt.Errorf("offlineConfiguration: %w", err)
		}
	}
	configuration, err := serverConfiguration(config, pathSet.gamePath)
	if err != nil {
		return ServerConfiguration{}, fmt.Errorf("configRead: %w", err)
	}
	return configuration, nil
}

// OpenFirewallSettings opens Windows' application firewall management page.
func (e *App) OpenFirewallSettings() error {
	err := openFirewallSettings()
	if err != nil {
		return fmt.Errorf("firewallOpen: %w", err)
	}
	return nil
}

// SetServerPort persists a new port and restarts only the embedded server.
func (e *App) SetServerPort(port uint16) (ServerConfiguration, error) {
	configuration, err := e.GetServerConfiguration()
	if err != nil {
		return ServerConfiguration{}, fmt.Errorf("configRead: %w", err)
	}
	return e.SetServerConfiguration(
		port,
		configuration.Locale, configuration.SnapshotMode,
	)
}

// SetServerConfiguration persists launcher settings and restarts the embedded
// server only when its network binding changed.
func (e *App) SetServerConfiguration(
	port uint16, locale string, snapshotMode string,
) (ServerConfiguration, error) {
	req, err := e.GetServerConfiguration()
	if err != nil {
		return ServerConfiguration{}, fmt.Errorf("configRead: %w", err)
	}
	req.Port = port
	req.Locale = locale
	req.SnapshotMode = snapshotMode
	configuration, err := e.SetServerSetup(req)
	if err != nil {
		return ServerConfiguration{}, fmt.Errorf("setupApply: %w", err)
	}
	return configuration, nil
}

// SetServerSetup edits the persisted setup through the same restart and
// rollback flow as the launcher network controls.
func (e *App) SetServerSetup(req ServerConfiguration) (ServerConfiguration, error) {
	port := req.Port
	locale := req.Locale
	snapshotMode := req.SnapshotMode
	if port == 0 || port == ^uint16(0) {
		return ServerConfiguration{}, errors.New("server port must be between 1 and 65534")
	}
	e.serverMu.Lock()
	defer e.serverMu.Unlock()

	e.mu.Lock()
	if e.isShuttingDown {
		e.mu.Unlock()
		return ServerConfiguration{}, errors.New("Darkspinner is shutting down")
	}
	if e.isInitializing && !e.status.IsServerOnline || e.status.Server == "Starting" {
		e.mu.Unlock()
		return ServerConfiguration{}, errors.New("Server settings are not available while the local server is starting.")
	}
	if e.cancel != nil || e.gameDone != nil {
		e.mu.Unlock()
		return ServerConfiguration{}, errors.New("close active launcher and game operations before changing server configuration")
	}
	gameServer := e.serviceSet.gameServer
	e.mu.Unlock()

	pathSet, err := e.spinnerPaths()
	if err != nil {
		return ServerConfiguration{}, fmt.Errorf("configPath: %w", err)
	}
	config, _, err := server.LoadLocalConfiguration(pathSet.configPath)
	if err != nil {
		return ServerConfiguration{}, fmt.Errorf("configLoad: %w", err)
	}
	previousSettings := map[game.ConfigKey]string{
		game.ConfigServerBindHost:       config.String(game.ConfigServerBindHost),
		game.ConfigServerAdvertisedHost: config.String(game.ConfigServerAdvertisedHost),
	}
	settings := map[game.ConfigKey]string{
		game.ConfigServerBindHost:       strings.TrimSpace(req.BindHost),
		game.ConfigServerAdvertisedHost: strings.TrimSpace(req.AdvertisedHost),
	}
	isSetupChanged := false
	for key, setting := range settings {
		isSetupChanged = isSetupChanged || setting != previousSettings[key]
		err = config.Set(key, setting)
		if err != nil {
			return ServerConfiguration{}, fmt.Errorf("setupSet: %w", err)
		}
	}
	bindHost, advertisedHost, err := config.NetworkHosts()
	if err != nil {
		return ServerConfiguration{}, fmt.Errorf("networkValidate: %w", err)
	}
	if bindHost == "" || advertisedHost == "" {
		return ServerConfiguration{}, errors.New("network hosts are empty")
	}
	previousPort, err := config.Uint16(game.ConfigServerPort)
	if err != nil {
		return ServerConfiguration{}, fmt.Errorf("previousPort: %w", err)
	}
	previousLocale := config.String(game.ConfigClientLocale)
	previousSnapshotMode, err := snapshot.ParseMode(
		config.String(game.ConfigSnapshotMode),
	)
	if err != nil {
		return ServerConfiguration{}, fmt.Errorf("previousSnapshotMode: %w", err)
	}
	selectedSnapshotMode, err := snapshot.ParseMode(snapshotMode)
	if err != nil {
		return ServerConfiguration{}, fmt.Errorf("snapshotMode: %w", err)
	}
	locales, err := detectClientLocales(pathSet.gamePath)
	if err != nil {
		return ServerConfiguration{}, fmt.Errorf("localeDetect: %w", err)
	}
	locale = normalizeClientLocale(locale)
	if !hasClientLocale(locales, locale) {
		return ServerConfiguration{}, fmt.Errorf("locale %q is not installed", locale)
	}
	if !isSetupChanged && previousPort == port &&
		normalizeClientLocale(previousLocale) == locale &&
		previousSnapshotMode == selectedSnapshotMode {
		configuration, configErr := serverConfiguration(config, pathSet.gamePath)
		if configErr != nil {
			return ServerConfiguration{}, fmt.Errorf("configRead: %w", configErr)
		}
		return configuration, nil
	}
	err = config.Set(game.ConfigServerPort, fmt.Sprintf("%d", port))
	if err != nil {
		return ServerConfiguration{}, fmt.Errorf("portSet: %w", err)
	}
	err = config.Set(game.ConfigClientLocale, locale)
	if err != nil {
		return ServerConfiguration{}, fmt.Errorf("localeSet: %w", err)
	}
	err = config.Set(game.ConfigSnapshotMode, string(selectedSnapshotMode))
	if err != nil {
		return ServerConfiguration{}, fmt.Errorf("snapshotModeSet: %w", err)
	}
	err = server.SaveLocalConfiguration(pathSet.configPath, config)
	if err != nil {
		return ServerConfiguration{}, fmt.Errorf("configSave: %w", err)
	}
	if gameServer == nil {
		configuration, configErr := serverConfiguration(config, pathSet.gamePath)
		if configErr != nil {
			return ServerConfiguration{}, fmt.Errorf("offlineRead: %w", configErr)
		}
		return configuration, nil
	}

	isNetworkChanged := isSetupChanged || previousPort != port
	if !isNetworkChanged {
		if previousSnapshotMode != selectedSnapshotMode {
			err = gameServer.SetSnapshotMode(string(selectedSnapshotMode))
			if err != nil {
				rollbackErr := config.Set(
					game.ConfigSnapshotMode, string(previousSnapshotMode),
				)
				if rollbackErr == nil {
					rollbackErr = server.SaveLocalConfiguration(pathSet.configPath, config)
				}
				if rollbackErr != nil {
					return ServerConfiguration{}, fmt.Errorf(
						"snapshotApply: %w; config rollback failed: %v", err, rollbackErr,
					)
				}
				return ServerConfiguration{}, fmt.Errorf("snapshotApply: %w", err)
			}
		}
		return serverConfiguration(config, pathSet.gamePath)
	}
	err = e.restartGameServer(pathSet)
	if err == nil {
		configuration, configErr := serverConfiguration(config, pathSet.gamePath)
		if configErr != nil {
			return ServerConfiguration{}, fmt.Errorf("configRead: %w", configErr)
		}
		return configuration, nil
	}
	restartErr := err
	for key, setting := range previousSettings {
		restoreErr := config.Set(key, setting)
		if restoreErr != nil {
			return ServerConfiguration{}, fmt.Errorf("setupRestore: %w", restoreErr)
		}
	}
	rollbackErr := config.Set(game.ConfigServerPort, fmt.Sprintf("%d", previousPort))
	if rollbackErr == nil {
		rollbackErr = config.Set(game.ConfigClientLocale, previousLocale)
	}
	if rollbackErr == nil {
		rollbackErr = config.Set(
			game.ConfigSnapshotMode, string(previousSnapshotMode),
		)
	}
	if rollbackErr == nil {
		rollbackErr = server.SaveLocalConfiguration(pathSet.configPath, config)
	}
	if rollbackErr != nil {
		return ServerConfiguration{}, fmt.Errorf(
			"serverRestart: %w; config rollback failed: %v", restartErr, rollbackErr,
		)
	}
	recoveryErr := e.restartGameServer(pathSet)
	if recoveryErr != nil {
		return ServerConfiguration{}, fmt.Errorf(
			"serverRestart: %w; previous configuration recovery failed: %v", restartErr, recoveryErr,
		)
	}
	return ServerConfiguration{}, fmt.Errorf("serverRestart: %w", restartErr)
}

func (e *App) restartGameServer(pathSet *spinnerPathSet) error {
	refreshedPathSet, err := resolveSpinnerPaths(filepath.Dir(pathSet.configPath))
	if err != nil {
		return fmt.Errorf("pathsRefresh: %w", err)
	}
	pathSet = refreshedPathSet
	e.mu.Lock()
	gameServer := e.serviceSet.gameServer
	serverDone := e.serviceSet.serverDone
	e.status.Server = "Restarting"
	e.status.ServerError = ""
	e.status.IsServerOnline = false
	e.status.Auth = "Restarting with server"
	e.status.AuthError = ""
	e.status.IsAuthOnline = false
	e.updatePlayReadyLocked()
	e.emitStatusLocked()
	e.mu.Unlock()
	if gameServer != nil {
		gameServer.Close()
	}
	e.waitForShutdown("Server restart", serverDone)
	e.mu.Lock()
	e.serviceSet.gameServer = nil
	e.serviceSet.serverDone = nil
	ctx := e.lifecycleCtx
	e.mu.Unlock()
	if ctx == nil {
		ctx = context.TODO()
	}
	err = e.prepareContent(ctx, pathSet)
	if err != nil {
		return fmt.Errorf("contentPrepare: %w", err)
	}
	err = e.startGameServer(ctx, pathSet)
	if err != nil {
		e.failSubsystem("Server", fmt.Errorf("restartStart: %w", err))
		return fmt.Errorf("restartStart: %w", err)
	}
	e.setSubsystem("Auth", "Online", true)
	e.mu.Lock()
	e.status.State = "ready"
	e.status.Message = "Server configuration updated"
	e.updatePlayReadyLocked()
	e.emitStatusLocked()
	e.mu.Unlock()
	return nil
}

func (e *App) spinnerPaths() (*spinnerPathSet, error) {
	e.mu.Lock()
	paths := e.serviceSet.paths
	e.mu.Unlock()
	if paths != nil {
		pathSet := *paths
		return &pathSet, nil
	}
	basePath, err := executableDirectory()
	if err != nil {
		return nil, fmt.Errorf("baseResolve: %w", err)
	}
	if !isLocalGameRoot(basePath) {
		return nil, errors.New("DarkSpinner must be installed beside the game before accessing configuration")
	}
	pathSet, err := resolveSpinnerBasePaths(basePath)
	if err != nil {
		return nil, fmt.Errorf("pathResolve: %w", err)
	}
	return pathSet, nil
}

func serverConfiguration(config *game.Config, gamePath string) (ServerConfiguration, error) {
	port, err := config.Uint16(game.ConfigServerPort)
	if err != nil {
		return ServerConfiguration{}, fmt.Errorf("portLoad: %w", err)
	}
	if port == 0 || port == ^uint16(0) {
		return ServerConfiguration{}, errors.New("server port must be between 1 and 65534")
	}
	locales, err := detectClientLocales(gamePath)
	if err != nil {
		return ServerConfiguration{}, fmt.Errorf("localeDetect: %w", err)
	}
	locale, err := resolveClientLocale(config.String(game.ConfigClientLocale), locales)
	if err != nil {
		return ServerConfiguration{}, fmt.Errorf("localeResolve: %w", err)
	}
	snapshotMode, err := snapshot.ParseMode(config.String(game.ConfigSnapshotMode))
	if err != nil {
		return ServerConfiguration{}, fmt.Errorf("snapshotModeLoad: %w", err)
	}
	return ServerConfiguration{
		BindHost:       config.String(game.ConfigServerBindHost),
		AdvertisedHost: config.String(game.ConfigServerAdvertisedHost),
		Port:           port,
		Locale:         locale,
		Locales:        locales,
		SnapshotMode:   string(snapshotMode),
	}, nil
}

func localServerAddress(gameServer *server.Server) (string, error) {
	if gameServer == nil {
		return "", errors.New("local server is not initialized")
	}
	port, err := gameServer.Config().Uint16(game.ConfigServerPort)
	if err != nil {
		return "", fmt.Errorf("serverPort: %w", err)
	}
	return fmt.Sprintf("127.0.0.1:%d", port), nil
}
