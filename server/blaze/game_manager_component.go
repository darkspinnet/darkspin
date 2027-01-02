package blaze

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/darkspinnet/darkspin/server/blaze/tdf"
	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/party"
	"github.com/darkspinnet/darkspin/server/pvp"
	"github.com/darkspinnet/darkspin/server/sporenet"
)

const returnToShipReason = uint64(6)
const matchmakingResultCreatedGame = uint64(0)
const matchmakingResultJoinedNewGame = uint64(1)
const matchmakingResultTimedOut = uint64(3)
const matchmakingResultCancelled = uint64(4)
const gameSlotTypePublicParticipant = uint64(0)
const gamePlayerStateConnecting = uint64(2)
const gamePlayerStateConnected = uint64(4)
const gameManagerErrorPermissionDenied = uint16(0x001e)
const gameManagerErrorInvalidSettings = uint16(0x0001)
const gameManagerErrorInProgress = uint16(0x000b)
const gameManagerErrorAlreadyMember = uint16(0x0067)
const gameManagerErrorEntryCriteria = uint16(0x006f)
const gameSetupContextCreate = uint64(0)
const gameSetupContextJoin = uint64(1)
const gameSetupContextIndirectJoin = uint64(2)
const gameSetupContextMatchmaking = uint64(3)
const gameSetupReasonDataless = uint8(0)
const gameSetupReasonIndirectJoin = uint8(2)
const gameSetupReasonMatchmaking = uint8(3)
const playgroupObjectType = uint64(1)

type tutorialCompleter interface {
	CompleteTutorial(context.Context, int64) (sporenet.TutorialCompletion, error)
}

type activeUserDirectory interface {
	UserByID(int64) *sporenet.User
}

type gameUserDirectory interface {
	tutorialCompleter
	activeUserDirectory
}

type partyDirectory interface {
	PartyForMember(int64) (party.Snapshot, bool)
}

// RegisterGameManagerComponent adds game creation and session lifecycle RPCs.
func RegisterGameManagerComponent(
	registry *Registry, gameManager *game.Manager, userDirectory gameUserDirectory,
	resumeSource game.ResumeSource, matchmaking *pvp.Matchmaking,
	partyDirectories ...partyDirectory,
) error {
	if gameManager == nil {
		return errors.New("register game manager component: nil game manager")
	}
	if userDirectory == nil {
		return errors.New("register game manager component: nil tutorial completer")
	}
	empty := func(context.Context, *Request) (*Response, error) { return &Response{}, nil }
	var partyDirectory partyDirectory
	if len(partyDirectories) != 0 {
		partyDirectory = partyDirectories[0]
	}
	if matchmaking == nil {
		return errors.New("register game manager component: nil matchmaking")
	}
	component := Component{ID: GameManagerComponentID, Name: "GameManager", Commands: map[uint16]Handler{
		0x01: createGameHandler(gameManager),
		0x02: destroyGameHandler(gameManager, resumeSource),
		0x03: advanceGameStateHandler(gameManager),
		0x04: empty,
		0x05: empty,
		0x07: empty,
		0x08: gamePlayerAttributeHandler(gameManager),
		0x09: joinGameHandler(gameManager),
		0x0b: removePlayerHandler(gameManager, userDirectory, resumeSource),
		0x0d: startMatchmakingHandler(
			matchmaking, gameManager, userDirectory, partyDirectory,
		),
		0x0e: cancelMatchmakingHandler(matchmaking),
		0x0f: finalizeGameHandler(gameManager),
		0x19: resetDedicatedServerHandler(gameManager, resumeSource, userDirectory, partyDirectory),
		0x1d: updateMeshHandler(gameManager),
	}}
	err := registry.Register(component)
	if err != nil {
		return fmt.Errorf("gameRegister: %w", err)
	}
	registry.mu.Lock()
	registry.gameManager = gameManager
	registry.mu.Unlock()
	return nil
}

func createGameHandler(gameManager *game.Manager) Handler {
	return func(_ context.Context, request *Request) (*Response, error) {
		instance := gameManager.Create()
		applyGameRequest(instance, request.Fields)
		err := request.QueueNotification(GameManagerComponentID, 0x64, []tdf.Field{
			tdf.FieldNamed("GID", tdf.IntegerValue(uint64(instance.ID))),
			tdf.FieldNamed("GSTA", tdf.IntegerValue(uint64(game.StateInitializing))),
		})
		if err != nil {
			return nil, fmt.Errorf("createState: %w", err)
		}
		return &Response{Fields: gameIDFields(instance.ID)}, nil
	}
}

func resetDedicatedServerHandler(
	gameManager *game.Manager, resumeSource game.ResumeSource,
	userDirectory activeUserDirectory, partyDirectory partyDirectory,
) Handler {
	return func(ctx context.Context, request *Request) (*Response, error) {
		user := requestUser(request)
		if user == nil {
			return &Response{ErrorCode: authInvalidUser}, nil
		}
		hostNetwork, err := sessionGameHostNetwork(
			request.Session, gameManager.HostNetwork(),
		)
		if err != nil {
			return nil, fmt.Errorf("resetHostNetwork: %w", err)
		}
		interruptedTutorialID, isTutorialInterrupted :=
			gameManager.RemoveTutorialForPlayer(user)
		if isTutorialInterrupted {
			discardGameCheckpoint(resumeSource, interruptedTutorialID)
		}
		instance, isRestored, err := restoreGameCheckpoint(ctx, gameManager, resumeSource, user)
		if err != nil {
			return nil, fmt.Errorf("resetRestore: %w", err)
		}
		if !isRestored {
			instance = gameManager.Create()
			applyGameRequest(instance, request.Fields)
			if hostNetwork != (game.NetworkPair{}) {
				instance.Info.HostNetwork = hostNetwork
			}
		} else {
			applyRestoredGameRequest(instance, request.Fields, hostNetwork)
		}
		account := user.View().Account
		if !isRestored && account.IsTutorialPending() {
			instance.Info.Mode = game.ModeTutorial
			instance.Info.Level = game.TutorialLevel
			instance.Info.Attributes["SelectedDifficulty"] = "0"
		} else if !isRestored && instance.Info.Attributes["GameType"] == "3" {
			if account.UnlockPVPDecks == 0 {
				gameManager.Remove(instance.ID)
				return &Response{ErrorCode: gameManagerErrorEntryCriteria}, nil
			}
			instance.Info.Mode = game.ModeArena
			instance.Info.Level = game.RandomArenaLevel()
			instance.Info.Name = "Darkspin Arena"
			instance.Info.TeamCapacity = 2
			instance.Info.Attributes["SelectedDifficulty"] = "0"
		} else if !isRestored && instance.Info.Attributes["GameType"] == "2" && instance.Info.Level == "" {
			instance.Info.Mode = game.ModeChain
			selection := account.ChainProgression + 1
			rawSelection := instance.Info.Attributes["SelectedDifficulty"]
			if rawSelection != "" {
				parsedSelection, parseErr := strconv.ParseUint(rawSelection, 10, 32)
				if parseErr != nil {
					gameManager.Remove(instance.ID)
					return &Response{ErrorCode: gameManagerErrorInvalidSettings}, nil
				}
				selection = uint32(parsedSelection)
			}
			// Fang reserves selection 73 for the Darkspin Survival button.
			if selection == 73 {
				instance.Info.IsSurvival = true
				instance.Info.SurvivalRound = 1
				selection = max(1, min(game.FinalCampaignStage, account.Level))
				instance.Info.SurvivalStart = selection
			}
			if selection == 0 || !instance.Info.IsSurvival && selection > account.ChainProgression+1 {
				gameManager.Remove(instance.ID)
				return &Response{ErrorCode: gameManagerErrorEntryCriteria}, nil
			}
			level, isFound := gameManager.ChainLevelForSelection(selection)
			if !isFound {
				gameManager.Remove(instance.ID)
				return &Response{ErrorCode: gameManagerErrorInvalidSettings}, nil
			}
			instance.Info.Level = level
			instance.Info.Attributes["SelectedDifficulty"] = strconv.FormatUint(uint64(selection), 10)
		}
		warpLevel := ""
		if !isRestored && instance.Info.Mode == game.ModeChain {
			queuedLevel, isWarpFound := gameManager.CampaignWarp(user.Account.ID)
			if instance.Info.IsSurvival {
				instance.Info.Level = game.SurvivalLevel(instance.RunSeed, 1)
				instance.Info.IsWarped = true
			} else if isWarpFound {
				warpLevel = queuedLevel
				instance.Info.Level = queuedLevel
				instance.Info.IsWarped = true
			}
		}
		if !instance.AddPlayer(user) {
			rollbackResetGame(gameManager, instance, user, isRestored)
			logGameRequest(request,
				"game_create remote_ip=%q account=%q game_id=%d result=%q reason=%q",
				sessionRemoteIP(request.Session), user.LoginName, instance.ID,
				"rejected", "active_game",
			)
			return &Response{ErrorCode: 0x0004}, nil
		}
		if !isRestored {
			err = reservePartyGame(instance, user, userDirectory, partyDirectory)
			if err != nil {
				rollbackResetGame(gameManager, instance, user, false)
				return &Response{ErrorCode: 0x0004}, nil
			}
			err = gameManager.SelectCampaignDestination(instance)
			if err != nil {
				rollbackResetGame(gameManager, instance, user, false)
				return &Response{ErrorCode: gameManagerErrorInvalidSettings}, nil
			}
			if instance.Info.Mode == game.ModeArena {
				err = assignDirectArenaTeams(instance)
				if err != nil {
					rollbackResetGame(gameManager, instance, user, false)
					return &Response{ErrorCode: gameManagerErrorInvalidSettings}, nil
				}
			}
		}
		logGameRequest(request,
			"game_create remote_ip=%q account=%q game_id=%d mode=%d level=%q attributes=%v host_internal=%d:%d host_external=%d:%d topology=%d",
			sessionRemoteIP(request.Session), user.LoginName, instance.ID, instance.Info.Mode, instance.Info.Level,
			instance.Info.Attributes, instance.Info.HostNetwork.Internal.IP, instance.Info.HostNetwork.Internal.Port,
			instance.Info.HostNetwork.External.IP, instance.Info.HostNetwork.External.Port, instance.Info.NetworkTopology,
		)
		err = request.QueueNotification(GameManagerComponentID, 0x0f, gameIDFields(instance.ID))
		if err != nil {
			rollbackResetGame(gameManager, instance, user, isRestored)
			return nil, fmt.Errorf("resetNotify: %w", err)
		}
		err = queueGameSetupRoster(request, instance, gameSetupContextIndirectJoin, nil)
		if err != nil {
			rollbackResetGame(gameManager, instance, user, isRestored)
			return nil, fmt.Errorf("rosterNotify: %w", err)
		}
		if warpLevel != "" && instance.IsWarped() {
			gameManager.ConsumeCampaignWarp(user.Account.ID, warpLevel)
		}
		return &Response{Fields: gameIDFields(instance.ID)}, nil
	}
}

