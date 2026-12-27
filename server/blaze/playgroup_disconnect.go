package blaze

import (
	"context"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/blaze/tdf"
	"github.com/darkspinnet/darkspin/server/party"
)

// A leave RPC has no reason field. Preserve actual new game/party handoffs,
// but honor a leave followed by shutdown even when cleanup RPCs trail it.
type playgroupDisconnectLeave struct {
	partyService    *party.Service
	networkRegistry *playgroupNetworkRegistry
	partyID         uint32
	userID          int64
}

type playgroupShipDisconnect struct {
	partyService    *party.Service
	networkRegistry *playgroupNetworkRegistry
	userManager     socialUserManager
	matchmaking     matchmakingDirectory
}

// A ship return can send Leave before RemovePlayer on the same Blaze session.
// Once removal releases its game, finish that deferred leave without waiting
// for a TCP disconnect. The registry's game/party lifecycle gate is held here.
func completePendingPlaygroupLeave(ctx context.Context, req *Request, personaID int64) error {
	if req == nil || req.Session == nil {
		return nil
	}
	session := req.Session
	pending := session.pendingPlaygroupLeave
	user := requestUser(req)
	if pending == nil || user == nil || user.Account.ID != personaID ||
		pending.userID != personaID || user.CurrentGameID() != 0 {
		return nil
	}
	before, isFound := pending.partyService.Lookup(pending.partyID)
	if !isFound {
		session.pendingPlaygroupLeave = nil
		return nil
	}
	response, err := completePlaygroupLeave(ctx, req, pending.partyService, pending.networkRegistry, before, personaID, playgroupLeft)
	if err != nil {
		return fmt.Errorf("pendingLeave: %w", err)
	}
	if response.ErrorCode != 0 && response.ErrorCode != 0x0006 {
		return fmt.Errorf("pendingReply: playgroup leave rejected with code %d", response.ErrorCode)
	}
	session.pendingPlaygroupLeave = nil
	return nil
}

func finishGameMemberPartyLeave(ctx context.Context, req *Request, userID int64, isLeavingCampaign bool) error {
	if isLeavingCampaign {
		err := finishCampaignCashOutParty(ctx, req, userID)
		if err != nil {
			return fmt.Errorf("campaignParty: %w", err)
		}
		return nil
	}
	err := completePendingPlaygroupLeave(ctx, req, userID)
	if err != nil {
		return fmt.Errorf("pendingParty: %w", err)
	}
	return nil
}

// A Cash Out return releases this player from the playgroup even when the
// client still has a StayInParty attribute or has not sent its Leave yet.
// GameManager invokes this under the shared party lifecycle gate.
func finishCampaignCashOutParty(ctx context.Context, req *Request, userID int64) error {
	if req.Session == nil || req.Session.server == nil {
		return nil
	}
	registry := req.Session.server.registry
	registry.mu.RLock()
	owner := registry.playgroupDisconnect
	registry.mu.RUnlock()
	if owner == nil {
		return nil
	}
	before, isFound := owner.partyService.PartyForMember(userID)
	if isFound {
		_, err := completePlaygroupLeave(ctx, req, owner.partyService, owner.networkRegistry, before, userID, playgroupLeft)
		if err != nil {
			return fmt.Errorf("cashOutLeave: %w", err)
		}
	}
	req.Session.pendingPlaygroupLeave = nil
	return nil
}

