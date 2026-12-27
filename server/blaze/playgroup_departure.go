package blaze

import (
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/darkspinnet/darkspin/server/blaze/tdf"
	"github.com/darkspinnet/darkspin/server/party"
)

const (
	playgroupLeft uint64 = iota
	playgroupDisconnected
	playgroupKicked
)

const playgroupManageAttributesPermission = uint64(8)

type playgroupDeparture struct {
	removedFields    []tdf.Field
	leaderFields     []tdf.Field
	permissionFields []tdf.Field
}

// The party lifecycle gate covers projection of a committed membership change.
func projectPlaygroupDeparture(
	networkRegistry *playgroupNetworkRegistry, before, after party.Snapshot, memberID int64, reason uint64,
) playgroupDeparture {
	networkRegistry.removeMember(before.ID, memberID)
	if len(after.Members) == 0 {
		networkRegistry.removeParty(before.ID)
	}
	departure := playgroupDeparture{removedFields: []tdf.Field{
		// Build 103 E3C060 and C2E2C0 use a scalar 64-bit user identity.
		tdf.FieldNamed("MLST", tdf.IntegerValue(uint64(memberID))),
		tdf.FieldNamed("PGID", tdf.IntegerValue(uint64(before.ID))),
		tdf.FieldNamed("REAS", tdf.IntegerValue(reason)),
	}}
	if after.LeaderID != 0 && after.LeaderID != before.LeaderID {
		networkRegistry.mu.Lock()
		network, isFound := networkRegistry.networksByPartyID[before.ID][after.LeaderID]
		if isFound {
			networkRegistry.hostsByParty[before.ID] = network
		} else {
			delete(networkRegistry.hostsByParty, before.ID)
		}
		networkRegistry.mu.Unlock()
		departure.leaderFields = []tdf.Field{
			tdf.FieldNamed("HSID", tdf.IntegerValue(playgroupLeaderSlotID(after))),
			tdf.FieldNamed("LID", tdf.IntegerValue(uint64(after.LeaderID))),
			tdf.FieldNamed("PGID", tdf.IntegerValue(uint64(before.ID))),
		}
		departure.permissionFields = []tdf.Field{
			tdf.FieldNamed("LID", tdf.IntegerValue(uint64(after.LeaderID))),
			tdf.FieldNamed("PERM", tdf.IntegerValue(playgroupManageAttributesPermission)),
			tdf.FieldNamed("PGID", tdf.IntegerValue(uint64(before.ID))),
		}
	}
	return departure
}

func playgroupKickHandler(partyService *party.Service, directory socialUserManager, networks *playgroupNetworkRegistry) Handler {
	return func(ctx context.Context, req *Request) (*Response, error) {
		actor := requestUser(req)
		if actor == nil {
			return &Response{ErrorCode: authInvalidUser}, nil
		}
		rawPartyID := fieldInteger(req.Fields, "PGID")
		rawMemberID := fieldInteger(req.Fields, "EID")
		if rawPartyID == 0 || rawPartyID > math.MaxUint32 || rawMemberID == 0 || rawMemberID > math.MaxInt64 {
			return &Response{ErrorCode: playgroupJoinInvalidEntity}, nil
		}
		partyID, memberID := uint32(rawPartyID), int64(rawMemberID)
		target := directory.UserByID(memberID)
		// In-mission removal must go through the campaign ballot.
		if actor.CurrentGameID() != 0 || target != nil && target.CurrentGameID() != 0 {
			return &Response{ErrorCode: playgroupJoinNotAuthorized}, nil
		}
		current, isFound := partyService.Lookup(partyID)
		if !isFound {
			return &Response{ErrorCode: playgroupJoinNotFound}, nil
		}
		if current.LeaderID != actor.Account.ID || memberID == actor.Account.ID {
			return &Response{ErrorCode: playgroupJoinNotAuthorized}, nil
		}
		if !slices.ContainsFunc(current.Members, func(member party.Member) bool { return member.ID == memberID }) {
			return &Response{ErrorCode: playgroupJoinInvalidEntity}, nil
		}
		before, after, isRemoved := partyService.KickShipMember(partyID, actor.Account.ID, memberID)
		if !isRemoved {
			return &Response{ErrorCode: playgroupJoinNotAuthorized}, nil
		}
		err := queuePlaygroupDeparture(req, networks, before, after, memberID, playgroupKicked)
		if err != nil {
			return nil, fmt.Errorf("shipKick: %w", err)
		}
		return &Response{}, nil
	}
}