func sessionGameHostNetwork(
	session *Session, fallback game.NetworkPair,
) (game.NetworkPair, error) {
	if session == nil || session.conn == nil {
		return fallback, nil
	}
	// Dedicated deployments can accept TCP on a private container interface
	// while advertising a public gameplay endpoint. Build 103 matches the UDP
	// open reply against the address originally given to RakPeer.Connect.
	// Replacing that endpoint with LocalAddr makes redirected replies fail
	// the native pending-address lookup despite arriving successfully.
	advertisedIP := net.IPv4(
		byte(fallback.External.IP>>24), byte(fallback.External.IP>>16),
		byte(fallback.External.IP>>8), byte(fallback.External.IP),
	)
	if fallback.External.IP != 0 && !advertisedIP.IsLoopback() {
		return fallback, nil
	}
	localHost, _, err := net.SplitHostPort(session.conn.LocalAddr().String())
	if err != nil {
		return game.NetworkPair{}, fmt.Errorf("localAddressSplit: %w", err)
	}
	localIP := net.ParseIP(localHost).To4()
	if localIP == nil {
		return game.NetworkPair{}, fmt.Errorf("localAddressIPv4: invalid %q", localHost)
	}
	address := uint32(localIP[0])<<24 |
		uint32(localIP[1])<<16 |
		uint32(localIP[2])<<8 |
		uint32(localIP[3])
	fallback.Internal.IP = address
	fallback.External.IP = address
	return fallback, nil
}

// rollbackResetGame preserves an already-restored co-op shell when one
// reconnecting member cannot finish its Blaze setup. Fresh games have no
// prior participants to protect and are retired as one transaction.
func rollbackResetGame(
	gameManager *game.Manager, instance *game.Instance,
	user *sporenet.User, isRestored bool,
) {
	if gameManager == nil || instance == nil {
		return
	}
	if !isRestored {
		gameManager.Remove(instance.ID)
		return
	}
	if user != nil {
		instance.RemovePlayer(user.Account.ID)
	}
	if instance.ParticipantCount() == 0 {
		gameManager.Remove(instance.ID)
	}
}

func reservePartyGame(
	instance *game.Instance, actor *sporenet.User,
	userDirectory activeUserDirectory, partyDirectory partyDirectory,
) error {
	if instance == nil || actor == nil || partyDirectory == nil {
		return nil
	}
	partySnapshot, isFound := partyDirectory.PartyForMember(actor.Account.ID)
	if !isFound || len(partySnapshot.Members) <= 1 {
		return nil
	}
	if partySnapshot.LeaderID != actor.Account.ID {
		return errors.New("game party leader required")
	}
	if userDirectory == nil {
		return errors.New("game party directory unavailable")
	}
	instance.Info.PlaygroupID = strconv.FormatUint(uint64(partySnapshot.ID), 10)
	instance.Info.Attributes["PlaygroupKey"] = instance.Info.PlaygroupID
	instance.Info.Attributes["ExpectedPlayerCount"] = strconv.Itoa(len(partySnapshot.Members))
	instance.SetExpectedPlayerCount(uint16(len(partySnapshot.Members)))
	instance.SetMaxPlayers(uint16(len(partySnapshot.Members)))
	instance.ReserveAdmission()
	for memberIndex, member := range partySnapshot.Members {
		if member.ID == actor.Account.ID {
			continue
		}
		user := userDirectory.UserByID(member.ID)
		if user == nil {
			return fmt.Errorf("game party member %d unavailable", member.JoinOrdinal)
		}
		err := instance.AddPlayerAtSlot(user, uint16(memberIndex))
		if err != nil {
			return fmt.Errorf("game party member[%d]: %w", member.JoinOrdinal, err)
		}
	}
	return nil
}

func assignDirectArenaTeams(instance *game.Instance) error {
	if instance == nil {
		return errors.New("direct arena unavailable")
	}
	teamAttributes := [2][2]string{
		{"CustomTeam11", "CustomTeam12"},
		{"CustomTeam21", "CustomTeam22"},
	}
	assignedIDs := make(map[int64]struct{}, instance.ParticipantCount())
	for team, attributes := range teamAttributes {
		for _, attribute := range attributes {
			rawID := strings.TrimSpace(instance.Info.Attributes[attribute])
			if rawID == "" {
				continue
			}
			memberID, err := strconv.ParseInt(rawID, 10, 64)
			if err != nil || memberID <= 0 {
				return fmt.Errorf("direct arena %s invalid", attribute)
			}
			if _, isAssigned := assignedIDs[memberID]; isAssigned {
				return fmt.Errorf("direct arena member %d duplicated", memberID)
			}
			if !instance.AssignPlayerTeam(memberID, uint16(team+1)) {
				return fmt.Errorf("direct arena member %d unavailable", memberID)
			}
			assignedIDs[memberID] = struct{}{}
		}
	}
	if len(assignedIDs) != int(instance.ParticipantCount()) {
		return errors.New("direct arena roster incomplete")
	}
	return nil
}

// applyRestoredGameRequest refreshes connection-scoped Blaze metadata while
// preserving the mission identity and participant barrier owned by the
// checkpoint. A restarted client still supplies the ordinary capacity and
// topology envelope required by build 103.
func applyRestoredGameRequest(
	instance *game.Instance, fields []tdf.Field, hostNetwork game.NetworkPair,
) {
	if instance == nil {
		return
	}
	level := instance.Info.Level
	mode := instance.Info.Mode
	difficulty := instance.Info.Attributes["SelectedDifficulty"]
	expectedPlayerCount := instance.ParticipantCount()
	applyGameRequest(instance, fields)
	instance.Info.Level = level
	instance.Info.Mode = mode
	instance.Info.Attributes["SelectedDifficulty"] = difficulty
	instance.Info.Attributes["ExpectedPlayerCount"] = strconv.FormatUint(
		uint64(expectedPlayerCount), 10,
	)
	instance.SetExpectedPlayerCount(expectedPlayerCount)
	instance.SetMaxPlayers(max(instance.Info.MaxPlayers, expectedPlayerCount))
	if hostNetwork != (game.NetworkPair{}) {
		instance.Info.HostNetwork = hostNetwork
	}
}

func restoreGameCheckpoint(
	ctx context.Context, gameManager *game.Manager, resumeSource game.ResumeSource,
	user *sporenet.User,
) (*game.Instance, bool, error) {
	if resumeSource == nil || user == nil {
		return nil, false, nil
	}
	checkpoint, isFound, err := resumeSource.FindResume(ctx, user.Account.ID)
	if err != nil {
		return nil, false, fmt.Errorf("checkpointFind: %w", err)
	}
	if !isFound {
		return nil, false, nil
	}
	instance, err := gameManager.Restore(checkpoint, user)
	if err != nil {
		return nil, false, fmt.Errorf("checkpointGame: %w", err)
	}
	return instance, true, nil
}

func destroyGameHandler(
	gameManager *game.Manager, resumeSource game.ResumeSource,
) Handler {
	return func(ctx context.Context, request *Request) (*Response, error) {
		gameID := uint32(fieldInteger(request.Fields, "GID"))
		instance := gameManager.Game(gameID)
		user := requestUser(request)
		if instance != nil && (user == nil || instance.HostUserID() != user.Account.ID) {
			account := ""
			if user != nil {
				account = user.LoginName
			}
			logGameRequest(request,
				"game_destroy remote_ip=%q account=%q game_id=%d result=%q reason=%q reason_code=%d",
				sessionRemoteIP(request.Session), account, gameID, "ignored", "not_host",
				fieldInteger(request.Fields, "REAS"),
			)
			return &Response{ErrorCode: gameManagerErrorPermissionDenied}, nil
		}
		var players []*sporenet.User
		if instance != nil {
			players = instance.Players()
		}
		isCampaignCashOut := instance != nil && user != nil && instance.IsCampaignCashOut(user.Account.ID)
		if isCampaignCashOut && len(players) > 1 {
			gameManager.RemoveMember(gameID, user.Account.ID)
			err := queueGameNotification(request, players, 0x28, []tdf.Field{
				tdf.FieldNamed("CNTX", tdf.IntegerValue(0)),
				tdf.FieldNamed("GID", tdf.IntegerValue(uint64(gameID))),
				tdf.FieldNamed("PID", tdf.IntegerValue(uint64(user.Account.ID))),
				tdf.FieldNamed("REAS", tdf.IntegerValue(returnToShipReason)),
			})
			if err != nil {
				return nil, fmt.Errorf("destroyCashOutMember: %w", err)
			}
			err = finishCampaignCashOutParty(ctx, request, user.Account.ID)
			if err != nil {
				return nil, fmt.Errorf("destroyCashOutParty: %w", err)
			}
			return &Response{Fields: gameIDFields(gameID)}, nil
		}
		account := ""
		if user != nil {
			account = user.LoginName
		}
		logGameRequest(request,
			"game_destroy remote_ip=%q account=%q game_id=%d result=%q reason_code=%d",
			sessionRemoteIP(request.Session), account, gameID, "accepted",
			fieldInteger(request.Fields, "REAS"),
		)
		gameManager.Remove(gameID)
		discardGameCheckpoint(resumeSource, gameID)
		// Build 103 E0C95F ignores GameRemoved except on the topology host
		// for peer-hosted games. Other clients need their own PlayerRemoved.
		for _, player := range players {
			if player == nil || player.Account.ID == user.Account.ID &&
				(instance.Info.NetworkTopology == 1 || instance.Info.NetworkTopology == 0x84) {
				continue
			}
			err := request.QueueUserNotification(player.Account.ID, GameManagerComponentID, 0x28, []tdf.Field{
				tdf.FieldNamed("CNTX", tdf.IntegerValue(0)),
				tdf.FieldNamed("GID", tdf.IntegerValue(uint64(gameID))),
				tdf.FieldNamed("PID", tdf.IntegerValue(uint64(player.Account.ID))),
				tdf.FieldNamed("REAS", tdf.IntegerValue(4)), // GAME_DESTROYED
			})
			if err != nil {
				return nil, fmt.Errorf("destroyPlayer: %w", err)
			}
		}
		err := queueGameNotification(request, players, 0x10, []tdf.Field{
			tdf.FieldNamed("GID", tdf.IntegerValue(uint64(gameID))),
			tdf.FieldNamed("REAS", tdf.IntegerValue(fieldInteger(request.Fields, "REAS"))),
		})
		if err != nil {
			return nil, fmt.Errorf("destroyNotify: %w", err)
		}
		if isCampaignCashOut {
			err = finishCampaignCashOutParty(ctx, request, user.Account.ID)
			if err != nil {
				return nil, fmt.Errorf("destroySoloParty: %w", err)
			}
		}
		return &Response{Fields: gameIDFields(gameID)}, nil
	}
}

