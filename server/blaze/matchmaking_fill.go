package blaze

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/matchmaking"
	"github.com/darkspinnet/darkspin/server/pvp"
)

const matchmakingBotFillDelay = 30 * time.Second
const defaultMatchmakingTimeout = 30 * time.Second

// SetMatchmakingConfiguration supplies durable server-owned bot preferences.
func (e *Registry) SetMatchmakingConfiguration(configuration *matchmaking.Service) {
	e.mu.Lock()
	e.matchmakingConfiguration = configuration
	e.mu.Unlock()
}

func (e *Registry) campaignMatchmakingSettings() matchmaking.Settings {
	e.mu.RLock()
	configuration := e.matchmakingConfiguration
	e.mu.RUnlock()
	if configuration == nil {
		return matchmaking.Default()
	}
	return configuration.Current()
}

func isBotFillCriteria(criteria pvp.MatchmakingCriteria) bool {
	if criteria.IsRanked {
		return false
	}
	return criteria.GameType == pvp.CampaignGameType || pvp.IsArenaCriteria(criteria)
}

func authenticatedHumanCount(server *Server) int {
	server.mu.Lock()
	defer server.mu.Unlock()
	count := 0
	for userID, sessions := range server.sessionsByUser {
		if userID > 0 && len(sessions) != 0 {
			count++
		}
	}
	return count
}

type matchmakingWait struct {
	matchmaking    *pvp.Matchmaking
	gameManager    *game.Manager
	userDirectory  activeUserDirectory
	partyDirectory partyDirectory
	server         *Server
	session        pvp.MatchmakingSession
}

type matchmakingWake uint8

const (
	matchmakingExpand matchmakingWake = iota
	matchmakingFill
	matchmakingExpire
)

func (e *matchmakingWait) wait(ctx context.Context) {
	for _, at := range e.session.ExpansionTimes() {
		if !e.waitUntil(ctx, at) {
			return
		}
		err := e.complete(ctx, matchmakingExpand)
		if err != nil {
			e.server.logger.Printf("matchmaking expansion session_id=%d failed: %v", e.session.ID, err)
		}
	}
	fillAt := e.session.CreatedAt.Add(matchmakingBotFillDelay)
	if isBotFillCriteria(e.session.Criteria) && !fillAt.After(e.session.Deadline) {
		if !e.waitUntil(ctx, fillAt) {
			return
		}
		err := e.complete(ctx, matchmakingFill)
		if err != nil {
			e.server.logger.Printf("matchmaking bot fill session_id=%d failed: %v", e.session.ID, err)
		}
	}
	if !e.waitUntil(ctx, e.session.Deadline) {
		return
	}
	err := e.complete(ctx, matchmakingExpire)
	if err != nil {
		e.server.logger.Printf("matchmaking timeout session_id=%d failed: %v", e.session.ID, err)
	}
}

func (e *matchmakingWait) waitUntil(ctx context.Context, deadline time.Time) bool {
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		e.matchmaking.Cancel(e.session.OwnerID, e.session.ID)
		return false
	case <-e.session.Done:
		return false
	case <-timer.C:
	}
	select {
	case <-e.session.Done:
		return false
	default:
		return true
	}
}

func (e *matchmakingWait) complete(ctx context.Context, wake matchmakingWake) error {
	registry := e.server.registry
	err := registry.lockPartyLifecycle(ctx)
	if err != nil {
		e.matchmaking.Cancel(e.session.OwnerID, e.session.ID)
		return fmt.Errorf("matchmakingWaitLock: %w", err)
	}
	if wake == matchmakingExpire {
		session, isExpired := e.matchmaking.Expire(e.session.ID)
		if !isExpired {
			registry.partyLifecycle.Unlock()
			return nil
		}
		request := &Request{Session: &Session{server: e.server}}
		err = queueMatchmakingFailures(request, []pvp.MatchmakingSession{session})
		registry.partyLifecycle.Unlock()
		if err != nil {
			return fmt.Errorf("timeoutQueue: %w", err)
		}
		e.server.logger.Printf("matchmaking session_id=%d result=timed_out", session.ID)
		return e.sendNotifications(ctx, request)
	}
	lease, err := registry.enterGameplayAdmission(ctx)
	if err != nil {
		cancelErr := e.cancelClosedAdmission(ctx, registry)
		return fmt.Errorf("fillAdmission: %w", errors.Join(err, cancelErr))
	}
	request, err := e.prepare(wake == matchmakingFill)
	closeBlazeAdmission(lease, nil)
	registry.partyLifecycle.Unlock()
	if err != nil {
		return fmt.Errorf("fillPrepare: %w", err)
	}
	if request == nil {
		return nil
	}
	return e.sendNotifications(ctx, request)
}