func (e *Registry) lockPartyLifecycle(ctx context.Context) error {
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		err := ctx.Err()
		if err != nil {
			return fmt.Errorf("partyLifecycleContext: %w", err)
		}
		if e.partyLifecycle.TryLock() {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("partyLifecycleWait: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}

func isPlaygroupHandoffFrame(frame Frame) bool {
	if frame.Component == PlaygroupsComponentID {
		return frame.Command == 0x01 || frame.Command == 0x03
	}
	if frame.Component != GameManagerComponentID {
		return false
	}
	switch frame.Command {
	case 0x01, 0x03, 0x09, 0x0d, 0x0f, 0x19:
		return true
	default:
		return false
	}
}

func (e *Session) completeDisconnectedPlaygroupLeave(ctx context.Context) {
	pending := e.pendingPlaygroupLeave
	e.pendingPlaygroupLeave = nil
	if e.server == nil {
		return
	}
	cleanupContext, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err := e.server.registry.lockPartyLifecycle(cleanupContext)
	if err != nil {
		e.server.logger.Printf("Disconnected playgroup stage failed session=%d: %v", e.ID, err)
		return
	}
	roomOwner, roomDepartures := e.server.registry.prepareDisconnectedRoomLeaves(e)
	req, response, err := e.prepareDisconnectedPlaygroupLeave(cleanupContext, pending)
	e.server.registry.partyLifecycle.Unlock()
	if roomOwner != nil {
		roomOwner.publish(roomDepartures)
	}
	if req == nil {
		if err != nil {
			e.server.logger.Printf("Disconnected playgroup preparation failed session=%d: %v", e.ID, err)
		}
		return
	}
	if err != nil {
		e.server.logger.Printf("Disconnected playgroup leave failed session=%d: %v", e.ID, err)
	}
	// Deliver already-encoded notifications even if a later encoding failed.
	for _, notification := range req.targetedNotifications {
		target := notification.session
		target.traceFrame("out", notification.frame)
		sendErr := target.send(notification.frame)
		if sendErr != nil {
			e.server.logger.Printf("Disconnected playgroup notification failed session=%d recipient=%d: %v",
				e.ID, target.ID, sendErr)
		}
	}
	if err == nil && response != nil && response.ErrorCode != 0 {
		e.server.logger.Printf("Disconnected playgroup leave rejected session=%d code=%d",
			e.ID, response.ErrorCode)
	}
}

// Build 103 51CC17 keeps the disconnected portrait only in game.
// Preserve membership and track which connections need a matching join.
func (e *playgroupShipDisconnect) queueMissionDisconnect(req *Request, userID int64, gameID uint32) error {
	group, isFound := e.partyService.PartyForMember(userID)
	if !isFound {
		return nil
	}
	fields := []tdf.Field{
		tdf.FieldNamed("MLST", tdf.IntegerValue(uint64(userID))),
		tdf.FieldNamed("PGID", tdf.IntegerValue(uint64(group.ID))),
		tdf.FieldNamed("REAS", tdf.IntegerValue(playgroupDisconnected)),
	}
	for _, member := range group.Members {
		peer := e.userManager.UserByID(member.ID)
		if member.ID == userID || peer == nil || peer.CurrentGameID() != gameID {
			continue
		}
		for _, target := range req.Session.server.sessionsForUser(member.ID) {
			if target.disconnectedPartyIDsByMember[userID] == group.ID {
				continue
			}
			err := req.QueueSessionNotification(target, PlaygroupsComponentID, 0x35, fields)
			if err != nil {
				return fmt.Errorf("disconnectPeer: %w", err)
			}
			if target.disconnectedPartyIDsByMember == nil {
				target.disconnectedPartyIDsByMember = make(map[int64]uint32)
			}
			target.disconnectedPartyIDsByMember[userID] = group.ID
		}
	}
	return nil
}

// Called under the disconnected session's request stage and the shared
// lifecycle gate. Auth replacement and ordinary game admission cannot pass
// the final-session/idle checks before the feature-owned leave commits.
func (e *Session) prepareDisconnectedPlaygroupLeave(
	ctx context.Context, pending *playgroupDisconnectLeave,
) (*Request, *Response, error) {
	user := requestUser(&Request{Session: e})
	if user == nil || len(e.server.sessionsForUser(user.Account.ID)) != 0 {
		return nil, nil, nil
	}
	e.server.registry.mu.RLock()
	owner := e.server.registry.playgroupDisconnect
	gameManager := e.server.registry.gameManager
	e.server.registry.mu.RUnlock()
	if gameID := user.CurrentGameID(); gameID != 0 {
		instance := gameManager.RemoveWaitingCampaignMember(gameID, user.Account.ID)
		if instance == nil {
			if owner == nil {
				return nil, nil, nil
			}
			req := &Request{Session: e}
			err := owner.queueMissionDisconnect(req, user.Account.ID, gameID)
			if err != nil {
				return req, nil, fmt.Errorf("missionDisconnect: %w", err)
			}
			return req, nil, nil
		}
		req := &Request{Session: e}
		err := queueGameNotification(req, instance.Players(), 0x28, []tdf.Field{
			tdf.FieldNamed("CNTX", tdf.IntegerValue(0)),
			tdf.FieldNamed("GID", tdf.IntegerValue(uint64(gameID))),
			tdf.FieldNamed("PID", tdf.IntegerValue(uint64(user.Account.ID))),
			tdf.FieldNamed("REAS", tdf.IntegerValue(2)), // Build 103 BLAZESERVER_CONN_LOST.
		})
		if err != nil {
			return req, nil, fmt.Errorf("disconnectNotify: %w", err)
		}
		err = startRemainingCampaign(req, instance)
		if err != nil {
			return req, nil, fmt.Errorf("disconnectStart: %w", err)
		}
		return req, nil, nil
	}
	if owner == nil {
		return nil, nil, nil
	}
	before, isFound := owner.partyService.PartyForMember(user.Account.ID)
	if !isFound {
		return nil, nil, nil
	}
	if pending != nil && (pending.userID != user.Account.ID || pending.partyID != before.ID) {
		return nil, nil, nil
	}
	for _, member := range before.Members {
		peer := owner.userManager.UserByID(member.ID)
		if peer == nil || peer.CurrentGameID() != 0 || (owner.matchmaking != nil && owner.matchmaking.IsQueued(member.ID)) {
			return nil, nil, nil
		}
	}
	req := &Request{Session: e}
	reason := playgroupDisconnected
	if pending != nil {
		reason = playgroupLeft
	}
	response, err := completePlaygroupLeave(ctx, req, owner.partyService, owner.networkRegistry, before, user.Account.ID, reason)
	if err != nil {
		return req, response, fmt.Errorf("disconnectLeave: %w", err)
	}
	return req, response, nil
}