func joinGameHandler(gameManager *game.Manager) Handler {
	return func(_ context.Context, request *Request) (*Response, error) {
		user := requestUser(request)
		if user == nil {
			return &Response{ErrorCode: authInvalidUser}, nil
		}
		gameID := uint32(fieldInteger(request.Fields, "GID"))
		instance := gameManager.Game(gameID)
		if instance == nil {
			return &Response{ErrorCode: 0x0002}, nil
		}
		isReserved := instance.HasPlayer(user.Account.ID)
		if instance.IsAdmissionReserved() && !isReserved {
			return &Response{ErrorCode: gameManagerErrorPermissionDenied}, nil
		}
		hostNetwork, err := sessionGameHostNetwork(
			request.Session, instance.Info.HostNetwork,
		)
		if err != nil {
			return nil, fmt.Errorf("joinHostNetwork: %w", err)
		}
		err = gameManager.ValidateCampaignAdmission(instance, user.PresenceSnapshot().ChainProgression)
		if err != nil {
			return &Response{ErrorCode: gameManagerErrorEntryCriteria}, nil
		}
		existingPlayers := instance.Players()
		if !instance.AddPlayer(user) {
			if instance.IsStartPublished() {
				return &Response{ErrorCode: gameManagerErrorInProgress}, nil
			}
			if currentGameID := user.CurrentGameID(); currentGameID != 0 && currentGameID != gameID {
				return &Response{ErrorCode: gameManagerErrorAlreadyMember}, nil
			}
			return &Response{ErrorCode: 0x0004}, nil
		}
		isLiveRejoin := isReserved && instance.IsStartPublished()
		setupContext := gameSetupContextJoin
		if gameManager.IsScenarioContinueHost(gameID, user.Account.ID) {
			setupContext = gameSetupContextCreate
			logGameRequest(request, "scenario_continue_setup game_id=%d context=%d", gameID, setupContext)
		}
		setupFields, err := gameSetupFields(
			instance, user, setupContext, 0, 0, hostNetwork, nil,
		)
		if err != nil {
			return nil, fmt.Errorf("joinSetupFields: %w", err)
		}
		err = request.QueueUserNotification(
			user.Account.ID, GameManagerComponentID, 0x14,
			setupFields,
		)
		if err != nil {
			return nil, fmt.Errorf("joinSetup: %w", err)
		}
		if isLiveRejoin {
			// Build 103 0xC3A9D0 posts the local joined event only on 0x1e.
			err = queuePlayerConnected(request, []*sporenet.User{user}, gameID, user.Account.ID)
			if err != nil {
				return nil, fmt.Errorf("rejoinComplete: %w", err)
			}
		}
		joiningFields := []tdf.Field{
			tdf.FieldNamed("GID", tdf.IntegerValue(uint64(gameID))),
			tdf.FieldNamed("PDAT", tdf.StructValue(gamePlayerFields(instance, user)...)),
		}
		if !isReserved {
			for _, existing := range existingPlayers {
				err = request.QueueUserNotification(existing.Account.ID, GameManagerComponentID, 0x15, joiningFields)
				if err != nil {
					return nil, fmt.Errorf("joinExisting: %w", err)
				}
			}
		}
		return &Response{Fields: gameIDFields(gameID)}, nil
	}
}

func removePlayerHandler(
	gameManager *game.Manager, completer tutorialCompleter,
	resumeSource game.ResumeSource,
) Handler {
	return func(ctx context.Context, request *Request) (*Response, error) {
		gameID := uint32(fieldInteger(request.Fields, "GID"))
		personaID := int64(fieldInteger(request.Fields, "PID"))
		reason := fieldInteger(request.Fields, "REAS")
		logGameRequest(request,
			"game_remove remote_ip=%q game_id=%d persona_id=%d reason=%d context=%d",
			sessionRemoteIP(request.Session), gameID, personaID, reason, fieldInteger(request.Fields, "CNTX"),
		)
		instance := gameManager.Game(gameID)
		var players []*sporenet.User
		isGameDestroyed := false
		isCampaignCashOut := false
		isCampaignDeparture := false
		var waitingGame *game.Instance
		if instance != nil {
			players = instance.Players()
			user := requestUser(request)
			isCampaignCashOut = user != nil && user.Account.ID == personaID && instance.IsCampaignCashOut(personaID)
			isSelfLeave := !isCampaignCashOut && reason == returnToShipReason && user != nil &&
				user.Account.ID == personaID
			if isSelfLeave && instance.ConsumeLaunchHandoffRemoval(personaID) {
				logGameRequest(request,
					"game_remove_preserved account=%q game_id=%d persona_id=%d reason=%d context=%d transition=%q",
					user.LoginName, gameID, personaID, reason,
					fieldInteger(request.Fields, "CNTX"), "campaign_launch_handoff",
				)
				return &Response{}, nil
			}
			if isSelfLeave && len(players) == 1 && fieldInteger(request.Fields, "CNTX") == 0 {
				isPending, isLoading := instance.AwaitBotHostLoading(personaID)
				if isLoading {
					logGameRequest(request, "game_remove_preserved game_id=%d persona_id=%d transition=bot_host_loading",
						gameID, personaID)
					return &Response{}, nil
				}
				if isPending {
					logGameRequest(request, "playerPrepare failed: bot host left before loading game_id=%d persona_id=%d reason=%d",
						gameID, personaID, reason)
				}
			}
			// Aborting leaves only this member while a co-op teammate remains.
			// RemoveMember transfers host ownership through the normal roster path.
			// Build 103 also removes itself while opening Arena results. Its
			// departure must not destroy the opponent's pending results screen.
			isGameAbort := reason == returnToShipReason && user != nil &&
				user.Account.ID == personaID && instance.HostUserID() == personaID &&
				instance.Info.Mode != game.ModeArena &&
				(instance.Info.Mode != game.ModeChain || len(players) <= 1)
			if !isCampaignCashOut && reason == returnToShipReason && user != nil &&
				user.Account.ID == personaID &&
				gameManager.CanResumeDefeatedMember(gameID, personaID) {
				logGameRequest(request,
					"game_remove_preserved account=%q game_id=%d persona_id=%d reason=%d transition=%q",
					user.LoginName, gameID, personaID, reason, "defeated_coop_resume",
				)
				return &Response{}, nil
			}
			isCampaignDeparture = instance.Info.Mode == game.ModeChain && reason == returnToShipReason &&
				user != nil && user.Account.ID == personaID && user.CurrentGameID() == gameID && len(players) > 1
			isTutorialReturn := reason == returnToShipReason && instance.Info.Mode == game.ModeTutorial &&
				instance.Info.Level == game.TutorialLevel && instance.IsTutorialComplete(personaID) &&
				user != nil && user.Account.ID == personaID
			if isTutorialReturn {
				_, err := completer.CompleteTutorial(ctx, personaID)
				if err != nil {
					return nil, fmt.Errorf("removeTutorial: %w", err)
				}
			}
			if isGameAbort {
				gameManager.Remove(gameID)
				discardGameCheckpoint(resumeSource, gameID)
				isGameDestroyed = true
			} else if waitingGame = gameManager.RemoveWaitingCampaignMember(gameID, personaID); waitingGame == nil {
				gameManager.RemoveMember(gameID, personaID)
			}
		}
		if isGameDestroyed {
			err := queueGameNotification(request, players, 0x28, []tdf.Field{
				tdf.FieldNamed("CNTX", tdf.IntegerValue(0)),
				tdf.FieldNamed("GID", tdf.IntegerValue(uint64(gameID))),
				tdf.FieldNamed("PID", tdf.IntegerValue(uint64(personaID))),
				tdf.FieldNamed("REAS", tdf.IntegerValue(reason)),
			})
			if err != nil {
				return nil, fmt.Errorf("removeAbortNotify: %w", err)
			}
			err = queueGameNotification(request, players, 0x10, []tdf.Field{
				tdf.FieldNamed("GID", tdf.IntegerValue(uint64(gameID))),
				tdf.FieldNamed("REAS", tdf.IntegerValue(reason)),
			})
			if err != nil {
				return nil, fmt.Errorf("removeDestroyNotify: %w", err)
			}
			err = finishGameMemberPartyLeave(ctx, request, personaID, isCampaignCashOut)
			if err != nil {
				return nil, fmt.Errorf("removeAbortParty: %w", err)
			}
			return &Response{}, nil
		}
		err := queueGameNotification(request, players, 0x28, []tdf.Field{
			tdf.FieldNamed("CNTX", tdf.IntegerValue(0)),
			tdf.FieldNamed("GID", tdf.IntegerValue(uint64(gameID))),
			tdf.FieldNamed("PID", tdf.IntegerValue(uint64(personaID))),
			tdf.FieldNamed("REAS", tdf.IntegerValue(fieldInteger(request.Fields, "REAS"))),
		})
		if err != nil {
			return nil, fmt.Errorf("removeNotify: %w", err)
		}
		err = startRemainingCampaign(request, waitingGame)
		if err != nil {
			return nil, fmt.Errorf("removeStart: %w", err)
		}
		err = finishGameMemberPartyLeave(ctx, request, personaID, isCampaignCashOut || isCampaignDeparture)
		if err != nil {
			return nil, fmt.Errorf("removeMemberParty: %w", err)
		}
		return &Response{}, nil
	}
}

