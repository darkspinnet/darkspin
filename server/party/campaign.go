package party

// CampaignRoster reports which players still belong to the running mission or
// its results. Destroyed games and players who returned to ship have no entries.
type CampaignRoster interface {
	HasPlayer(int64) bool
}

type CampaignKickRequest struct {
	PartyID   uint32
	TargetID  int64
	MemberIDs []int64
	Roster    CampaignRoster
}

type campaignKickBlock struct {
	roster    CampaignRoster
	memberIDs []int64
}

// KickCampaignMember removes a voted-out player from their original party and
// rejects new invitations for that player while the party remains in the mission.
// The returned snapshots describe the same atomic membership change.
func (e *Service) KickCampaignMember(req CampaignKickRequest) (Snapshot, Snapshot, bool) {
	if e == nil || req.PartyID == 0 || req.TargetID <= 0 || req.Roster == nil {
		return Snapshot{}, Snapshot{}, false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	party := e.parties[req.PartyID]
	if party == nil || e.partyIDByUser[req.TargetID] != req.PartyID {
		return Snapshot{}, Snapshot{}, false
	}
	if _, isMember := party.members[req.TargetID]; !isMember {
		return Snapshot{}, Snapshot{}, false
	}
	for memberID := range party.campaignKickBlocks {
		party.isCampaignRejoinBlocked(memberID)
	}
	memberIDs := make([]int64, 0, len(party.members)-1)
	for _, memberID := range req.MemberIDs {
		if memberID == req.TargetID {
			continue
		}
		if _, isMember := party.members[memberID]; isMember && req.Roster.HasPlayer(memberID) {
			memberIDs = append(memberIDs, memberID)
		}
	}
	if len(memberIDs) != 0 {
		if party.campaignKickBlocks == nil {
			party.campaignKickBlocks = make(map[int64]campaignKickBlock)
		}
		party.campaignKickBlocks[req.TargetID] = campaignKickBlock{roster: req.Roster, memberIDs: memberIDs}
	}
	delete(party.invites, req.TargetID)
	before := snapshot(party)
	after := e.removeMember(party, req.TargetID)
	return before, after, true
}

// The caller owns the party mutex. Drop expired protection at the next access.
func (e *aggregate) isCampaignRejoinBlocked(targetID int64) bool {
	block, isFound := e.campaignKickBlocks[targetID]
	if !isFound {
		return false
	}
	for _, memberID := range block.memberIDs {
		if block.roster.HasPlayer(memberID) {
			return true
		}
	}
	delete(e.campaignKickBlocks, targetID)
	return false
}