// Caller owns partyLifecycle. Cancel the captured reservation, never a newer
// reservation for the same account. Release the gate before socket writes.
func (e *matchmakingWait) cancelClosedAdmission(ctx context.Context, registry *Registry) error {
	sessions := e.matchmaking.CancelReservation(e.session.OwnerID, e.session.ID)
	request := &Request{Session: &Session{server: e.server}}
	queueErr := queueAccountMatchCancellation(request, sessions)
	registry.partyLifecycle.Unlock()
	notifyErr := e.sendNotifications(ctx, request)
	if queueErr != nil || notifyErr != nil {
		return fmt.Errorf("fillCancel: %w", errors.Join(queueErr, notifyErr))
	}
	return nil
}

func (e *matchmakingWait) sendNotifications(ctx context.Context, request *Request) error {
	var failures []error
	for _, notification := range request.targetedNotifications {
		target := notification.session
		// Asynchronous completion cannot overtake the initiating socket's MSID
		// reply. The party lock is already released before acquiring this lock.
		err := target.lockOperation(ctx)
		if err != nil {
			failures = append(failures, fmt.Errorf("matchmakingNotifyLock[%d]: %w", target.ID, err))
			continue
		}
		target.traceFrame("out", notification.frame)
		err = target.send(notification.frame)
		target.operationMutex.Unlock()
		if err != nil {
			failures = append(failures, fmt.Errorf("matchmakingNotify[%d]: %w", target.ID, err))
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("sendMatchmakingResult: %w", errors.Join(failures...))
	}
	return nil
}

// prepare runs under the same lifecycle gate as cancellation, disconnect and
// ordinary matchmaking. It builds a fresh notification request from live sessions.
func (e *matchmakingWait) prepare(isBotFill bool) (*Request, error) {
	request := &Request{Session: &Session{server: e.server}, Component: GameManagerComponentID, Command: 0x0d}
	if e.session.Criteria.GameType == pvp.CampaignGameType {
		err := pruneCampaignMatchmakingParties(request, e.matchmaking, e.userDirectory, e.partyDirectory)
		if err != nil {
			return nil, fmt.Errorf("fillPrune: %w", err)
		}
	}
	for _, session := range e.matchmaking.PartialSessions(e.session.ID) {
		user := e.userDirectory.UserByID(session.UserID)
		if user == nil || user.CurrentGameID() != 0 || len(e.server.sessionsForUser(session.UserID)) != 1 {
			e.matchmaking.Cancel(session.OwnerID, session.ID)
		}
	}
	var sessions []pvp.MatchmakingSession
	if isBotFill {
		sessions = e.matchmaking.ClaimPartial(e.session.ID, matchmakingBotFillDelay)
	} else {
		sessions = e.matchmaking.ClaimFull(e.session.ID)
	}
	if len(sessions) == 0 {
		if len(request.targetedNotifications) == 0 {
			return nil, nil
		}
		return request, nil
	}
	playerSessions := e.server.sessionsForUser(sessions[0].UserID)
	if len(playerSessions) != 1 {
		return nil, ErrSessionUnavailable
	}
	request.Session = playerSessions[0]
	err := queueMatchmakingFormation(request, e.gameManager, e.userDirectory,
		sessions, e.session.Criteria, isBotFill)
	if err != nil {
		return nil, fmt.Errorf("fillFormation: %w", err)
	}
	return request, nil
}

// The party lifecycle gate covers these availability checks and the caller's
// roster claim. Remove stale parties as a unit before mixing their members with
// another reservation. Only the original search owner has a native request.
func pruneCampaignMatchmakingParties(
	request *Request, matchmaking *pvp.Matchmaking,
	userDirectory activeUserDirectory, partyDirectory partyDirectory,
) error {
	if request.Session == nil || request.Session.server == nil || partyDirectory == nil {
		return nil
	}
	server := request.Session.server
	for _, session := range matchmaking.PendingCampaignPartyMembers() {
		partySnapshot, isFound := partyDirectory.PartyForMember(session.UserID)
		user := userDirectory.UserByID(session.UserID)
		if isFound && partySnapshot.ID == session.PartyID && partySnapshot.LeaderID == session.OwnerID && user != nil &&
			user.CurrentGameID() == 0 && len(server.sessionsForUser(session.UserID)) == 1 {
			continue
		}
		if !matchmaking.Cancel(session.OwnerID, session.ID) {
			continue
		}
		owner := session
		owner.UserID = session.OwnerID
		err := queueMatchmakingFailures(request, []pvp.MatchmakingSession{owner})
		if err != nil {
			return fmt.Errorf("partySearchFailure: %w", err)
		}
	}
	return nil
}

func queueMatchmakingFormation(
	request *Request, gameManager *game.Manager, userDirectory activeUserDirectory,
	sessions []pvp.MatchmakingSession, criteria pvp.MatchmakingCriteria, isBotFill bool,
) error {
	if criteria.GameType == pvp.CampaignGameType && len(sessions) != 0 {
		criteria.SelectedDifficulty = sessions[0].Criteria.SelectedDifficulty
	}
	var instance *game.Instance
	var formErr error
	if isBotFill {
		botSize := uint32(1)
		isSquadMirroringEnabled := true
		if criteria.GameType == pvp.CampaignGameType {
			settings := request.Session.server.registry.campaignMatchmakingSettings()
			botSize = settings.CampaignMatchmakingBotSize
			isSquadMirroringEnabled = settings.IsCampaignBotSquadMirroringEnabled
		}
		instance, formErr = formBotFilledGame(gameManager, userDirectory, sessions, criteria, botSize, isSquadMirroringEnabled)
	} else {
		instance, formErr = formMatchmakingGame(gameManager, userDirectory, sessions, criteria)
	}
	if formErr != nil {
		err := queueMatchmakingFailures(request, sessions)
		if err != nil {
			return fmt.Errorf("matchFailureNotify: %w", err)
		}
		logGameRequest(request, "matchmaking_form session_id=%d result=%q error=%q",
			sessions[0].ID, "rejected", formErr)
		return nil
	}
	notificationCount := len(request.targetedNotifications)
	err := queueGameSetupRoster(request, instance, gameSetupContextMatchmaking, sessions)
	if err != nil {
		gameManager.Remove(instance.ID)
		if criteria.GameType != pvp.CampaignGameType {
			return fmt.Errorf("matchRoster: %w", err)
		}
		// A disconnect can race socket indexing even under the party lifecycle
		// gate. Discard incomplete setups and finish the affected searches.
		request.targetedNotifications = request.targetedNotifications[:notificationCount]
		notifyErr := queueMatchmakingFailures(request, sessions)
		if notifyErr != nil {
			return fmt.Errorf("matchRosterNotify: %w", errors.Join(err, notifyErr))
		}
		logGameRequest(request, "matchmaking_setup session_id=%d result=%q error=%q",
			sessions[0].ID, "rejected", err)
		return nil
	}
	if instance.Info.IsWarped {
		for _, session := range sessions {
			gameManager.ConsumeCampaignWarp(session.UserID, instance.Info.Level)
		}
	}
	logGameRequest(request,
		"matchmaking_form session_id=%d game_id=%d level=%q result=%q players=%d bot_fill=%t",
		sessions[0].ID, instance.ID, instance.Info.Level, "matched", len(sessions), isBotFill)
	return nil
}