func discardGameCheckpoint(resumeSource game.ResumeSource, gameID uint32) {
	repository, isSupported := resumeSource.(game.ResumeRepository)
	if !isSupported || gameID == 0 {
		return
	}
	repository.Discard(uint64(gameID))
}

func finalizeGameHandler(gameManager *game.Manager) Handler {
	return func(_ context.Context, request *Request) (*Response, error) {
		user := requestUser(request)
		if user == nil {
			return &Response{ErrorCode: authInvalidUser}, nil
		}
		instance := gameManager.Game(user.CurrentGameID())
		if instance == nil {
			return &Response{}, nil
		}
		if instance.HostUserID() != user.Account.ID {
			return &Response{ErrorCode: gameManagerErrorPermissionDenied}, nil
		}
		isFinalized := instance.FinalizePreGame()
		if !isFinalized {
			return &Response{Fields: gameIDFields(instance.ID)}, nil
		}
		players := instance.Players()
		err := queueGameNotification(request, players, 0x64, []tdf.Field{
			tdf.FieldNamed("GID", tdf.IntegerValue(uint64(instance.ID))),
			tdf.FieldNamed("GSTA", tdf.IntegerValue(uint64(game.StatePreGame))),
		})
		if err != nil {
			return nil, fmt.Errorf("finalizePreGame: %w", err)
		}
		_, isPublicationPending := instance.MarkPlayerReady(user.Account.ID)
		if !isPublicationPending {
			return &Response{Fields: gameIDFields(instance.ID)}, nil
		}
		err = publishGameStart(request, instance)
		if err != nil {
			return nil, fmt.Errorf("finalizeStart: %w", err)
		}
		return &Response{Fields: gameIDFields(instance.ID)}, nil
	}
}

func startRemainingCampaign(req *Request, instance *game.Instance) error {
	if instance == nil {
		return nil
	}
	isStarted, isPending := instance.TryStartReadyPlayers()
	if !isStarted || !isPending {
		return nil
	}
	err := publishGameStart(req, instance)
	if err != nil {
		return fmt.Errorf("remainingStart: %w", err)
	}
	return nil
}

func queuePlayerConnected(req *Request, players []*sporenet.User, gameID uint32, playerID int64) error {
	fields := []tdf.Field{
		tdf.FieldNamed("GID", tdf.IntegerValue(uint64(gameID))),
		tdf.FieldNamed("PID", tdf.IntegerValue(uint64(playerID))),
	}
	err := queueGameNotification(req, players, 0x74, append(fields,
		tdf.FieldNamed("STAT", tdf.IntegerValue(gamePlayerStateConnected))))
	if err != nil {
		return fmt.Errorf("joinStatus: %w", err)
	}
	err = queueGameNotification(req, players, 0x1e, fields)
	if err != nil {
		return fmt.Errorf("joinComplete: %w", err)
	}
	return nil
}

func publishGameStart(request *Request, instance *game.Instance) error {
	if request == nil || instance == nil {
		return errors.New("game start unavailable")
	}
	players := instance.Players()
	err := queueGameNotification(request, players, 0x64, []tdf.Field{
		tdf.FieldNamed("GID", tdf.IntegerValue(uint64(instance.ID))),
		tdf.FieldNamed("GSTA", tdf.IntegerValue(uint64(game.StateInGame))),
	})
	if err != nil {
		instance.CancelStartPublication()
		return fmt.Errorf("startState: %w", err)
	}
	for _, player := range players {
		isJoinPublicationReserved := instance.ReservePlayerJoinPublication(
			player.Account.ID,
		)
		if !isJoinPublicationReserved {
			continue
		}
		err = queuePlayerConnected(request, players, instance.ID, player.Account.ID)
		if err != nil {
			instance.CancelPlayerJoinPublication(player.Account.ID)
			instance.CancelStartPublication()
			return fmt.Errorf("startJoin[%d]: %w", player.Account.ID, err)
		}
	}
	instance.MarkStartPublished()
	return nil
}

func advanceGameStateHandler(gameManager *game.Manager) Handler {
	return func(_ context.Context, request *Request) (*Response, error) {
		gameID := uint32(fieldInteger(request.Fields, "GID"))
		state := game.SessionState(fieldInteger(request.Fields, "GSTA"))
		instance := gameManager.Game(gameID)
		var players []*sporenet.User
		if instance != nil {
			if state == game.StateInGame {
				user := requestUser(request)
				if user == nil {
					return &Response{ErrorCode: authInvalidUser}, nil
				}
				_, isPublicationPending := instance.MarkPlayerReady(user.Account.ID)
				if !isPublicationPending {
					return &Response{}, nil
				}
			} else {
				instance.SetState(state)
			}
			players = instance.Players()
		}
		if instance != nil && state == game.StateInGame {
			err := publishGameStart(request, instance)
			if err != nil {
				return nil, fmt.Errorf("stateStart: %w", err)
			}
			return &Response{}, nil
		}
		err := queueGameNotification(request, players, 0x64, []tdf.Field{
			tdf.FieldNamed("GID", tdf.IntegerValue(uint64(gameID))),
			tdf.FieldNamed("GSTA", tdf.IntegerValue(uint64(state))),
		})
		if err != nil {
			return nil, fmt.Errorf("stateNotify: %w", err)
		}
		return &Response{}, nil
	}
}

func logGameRequest(request *Request, format string, arguments ...any) {
	if request == nil {
		return
	}
	if request.Session == nil {
		return
	}
	if request.Session.server == nil {
		return
	}
	if request.Session.server.logger == nil {
		return
	}
	request.Session.server.logger.Printf(format, arguments...)
}

func queueGameNotification(request *Request, players []*sporenet.User, command uint16, fields []tdf.Field) error {
	for index, player := range players {
		if player == nil {
			continue
		}
		err := request.QueueUserNotification(player.Account.ID, GameManagerComponentID, command, fields)
		if err != nil {
			return fmt.Errorf("gameNotify[%d]: %w", index, err)
		}
	}
	return nil
}

// queueGameSetupRoster projects one complete, stable game roster to every
// initially admitted member. PROS already owns those player records; repeating
// them as player-joining notifications makes a non-host client tear down its
// freshly installed game.
func queueGameSetupRoster(
	request *Request, instance *game.Instance, setupContext uint64,
	matchmakingSessions []pvp.MatchmakingSession,
) error {
	if request == nil || instance == nil {
		return errors.New("game roster unavailable")
	}
	players := instance.Players()
	if len(players) == 0 {
		return errors.New("game roster empty")
	}
	if request.Session == nil || request.Session.server == nil {
		return errors.New("game roster session unavailable")
	}
	matchmakingSessionIDsByUser := make(map[int64]uint64, len(matchmakingSessions))
	matchmakingSessionsByUser := make(map[int64]pvp.MatchmakingSession, len(matchmakingSessions))
	playerSessionIDsByUser := make(map[int64]uint32, len(matchmakingSessions))
	for _, matchmakingSession := range matchmakingSessions {
		matchmakingSessionIDsByUser[matchmakingSession.UserID] = matchmakingSession.ID
		matchmakingSessionsByUser[matchmakingSession.UserID] = matchmakingSession
		if setupContext != gameSetupContextMatchmaking {
			continue
		}
		playerSessions := request.Session.server.sessionsForUser(matchmakingSession.UserID)
		if len(playerSessions) != 1 {
			return fmt.Errorf(
				"gamePlayerSession[%d]: got %d", matchmakingSession.UserID,
				len(playerSessions),
			)
		}
		playerSessionIDsByUser[matchmakingSession.UserID] = playerSessions[0].ID
	}
	for recipientIndex, recipient := range players {
		recipientContext := setupContext
		if setupContext == gameSetupContextIndirectJoin &&
			recipient.Account.ID == instance.HostUserID() {
			recipientContext = gameSetupContextCreate
		}
		matchmakingSessionID := uint64(0)
		setupPlaygroupID := uint32(0)
		if setupContext == gameSetupContextMatchmaking {
			var isMatchmakingSessionFound bool
			matchmakingSessionID, isMatchmakingSessionFound =
				matchmakingSessionIDsByUser[recipient.Account.ID]
			if !isMatchmakingSessionFound || matchmakingSessionID == 0 {
				return fmt.Errorf("gameSetupSession[%d]: missing", recipientIndex)
			}
			matchmakingSession := matchmakingSessionsByUser[recipient.Account.ID]
			setupPlaygroupID = matchmakingSession.PartyID
			if matchmakingSession.OwnerID != 0 &&
				matchmakingSession.OwnerID != recipient.Account.ID {
				recipientContext = gameSetupContextIndirectJoin
				matchmakingSessionID = 0
			}
		}
		recipientSessions := request.Session.server.sessionsForUser(recipient.Account.ID)
		for sessionIndex, recipientSession := range recipientSessions {
			hostNetwork, err := sessionGameHostNetwork(
				recipientSession, instance.Info.HostNetwork,
			)
			if err != nil {
				return fmt.Errorf(
					"gameHostNetwork[%d:%d]: %w", recipientIndex, sessionIndex, err,
				)
			}
			setupFields, err := gameSetupFields(
				instance, recipient, recipientContext, matchmakingSessionID,
				setupPlaygroupID, hostNetwork, playerSessionIDsByUser,
			)
			if err != nil {
				return fmt.Errorf(
					"gameSetupFields[%d:%d]: %w", recipientIndex, sessionIndex, err,
				)
			}
			err = request.QueueSessionNotification(
				recipientSession, GameManagerComponentID, 0x14, setupFields,
			)
			if err != nil {
				return fmt.Errorf(
					"gameSetup[%d:%d]: %w", recipientIndex, sessionIndex, err,
				)
			}
		}
	}
	return nil
}

