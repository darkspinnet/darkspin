package blaze

import (
	"errors"
	"fmt"

	"github.com/darkspinnet/darkspin/server/blaze/tdf"
	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/party"
)

const campaignKickReason = uint64(8)

// PublishCampaignKick projects a committed campaign vote to the original game
// roster and removes the target from the specified playgroup if still joined.
func PublishCampaignKick(
	servers []*Server, instance *game.Instance, partyID uint32, targetID int64, memberIDs []int64,
) error {
	if instance == nil || instance.ID == 0 || targetID <= 0 {
		return errors.New("campaign kick notification invalid")
	}
	before, after, departure := prepareCampaignKick(servers, party.CampaignKickRequest{
		PartyID: partyID, TargetID: targetID, MemberIDs: memberIDs, Roster: instance,
	})
	recipientIDs := append([]int64(nil), memberIDs...)
	recipientIDs = append(recipientIDs, targetID)
	gameErr := sendCampaignKickNotification(servers, recipientIDs, GameManagerComponentID, 0x28, []tdf.Field{
		tdf.FieldNamed("CNTX", tdf.IntegerValue(0)),
		tdf.FieldNamed("GID", tdf.IntegerValue(uint64(instance.ID))),
		tdf.FieldNamed("PID", tdf.IntegerValue(uint64(targetID))),
		tdf.FieldNamed("REAS", tdf.IntegerValue(campaignKickReason)),
	})
	removeErr := sendCampaignKickNotification(servers, campaignKickMemberIDs(before.Members),
		PlaygroupsComponentID, 0x35, departure.removedFields)
	leaderErr := sendCampaignKickNotification(servers, campaignKickMemberIDs(after.Members),
		PlaygroupsComponentID, 0x4f, departure.leaderFields)
	permissionErr := sendCampaignKickNotification(servers, campaignKickMemberIDs(after.Members),
		PlaygroupsComponentID, 0x50, departure.permissionFields)
	err := errors.Join(gameErr, removeErr, leaderErr, permissionErr)
	if err != nil {
		return fmt.Errorf("campaignKickNotify: %w", err)
	}
	return nil
}

func prepareCampaignKick(servers []*Server, req party.CampaignKickRequest) (party.Snapshot, party.Snapshot, playgroupDeparture) {
	if req.PartyID == 0 {
		return party.Snapshot{}, party.Snapshot{}, playgroupDeparture{}
	}
	registries := make(map[*Registry]struct{})
	for _, server := range servers {
		if server == nil || server.registry == nil {
			continue
		}
		registry := server.registry
		if _, isSeen := registries[registry]; isSeen {
			continue
		}
		registries[registry] = struct{}{}
		before, after, departure := registry.prepareCampaignKick(req)
		if before.ID != 0 {
			return before, after, departure
		}
	}
	return party.Snapshot{}, party.Snapshot{}, playgroupDeparture{}
}

func (e *Registry) prepareCampaignKick(req party.CampaignKickRequest) (party.Snapshot, party.Snapshot, playgroupDeparture) {
	e.partyLifecycle.Lock()
	defer e.partyLifecycle.Unlock()
	e.mu.RLock()
	owner := e.playgroupDisconnect
	e.mu.RUnlock()
	if owner == nil {
		return party.Snapshot{}, party.Snapshot{}, playgroupDeparture{}
	}
	before, after, isRemoved := owner.partyService.KickCampaignMember(req)
	if !isRemoved {
		return party.Snapshot{}, party.Snapshot{}, playgroupDeparture{}
	}
	return before, after, projectPlaygroupDeparture(owner.networkRegistry, before, after, req.TargetID, playgroupKicked)
}

func campaignKickMemberIDs(members []party.Member) []int64 {
	memberIDs := make([]int64, 0, len(members))
	for _, member := range members {
		memberIDs = append(memberIDs, member.ID)
	}
	return memberIDs
}

func sendCampaignKickNotification(
	servers []*Server, memberIDs []int64, component, command uint16, fields []tdf.Field,
) error {
	if len(fields) == 0 || len(memberIDs) == 0 {
		return nil
	}
	frame, err := encodeNotification(component, command, fields)
	if err != nil {
		return fmt.Errorf("kickFrame: %w", err)
	}
	var failures []error
	sessions := make(map[*Session]struct{})
	for _, server := range servers {
		if server == nil {
			continue
		}
		for _, memberID := range memberIDs {
			for _, session := range server.sessionsForUser(memberID) {
				if _, isSeen := sessions[session]; isSeen {
					continue
				}
				sessions[session] = struct{}{}
				session.traceFrame("out", frame)
				err = session.send(frame)
				if err != nil {
					failures = append(failures, fmt.Errorf("kickSend[%d:%d]: %w", session.ID, command, err))
				}
			}
		}
	}
	if len(failures) != 0 {
		return fmt.Errorf("kickDelivery: %w", errors.Join(failures...))
	}
	return nil
}