func cancelMatchmakingHandler(matchmaking *pvp.Matchmaking) Handler {
	return func(_ context.Context, request *Request) (*Response, error) {
		sessionID := fieldInteger(request.Fields, "MSID")
		user := requestUser(request)
		if user == nil {
			logGameRequest(request,
				"matchmaking_cancel remote_ip=%q session_id=%d result=%q reason=%q",
				sessionRemoteIP(request.Session), sessionID, "rejected", "invalid_user",
			)
			return &Response{Fields: []tdf.Field{tdf.FieldNamed("MSID", tdf.IntegerValue(sessionID))}}, nil
		}
		isCancelled := matchmaking.Cancel(user.Account.ID, sessionID)
		if isCancelled {
			err := request.QueueNotification(GameManagerComponentID, 0x0a, []tdf.Field{
				tdf.FieldNamed("MAXF", tdf.IntegerValue(0)),
				tdf.FieldNamed("MSID", tdf.IntegerValue(sessionID)),
				tdf.FieldNamed("RSLT", tdf.IntegerValue(matchmakingResultCancelled)),
				tdf.FieldNamed("USID", tdf.IntegerValue(uint64(user.Account.ID))),
			})
			if err != nil {
				return nil, fmt.Errorf("matchNotify: %w", err)
			}
		}
		logGameRequest(request,
			"matchmaking_cancel remote_ip=%q account=%q session_id=%d result=%q removed=%t",
			sessionRemoteIP(request.Session), user.LoginName, sessionID, "cancelled", isCancelled,
		)
		return &Response{Fields: []tdf.Field{tdf.FieldNamed("MSID", tdf.IntegerValue(sessionID))}}, nil
	}
}

func startMatchmakingHandler(
	matchmaking *pvp.Matchmaking, gameManager *game.Manager,
	userDirectory activeUserDirectory, partyDirectory partyDirectory,
) Handler {
	return func(ctx context.Context, request *Request) (*Response, error) {
		user := requestUser(request)
		if user == nil {
			return &Response{ErrorCode: matchmakingAuthenticationRequired}, nil
		}
		if user.CurrentGameID() != 0 {
			return &Response{ErrorCode: gameManagerErrorAlreadyMember}, nil
		}
		timeout, err := matchmakingTimeout(request.Fields)
		if err != nil {
			logGameRequest(request, "matchmaking_start account=%q result=%q error=%q", user.LoginName, "invalid_duration", err)
			return &Response{ErrorCode: matchmakingInvalidCriteria}, nil
		}
		criteria, err := matchmakingCriteria(request.Fields)
		if err != nil {
			logGameRequest(request,
				"matchmaking_start remote_ip=%q account=%q result=%q error=%q field_shape=%v",
				sessionRemoteIP(request.Session), user.LoginName, "invalid_criteria",
				err, traceFieldShapes(request.Fields),
			)
			return &Response{ErrorCode: matchmakingInvalidCriteria}, nil
		}
		if criteria.GameType == pvp.CampaignGameType {
			err = pruneCampaignMatchmakingParties(request, matchmaking, userDirectory, partyDirectory)
			if err != nil {
				return nil, fmt.Errorf("matchmakingPrune: %w", err)
			}
		}
		userIDs, partyID, err := matchmakingUsers(
			request, user, criteria, userDirectory, partyDirectory, matchmaking,
		)
		if err != nil {
			logGameRequest(request,
				"matchmaking_start remote_ip=%q account=%q result=%q game_type=%d expected_players=%d team_size=%d ranked=%t error=%q",
				sessionRemoteIP(request.Session), user.LoginName, "rejected",
				criteria.GameType, criteria.ExpectedPlayerCount, criteria.TeamSize,
				criteria.IsRanked, err,
			)
			return &Response{ErrorCode: matchmakingRejectionCode(err)}, nil
		}
		admission, err := matchmaking.Enter(pvp.MatchmakingRequest{
			UserID: user.Account.ID, UserIDs: userIDs, PartyID: partyID,
			Criteria: criteria, Timeout: &timeout,
			Presentation: pvp.MatchmakingPresentation{
				GameName: fieldString(request.Fields, "GNAM"),
				Settings: fieldInteger(request.Fields, "GSET"),
			},
		})
		if err != nil {
			logGameRequest(request,
				"matchmaking_start remote_ip=%q account=%q result=%q game_type=%d expected_players=%d team_size=%d ranked=%t error=%q field_shape=%v",
				sessionRemoteIP(request.Session), user.LoginName, "rejected",
				criteria.GameType, criteria.ExpectedPlayerCount, criteria.TeamSize,
				criteria.IsRanked, err, traceFieldShapes(request.Fields),
			)
			return &Response{ErrorCode: matchmakingRejectionCode(err)}, nil
		}
		logGameRequest(request,
			"matchmaking_start remote_ip=%q account=%q session_id=%d result=%q game_type=%d expected_players=%d team_size=%d ranked=%t field_shape=%v",
			sessionRemoteIP(request.Session), user.LoginName, admission.Session.ID, "queued",
			criteria.GameType, criteria.ExpectedPlayerCount, criteria.TeamSize,
			criteria.IsRanked, traceFieldShapes(request.Fields),
		)
		isBotFill := false
		if len(admission.Sessions) == 0 && admission.IsNewSession && request.Session != nil && request.Session.server != nil {
			if isBotFillCriteria(criteria) && authenticatedHumanCount(request.Session.server) == 1 {
				admission.Sessions = matchmaking.ClaimPartial(admission.Session.ID, 0)
				isBotFill = len(admission.Sessions) != 0
			}
			if len(admission.Sessions) == 0 {
				wait := matchmakingWait{
					matchmaking: matchmaking, gameManager: gameManager,
					userDirectory: userDirectory, partyDirectory: partyDirectory, server: request.Session.server,
					session: admission.Session,
				}
				// Network dispatch passes the server serve context through to
				// handlers; it remains live after this request returns.
				go wait.wait(ctx)
			}
		}
		if len(admission.Sessions) != 0 {
			err = queueMatchmakingFormation(request, gameManager, userDirectory,
				admission.Sessions, criteria, isBotFill)
			if err != nil {
				return nil, fmt.Errorf("matchFormation: %w", err)
			}
		}
		return &Response{Fields: []tdf.Field{
			tdf.FieldNamed("MSID", tdf.IntegerValue(admission.Session.ID)),
		}}, nil
	}
}

func matchmakingUsers(
	request *Request, user *sporenet.User, criteria pvp.MatchmakingCriteria,
	userDirectory activeUserDirectory, partyDirectory partyDirectory,
	matchmaking *pvp.Matchmaking,
) ([]int64, uint32, error) {
	if user == nil {
		return nil, 0, errors.New("matchmaking user unavailable")
	}
	userIDs := []int64{user.Account.ID}
	if criteria.GameType == pvp.ArenaGameType && !user.IsPVPUnlocked() {
		return nil, 0, matchmakingRejection{matchmakingEntryCriteriaFailed, errors.New("arena upgrade required")}
	}
	isCampaign := criteria.GameType == pvp.CampaignGameType
	requestedPartyID := uint64(0)
	if isCampaign {
		// The build-103 Campaign Map Room supplies the active playgroup in BTPL.
		// Resolve its members from server-owned membership after checking the ID.
		playgroup, isPresent := tdf.Find(request.Fields, "BTPL")
		if !isPresent || (playgroup.Type == tdf.ObjectID && playgroup.ObjectID[2] == 0) {
			return userIDs, 0, nil
		}
		if playgroup.Type != tdf.ObjectID {
			return nil, 0, matchmakingRejection{matchmakingInvalidGroup, errors.New("campaign playgroup invalid")}
		}
		if partyDirectory == nil {
			return nil, 0, errors.New("campaign playgroup unavailable")
		}
		requestedPartyID = playgroup.ObjectID[2]
	} else if criteria.GameType != pvp.ArenaGameType || partyDirectory == nil {
		return userIDs, 0, nil
	}
	partySnapshot, isFound := partyDirectory.PartyForMember(user.Account.ID)
	if isCampaign && (!isFound || requestedPartyID != uint64(partySnapshot.ID)) {
		return nil, 0, matchmakingRejection{
			code: matchmakingPlayerNotInGroup, err: errors.New("campaign playgroup does not match membership"),
		}
	}
	if !isFound || len(partySnapshot.Members) <= 1 {
		return userIDs, 0, nil
	}
	if partySnapshot.LeaderID != user.Account.ID {
		if matchmaking != nil && matchmaking.IsQueued(user.Account.ID) {
			return userIDs, partySnapshot.ID, nil
		}
		return nil, 0, matchmakingRejection{gameManagerErrorPermissionDenied, errors.New("matchmaking party leader required")}
	}
	if !isCampaign && !pvp.IsArenaPartySizeAllowed(criteria, partySnapshot.ID, len(partySnapshot.Members)) {
		return nil, 0, matchmakingRejection{matchmakingInvalidGroupAction, errors.New("arena party exceeds team size")}
	}
	selection := uint64(0)
	if isCampaign {
		if request.Session == nil || request.Session.server == nil {
			return nil, 0, errors.New("campaign party session unavailable")
		}
		difficulty, err := strconv.ParseUint(criteria.SelectedDifficulty, 10, 32)
		if err != nil {
			return nil, 0, matchmakingRejection{matchmakingInvalidCriteria, fmt.Errorf("campaignDifficulty: %w", err)}
		}
		if difficulty == 0 {
			return nil, 0, matchmakingRejection{matchmakingInvalidCriteria, errors.New("campaign difficulty invalid")}
		}
		selection = difficulty
	}
	userIDs = make([]int64, 0, len(partySnapshot.Members))
	for _, member := range partySnapshot.Members {
		memberUser := userDirectory.UserByID(member.ID)
		if memberUser == nil {
			return nil, 0, matchmakingRejection{
				code: matchmakingUserSessionMissing, err: fmt.Errorf("matchmaking party member %d unavailable", member.JoinOrdinal),
			}
		}
		if !isCampaign && !memberUser.IsPVPUnlocked() {
			return nil, 0, matchmakingRejection{matchmakingEntryCriteriaFailed, errors.New("party member requires arena upgrade")}
		}
		if memberUser.CurrentGameID() != 0 {
			return nil, 0, matchmakingRejection{
				code: matchmakingInvalidGroupAction, err: fmt.Errorf("matchmaking party member %d already playing", member.JoinOrdinal),
			}
		}
		if isCampaign && selection > uint64(memberUser.View().Account.ChainProgression)+1 {
			return nil, 0, matchmakingRejection{
				code: matchmakingEntryCriteriaFailed, err: fmt.Errorf("campaign party member %d cannot enter the selected level", member.JoinOrdinal),
			}
		}
		if isCampaign && len(request.Session.server.sessionsForUser(member.ID)) != 1 {
			return nil, 0, matchmakingRejection{
				code: matchmakingInvalidGroupAction, err: fmt.Errorf("campaign party member %d has no unique session", member.JoinOrdinal),
			}
		}
		userIDs = append(userIDs, member.ID)
	}
	return userIDs, partySnapshot.ID, nil
}

func formMatchmakingGame(
	gameManager *game.Manager, userDirectory activeUserDirectory,
	sessions []pvp.MatchmakingSession, criteria pvp.MatchmakingCriteria,
) (*game.Instance, error) {
	switch criteria.GameType {
	case pvp.CampaignGameType:
		instance, err := formCampaignGame(gameManager, userDirectory, sessions, criteria)
		if err != nil {
			return nil, fmt.Errorf("campaignForm: %w", err)
		}
		return instance, nil
	case pvp.ArenaGameType:
		instance, err := formArenaGame(gameManager, userDirectory, sessions, criteria)
		if err != nil {
			return nil, fmt.Errorf("arenaForm: %w", err)
		}
		return instance, nil
	default:
		return nil, errors.New("matchmaking game type unsupported")
	}
}

func formCampaignGame(
	gameManager *game.Manager, userDirectory activeUserDirectory,
	sessions []pvp.MatchmakingSession, criteria pvp.MatchmakingCriteria,
) (*game.Instance, error) {
	if gameManager == nil || userDirectory == nil ||
		len(sessions) != int(pvp.CampaignExpectedPlayerCount) {
		return nil, errors.New("campaign formation invalid")
	}
	selection, err := strconv.ParseUint(criteria.SelectedDifficulty, 10, 32)
	if err != nil || selection == 0 {
		return nil, errors.New("campaign selection invalid")
	}
	level, isFound := gameManager.ChainLevelForSelection(uint32(selection))
	if !isFound {
		return nil, errors.New("campaign level unavailable")
	}
	players := make([]*sporenet.User, 0, len(sessions))
	for sessionIndex, session := range sessions {
		user := userDirectory.UserByID(session.UserID)
		if user == nil || user.CurrentGameID() != 0 {
			return nil, fmt.Errorf("campaign member[%d] unavailable", sessionIndex)
		}
		if uint32(selection) > user.View().Account.ChainProgression+1 {
			return nil, fmt.Errorf("campaign member[%d] progression locked", sessionIndex)
		}
		players = append(players, user)
	}
	instance := gameManager.Create()
	instance.Info.Mode = game.ModeChain
	instance.Info.Level = level
	instance.Info.Name = "Darkspin Campaign"
	instance.Info.Attributes["GameType"] = strconv.FormatUint(uint64(criteria.GameType), 10)
	instance.Info.Attributes["Ranked"] = "0"
	instance.Info.Attributes["SelectedDifficulty"] = criteria.SelectedDifficulty
	instance.Info.Attributes["ExpectedPlayerCount"] = strconv.Itoa(len(players))
	instance.Info.Attributes["TeamSize"] = "0"
	instance.Info.MaxPlayers = pvp.CampaignExpectedPlayerCount
	instance.Info.ExpectedPlayerCount = pvp.CampaignExpectedPlayerCount
	applyMatchmakingSetup(&instance.Info, sessions[0], pvp.CampaignExpectedPlayerCount)
	warpLevel := ""
	for _, player := range players {
		queuedLevel, isWarpFound := gameManager.CampaignWarp(player.Account.ID)
		if !isWarpFound {
			continue
		}
		if warpLevel != "" && !strings.EqualFold(warpLevel, queuedLevel) {
			gameManager.Remove(instance.ID)
			return nil, errors.New("campaign warp destinations conflict")
		}
		warpLevel = queuedLevel
	}
	if warpLevel != "" {
		instance.Info.Level = warpLevel
		instance.Info.IsWarped = true
	}
	instance.ReserveAdmission()
	for playerIndex, player := range players {
		err = instance.AddPlayerAtSlot(player, uint16(playerIndex))
		if err != nil {
			gameManager.Remove(instance.ID)
			return nil, fmt.Errorf("campaignMember[%d]: %w", playerIndex, err)
		}
	}
	err = gameManager.SelectCampaignDestination(instance)
	if err != nil {
		gameManager.Remove(instance.ID)
		return nil, fmt.Errorf("campaignDestination: %w", err)
	}
	return instance, nil
}

func formArenaGame(
	gameManager *game.Manager, userDirectory activeUserDirectory,
	sessions []pvp.MatchmakingSession, criteria pvp.MatchmakingCriteria,
) (*game.Instance, error) {
	if gameManager == nil || userDirectory == nil ||
		!pvp.IsArenaCriteria(criteria) ||
		len(sessions) != int(criteria.ExpectedPlayerCount) {
		return nil, errors.New("arena formation invalid")
	}
	orderedSessions, err := pvp.OrderArenaSessions(sessions, criteria)
	if err != nil {
		return nil, fmt.Errorf("arenaRoster: %w", err)
	}
	sessions = orderedSessions
	players := make([]*sporenet.User, 0, len(sessions))
	partyID := uint32(0)
	for sessionIndex, session := range sessions {
		user := userDirectory.UserByID(session.UserID)
		if user == nil || user.CurrentGameID() != 0 {
			return nil, fmt.Errorf("arena member[%d] unavailable", sessionIndex)
		}
		players = append(players, user)
		if session.PartyID == 0 {
			continue
		}
		if partyID == 0 {
			partyID = session.PartyID
		}
	}
	instance := gameManager.Create()
	instance.Info.Mode = game.ModeArena
	instance.Info.Level = game.RandomArenaLevel()
	instance.Info.Name = "Darkspin Arena"
	instance.Info.Attributes["GameType"] = strconv.FormatUint(uint64(criteria.GameType), 10)
	instance.Info.Attributes["Ranked"] = strconv.FormatUint(boolInteger(criteria.IsRanked), 10)
	instance.Info.Attributes["SelectedDifficulty"] = criteria.SelectedDifficulty
	instance.Info.Attributes["ExpectedPlayerCount"] = strconv.Itoa(len(players))
	instance.Info.Attributes["TeamSize"] = strconv.FormatUint(uint64(criteria.TeamSize), 10)
	if partyID != 0 {
		instance.Info.PlaygroupID = strconv.FormatUint(uint64(partyID), 10)
		instance.Info.Attributes["PlaygroupKey"] = instance.Info.PlaygroupID
	}
	instance.Info.MaxPlayers = criteria.ExpectedPlayerCount
	instance.Info.ExpectedPlayerCount = criteria.ExpectedPlayerCount
	instance.Info.TeamCapacity = pvp.ArenaTeamCount
	applyMatchmakingSetup(&instance.Info, sessions[0], criteria.ExpectedPlayerCount)
	instance.ReserveAdmission()
	for playerIndex, player := range players {
		err := instance.AddPlayerAtSlot(player, uint16(playerIndex))
		if err != nil {
			gameManager.Remove(instance.ID)
			return nil, fmt.Errorf("arenaMember[%d]: %w", playerIndex, err)
		}
		team := uint16(playerIndex)/criteria.TeamSize + 1
		if !instance.AssignPlayerTeam(player.Account.ID, team) {
			gameManager.Remove(instance.ID)
			return nil, fmt.Errorf("arena team[%d] unavailable", playerIndex)
		}
	}
	return instance, nil
}

func queueMatchmakingFailures(request *Request, sessions []pvp.MatchmakingSession) error {
	for sessionIndex, session := range sessions {
		if session.OwnerID != 0 && session.OwnerID != session.UserID {
			continue
		}
		fields := []tdf.Field{
			tdf.FieldNamed("MAXF", tdf.IntegerValue(0)),
			tdf.FieldNamed("MSID", tdf.IntegerValue(session.ID)),
			tdf.FieldNamed("RSLT", tdf.IntegerValue(matchmakingResultTimedOut)),
			tdf.FieldNamed("USID", tdf.IntegerValue(uint64(session.UserID))),
		}
		err := request.QueueUserNotification(
			session.UserID, GameManagerComponentID, 0x0a, fields,
		)
		if err != nil {
			return fmt.Errorf("matchResult[%d]: %w", sessionIndex, err)
		}
	}
	return nil
}

func matchmakingTimeout(fields []tdf.Field) (time.Duration, error) {
	duration, isPresent := tdf.Find(fields, "DUR")
	if !isPresent {
		return defaultMatchmakingTimeout, nil
	}
	// Build 103 copies the unsigned, 32-bit millisecond duration into DUR.
	if duration.Type != tdf.Integer || duration.Integer > math.MaxUint32 {
		return 0, errors.New("matchmaking duration invalid")
	}
	return time.Duration(duration.Integer) * time.Millisecond, nil
}

func updateMeshHandler(gameManager *game.Manager) Handler {
	return func(_ context.Context, request *Request) (*Response, error) {
		user := requestUser(request)
		if user == nil {
			return &Response{}, nil
		}
		gameID := uint32(fieldInteger(request.Fields, "GID"))
		instance := gameManager.Game(gameID)
		if instance == nil || !instance.HasPlayer(user.Account.ID) {
			return &Response{ErrorCode: 0x0002}, nil
		}
		targets := fieldValue(request.Fields, "TARG")
		logGameRequest(request,
			"game_mesh remote_ip=%q account=%q game_id=%d targets=%s",
			sessionRemoteIP(request.Session), user.LoginName, gameID,
			gameMeshValueSummary(targets),
		)
		if !reportsConnectedMesh(targets) {
			return &Response{}, nil
		}
		_, isPublicationPending := instance.MarkPlayerReady(user.Account.ID)
		if !isPublicationPending {
			return &Response{}, nil
		}
		err := publishGameStart(request, instance)
		if err != nil {
			return nil, fmt.Errorf("meshStart: %w", err)
		}
		return &Response{}, nil
	}
}

func reportsConnectedMesh(targets tdf.Value) bool {
	if targets.Type != tdf.List {
		return false
	}
	const meshConnected = 2
	for _, target := range targets.Items {
		if target.Type == tdf.Struct && fieldInteger(target.Fields, "PID") != 0 &&
			fieldInteger(target.Fields, "STAT") == meshConnected {
			return true
		}
	}
	return false
}

func gameMeshValueSummary(meshValue tdf.Value) string {
	switch meshValue.Type {
	case tdf.Integer:
		return strconv.FormatUint(meshValue.Integer, 10)
	case tdf.String:
		return strconv.Quote(meshValue.String)
	case tdf.ObjectID:
		return fmt.Sprintf(
			"object(%d:%d:%d)", meshValue.ObjectID[0], meshValue.ObjectID[1], meshValue.ObjectID[2],
		)
	case tdf.Struct, tdf.Union:
		fields := make([]string, 0, len(meshValue.Fields))
		for _, field := range meshValue.Fields {
			fields = append(fields, field.Label+"="+gameMeshValueSummary(field.Value))
		}
		return "{" + strings.Join(fields, ",") + "}"
	case tdf.List:
		items := make([]string, 0, len(meshValue.Items))
		for _, item := range meshValue.Items {
			items = append(items, gameMeshValueSummary(item))
		}
		return "[" + strings.Join(items, ",") + "]"
	default:
		return traceTypeName(meshValue.Type)
	}
}

func applyGameRequest(instance *game.Instance, fields []tdf.Field) {
	instance.Info.Name = fieldString(fields, "GNAM")
	instance.Info.Type = fieldString(fields, "GTYP")
	instance.Info.Version = valueOrDefault(fieldString(fields, "VSTR"), instance.Info.Version)
	instance.Info.Settings = fieldInteger(fields, "GSET")
	instance.Info.NetworkTopology = uint32(fieldInteger(fields, "NTOP"))
	instance.Info.PresenceMode = uint32(fieldInteger(fields, "PRES"))
	instance.Info.VoIPTopology = uint32(fieldInteger(fields, "VOIP"))
	instance.SetMaxPlayers(uint16(fieldInteger(fields, "PMAX")))
	instance.Info.QueueCapacity = uint16(fieldInteger(fields, "QCAP"))
	instance.Info.TeamCapacity = uint16(fieldInteger(fields, "TCAP"))
	instance.Info.TeamIndex = uint16(fieldInteger(fields, "TIDX"))
	instance.Info.PlaygroupID = fieldString(fields, "PGID")
	instance.Info.IsResettable = fieldInteger(fields, "NRES") == 0
	instance.Info.IsIgnored = fieldInteger(fields, "IGNO") != 0
	attributes, isFound := tdf.Find(fields, "ATTR")
	if isFound && attributes.Type == tdf.Map {
		for _, entry := range attributes.Entries {
			instance.Info.Attributes[entry.Key.String] = entry.Value.String
		}
	}
	expectedPlayerCount, err := strconv.ParseUint(
		instance.Info.Attributes["ExpectedPlayerCount"], 10, 16,
	)
	if err == nil {
		instance.SetExpectedPlayerCount(uint16(expectedPlayerCount))
	}
	instance.Info.Capacity = integerList(fieldValue(fields, "PCAP"))
	instance.Info.HostNetwork = requestNetworkPair(fieldValue(fields, "HNET"))
}

func gameIDFields(gameID uint32) []tdf.Field {
	return []tdf.Field{tdf.FieldNamed("GID", tdf.IntegerValue(uint64(gameID)))}
}

func gamePlayerFields(instance *game.Instance, player *sporenet.User) []tdf.Field {
	slot, isSlotAssigned := instance.PlayerSlot(player.Account.ID)
	if !isSlotAssigned {
		slot = 0xffff
	}
	team, isTeamAssigned := instance.PlayerTeam(player.Account.ID)
	if !isTeamAssigned {
		team = 0xffff
	}
	return gameRosterPlayerFields(instance, uint64(player.Account.ID), player.DisplayName,
		slot, team, gamePlayerStateConnecting, uint64(player.Account.ID))
}

func gameRosterPlayerFields(
	instance *game.Instance, userID uint64, displayName string,
	slot uint16, team uint16, state uint64, sessionID uint64,
) []tdf.Field {
	if instance.Info.Mode == game.ModeArena && team != 0xffff {
		team--
	}
	playerNetwork := game.NetworkPair{
		Internal: game.NetworkEndpoint{Port: gameplayPort(instance.Info.HostNetwork)},
	}
	attributes := tdf.MapValue(tdf.String, tdf.String)
	if key, isFound := instance.PlayerPlaygroupKey(int64(userID)); isFound {
		attributes = stringMapValue(map[string]string{"PlaygroupKey": key})
	}
	return []tdf.Field{
		tdf.FieldNamed("BLOB", tdf.BinaryValue(nil)),
		tdf.FieldNamed("EXID", tdf.IntegerValue(0)),
		tdf.FieldNamed("GID", tdf.IntegerValue(uint64(instance.ID))),
		tdf.FieldNamed("LOC", tdf.IntegerValue(0x656e5553)),
		tdf.FieldNamed("NAME", tdf.StringValue(displayName)),
		tdf.FieldNamed("PATT", attributes),
		tdf.FieldNamed("PID", tdf.IntegerValue(userID)),
		tdf.FieldNamed("PNET", tdf.UnionValue(2,
			tdf.FieldNamed("VALU", tdf.StructValue(networkPairFields(playerNetwork)...)),
		)),
		tdf.FieldNamed("SID", tdf.IntegerValue(uint64(slot))),
		tdf.FieldNamed("SLOT", tdf.IntegerValue(gameSlotTypePublicParticipant)),
		tdf.FieldNamed("STAT", tdf.IntegerValue(state)),
		tdf.FieldNamed("TIDX", tdf.IntegerValue(uint64(team))),
		tdf.FieldNamed("TIME", tdf.IntegerValue(uint64(time.Now().Unix()))),
		tdf.FieldNamed("UGID", tdf.Value{Type: tdf.ObjectID}),
		tdf.FieldNamed("UID", tdf.IntegerValue(sessionID)),
	}
}

func gameSetupFields(
	instance *game.Instance, user *sporenet.User, setupContext uint64,
	matchmakingSessionID uint64, setupPlaygroupID uint32,
	hostNetworkPair game.NetworkPair,
	playerSessionIDsByUser map[int64]uint32,
) ([]tdf.Field, error) {
	userSessionID := uint32(user.Account.ID)
	if playerSessionID, isFound := playerSessionIDsByUser[user.Account.ID]; isFound {
		userSessionID = playerSessionID
	}
	setupReason, err := gameSetupReason(
		instance, user, setupContext, matchmakingSessionID, userSessionID,
		setupPlaygroupID,
	)
	if err != nil {
		return nil, fmt.Errorf("setupReason: %w", err)
	}
	capacity := make([]tdf.Value, 0, len(instance.Info.Capacity))
	for _, value := range instance.Info.Capacity {
		capacity = append(capacity, tdf.IntegerValue(uint64(value)))
	}
	hostNetwork := tdf.Value{
		Type: tdf.List, ListType: tdf.Struct, IsStub: true,
		Items: []tdf.Value{tdf.StructValue(networkPairFields(hostNetworkPair)...)},
	}
	hostUserID := instance.HostUserID()
	if hostUserID == 0 {
		hostUserID = user.Account.ID
	}
	hostSlot, isHostSlotFound := instance.PlayerSlot(hostUserID)
	if !isHostSlotFound {
		hostSlot = 0
	}
	playerItems := make([]tdf.Value, 0)
	for _, player := range instance.Players() {
		playerSessionID := uint32(player.Account.ID)
		if matchedSessionID, isFound := playerSessionIDsByUser[player.Account.ID]; isFound {
			playerSessionID = matchedSessionID
		}
		playerFields := gamePlayerFields(instance, player)
		replaceField(
			playerFields, "UID", tdf.IntegerValue(uint64(playerSessionID)),
		)
		playerItems = append(playerItems, tdf.StructValue(playerFields...))
	}
	for _, bot := range instance.PlayerBots() {
		playerFields := gameRosterPlayerFields(instance, bot.UserID, bot.DisplayName,
			bot.Slot, bot.Team, gamePlayerStateConnected, uint64(bot.SessionID))
		playerItems = append(playerItems, tdf.StructValue(playerFields...))
	}
	hostSessionID := uint32(hostUserID)
	if matchedSessionID, isFound := playerSessionIDsByUser[hostUserID]; isFound {
		hostSessionID = matchedSessionID
	}
	gameData := []tdf.Field{
		tdf.FieldNamed("ADMN", tdf.ListValue(tdf.Integer, tdf.IntegerValue(uint64(hostUserID)))),
		tdf.FieldNamed("ATTR", stringMapValue(instance.Info.Attributes)),
		tdf.FieldNamed("CAP", tdf.ListValue(tdf.Integer, capacity...)),
		tdf.FieldNamed("CRIT", tdf.MapValue(tdf.String, tdf.String)),
		tdf.FieldNamed("GID", tdf.IntegerValue(uint64(instance.ID))),
		tdf.FieldNamed("GNAM", tdf.StringValue(instance.Info.Name)),
		tdf.FieldNamed("GPVH", tdf.IntegerValue(1)),
		tdf.FieldNamed("GSET", tdf.IntegerValue(instance.Info.Settings)),
		tdf.FieldNamed("GSID", tdf.IntegerValue(1)),
		tdf.FieldNamed("GSTA", tdf.IntegerValue(uint64(instance.Info.State))),
		tdf.FieldNamed("GTYP", tdf.StringValue(instance.Info.Type)),
		tdf.FieldNamed("HNET", hostNetwork),
		tdf.FieldNamed("HSES", tdf.IntegerValue(uint64(hostSessionID))),
		tdf.FieldNamed("IGNO", tdf.IntegerValue(boolInteger(instance.Info.IsIgnored))),
		tdf.FieldNamed("MCAP", tdf.IntegerValue(uint64(instance.Info.MaxPlayers))),
		tdf.FieldNamed("NQOS", tdf.StructValue(
			tdf.FieldNamed("DBPS", tdf.IntegerValue(100)),
			tdf.FieldNamed("NATT", tdf.IntegerValue(0)),
			tdf.FieldNamed("UBPS", tdf.IntegerValue(100)),
		)),
		tdf.FieldNamed("NRES", tdf.IntegerValue(boolInteger(!instance.Info.IsResettable))),
		tdf.FieldNamed("NTOP", tdf.IntegerValue(uint64(instance.Info.NetworkTopology))),
		tdf.FieldNamed("PGID", tdf.StringValue(instance.Info.PlaygroupID)),
		tdf.FieldNamed("PGSR", tdf.BinaryValue(nil)),
		tdf.FieldNamed("PHST", tdf.StructValue(
			tdf.FieldNamed("HPID", tdf.IntegerValue(uint64(hostUserID))),
			tdf.FieldNamed("HSLT", tdf.IntegerValue(uint64(hostSlot))),
		)),
		tdf.FieldNamed("PRES", tdf.IntegerValue(uint64(instance.Info.PresenceMode))),
		tdf.FieldNamed("PSAS", tdf.StringValue(defaultPingSite)),
		tdf.FieldNamed("QCAP", tdf.IntegerValue(uint64(instance.Info.QueueCapacity))),
		tdf.FieldNamed("SEED", tdf.IntegerValue(0)),
		tdf.FieldNamed("TCAP", tdf.IntegerValue(uint64(instance.Info.TeamCapacity))),
		tdf.FieldNamed("THST", tdf.StructValue(
			tdf.FieldNamed("HPID", tdf.IntegerValue(uint64(hostUserID))),
			tdf.FieldNamed("HSLT", tdf.IntegerValue(uint64(hostSlot))),
		)),
		tdf.FieldNamed("TIDS", gameTeamIDs(instance)),
		tdf.FieldNamed("UUID", tdf.StringValue(instance.Info.UUID)),
		tdf.FieldNamed("VOIP", tdf.IntegerValue(uint64(instance.Info.VoIPTopology))),
		tdf.FieldNamed("VSTR", tdf.StringValue(instance.Info.Version)),
		tdf.FieldNamed("XNNC", tdf.BinaryValue(nil)),
		tdf.FieldNamed("XSES", tdf.BinaryValue(nil)),
	}
	return []tdf.Field{
		tdf.FieldNamed("GAME", tdf.StructValue(gameData...)),
		tdf.FieldNamed("PROS", tdf.ListValue(tdf.Struct, playerItems...)),
		tdf.FieldNamed("REAS", setupReason),
	}, nil
}

func gameSetupReason(
	instance *game.Instance, user *sporenet.User, setupContext uint64,
	matchmakingSessionID uint64, userSessionID uint32, setupPlaygroupID uint32,
) (tdf.Value, error) {
	if setupContext == gameSetupContextMatchmaking {
		if instance == nil || user == nil || matchmakingSessionID == 0 ||
			userSessionID == 0 {
			return tdf.Value{}, errors.New("matchmaking setup unavailable")
		}
		matchmakingResult := matchmakingResultJoinedNewGame
		if user.Account.ID == instance.HostUserID() {
			matchmakingResult = matchmakingResultCreatedGame
		}
		return tdf.UnionValue(gameSetupReasonMatchmaking,
			tdf.FieldNamed("VALU", tdf.StructValue(
				tdf.FieldNamed("FIT", tdf.IntegerValue(0)),
				tdf.FieldNamed("MAXF", tdf.IntegerValue(0)),
				tdf.FieldNamed("MSID", tdf.IntegerValue(matchmakingSessionID)),
				tdf.FieldNamed("RSLT", tdf.IntegerValue(matchmakingResult)),
				tdf.FieldNamed("USID", tdf.IntegerValue(uint64(userSessionID))),
			)),
		), nil
	}
	if setupContext != gameSetupContextIndirectJoin {
		return tdf.UnionValue(gameSetupReasonDataless,
			tdf.FieldNamed("VALU", tdf.StructValue(
				tdf.FieldNamed("DCTX", tdf.IntegerValue(setupContext)),
			)),
		), nil
	}
	if instance == nil {
		return tdf.Value{}, errors.New("indirect playgroup unavailable")
	}
	playgroupID := uint64(setupPlaygroupID)
	if playgroupID == 0 && instance.Info.PlaygroupID == "" {
		return tdf.Value{}, errors.New("indirect playgroup unavailable")
	}
	if playgroupID == 0 {
		var err error
		playgroupID, err = strconv.ParseUint(instance.Info.PlaygroupID, 10, 64)
		if err != nil {
			return tdf.Value{}, fmt.Errorf("indirectPlaygroupID: %w", err)
		}
	}
	if playgroupID == 0 {
		return tdf.Value{}, errors.New("indirect playgroup invalid")
	}
	return tdf.UnionValue(gameSetupReasonIndirectJoin,
		tdf.FieldNamed("VALU", tdf.StructValue(
			tdf.FieldNamed("GRID", tdf.Value{
				Type: tdf.ObjectID,
				ObjectID: [3]uint64{
					uint64(PlaygroupsComponentID), playgroupObjectType, playgroupID,
				},
			}),
			tdf.FieldNamed("RPVC", tdf.IntegerValue(0)),
		)),
	), nil
}

func gameTeamIDs(instance *game.Instance) tdf.Value {
	if instance == nil || instance.Info.TeamCapacity == 0 {
		return tdf.ListValue(tdf.Integer, tdf.IntegerValue(0))
	}
	teams := make([]tdf.Value, 0, instance.Info.TeamCapacity)
	for team := uint16(0); team < instance.Info.TeamCapacity; team++ {
		teams = append(teams, tdf.IntegerValue(uint64(team)))
	}
	return tdf.ListValue(tdf.Integer, teams...)
}

func networkPairFields(pair game.NetworkPair) []tdf.Field {
	return []tdf.Field{
		tdf.FieldNamed("EXIP", tdf.StructValue(
			tdf.FieldNamed("IP", tdf.IntegerValue(uint64(pair.External.IP))),
			tdf.FieldNamed("PORT", tdf.IntegerValue(uint64(pair.External.Port))),
		)),
		tdf.FieldNamed("INIP", tdf.StructValue(
			tdf.FieldNamed("IP", tdf.IntegerValue(uint64(pair.Internal.IP))),
			tdf.FieldNamed("PORT", tdf.IntegerValue(uint64(pair.Internal.Port))),
		)),
	}
}

func gameplayPort(pair game.NetworkPair) uint16 {
	if pair.Internal.Port != 0 {
		return pair.Internal.Port
	}
	return pair.External.Port
}

func fieldValue(fields []tdf.Field, label string) tdf.Value {
	value, isFound := tdf.Find(fields, label)
	if !isFound {
		return tdf.Value{}
	}
	return value
}

func integerList(value tdf.Value) []uint32 {
	if value.Type != tdf.List {
		return nil
	}
	values := make([]uint32, 0, len(value.Items))
	for _, item := range value.Items {
		if item.Type == tdf.Integer {
			values = append(values, uint32(item.Integer))
		}
	}
	return values
}

func requestNetworkPair(value tdf.Value) game.NetworkPair {
	if value.Type != tdf.List || len(value.Items) == 0 {
		return game.NetworkPair{}
	}
	fields := value.Items[0].Fields
	pair := game.NetworkPair{
		External: endpointFromStruct(fieldValue(fields, "EXIP")),
		Internal: endpointFromStruct(fieldValue(fields, "INIP")),
	}
	if pair.External != (game.NetworkEndpoint{}) || pair.Internal != (game.NetworkEndpoint{}) {
		return pair
	}
	pair.Internal = endpointFromFields(value.Items[0].Fields)
	if len(value.Items) > 1 {
		pair.External = endpointFromFields(value.Items[1].Fields)
	}
	return pair
}

func endpointFromStruct(value tdf.Value) game.NetworkEndpoint {
	if value.Type != tdf.Struct {
		return game.NetworkEndpoint{}
	}
	return endpointFromFields(value.Fields)
}

func endpointFromFields(fields []tdf.Field) game.NetworkEndpoint {
	return game.NetworkEndpoint{
		IP: uint32(fieldInteger(fields, "IP")), Port: uint16(fieldInteger(fields, "PORT")),
	}
}

func stringMapValue(values map[string]string) tdf.Value {
	entries := make([]tdf.MapEntry, 0, len(values))
	// Build 103 retains this order in a sorted-vector map and uses binary
	// search for GameType and the other game attributes.
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(left, right string) int {
		return strings.Compare(strings.ToLower(left), strings.ToLower(right))
	})
	for _, key := range keys {
		entries = append(entries, tdf.MapEntry{Key: tdf.StringValue(key), Value: tdf.StringValue(values[key])})
	}
	return tdf.MapValue(tdf.String, tdf.String, entries...)
}

func valueOrDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
