package gameplay

import (
	"github.com/darkspinnet/darkspin/server/game"
	zoneresult "github.com/darkspinnet/darkspin/server/zone/result"
	resultraknet "github.com/darkspinnet/darkspin/server/zone/result/raknet103"
)

// cashOutReceiptRequest gathers party rows while their gameplay results are
// active or retained for rejoin. Every participant commits their own receipt.
func (r campaignResultRuntime) cashOutReceiptRequest(
	member gameplayPeerSession, snapshot zoneresult.Snapshot, receipt zoneresult.CashOutReceipt,
) resultraknet.CashOutReceiptRequest {
	req := resultraknet.CashOutReceiptRequest{
		PlayerSlot: member.binding.Slot, Receipt: receipt,
		CompletedIndex: snapshot.CompletedIndex, PlanetsCompleted: snapshot.PlanetsCompleted,
		MedalCounts: snapshot.MedalCounts, StartingExperience: snapshot.StartingExperience,
		FinalExperience: snapshot.FinalExperience, DNAAwards: member.cashOutDNAAwards(),
	}
	if member.zone == nil || member.zone.CompletionID() != snapshot.ResultID {
		return req
	}
	r.registry.mutex.RLock()
	defer r.registry.mutex.RUnlock()
	for _, candidate := range r.registry.sessions {
		addCashOutPartyMember(&req.PartyMembers, member, candidate, snapshot)
	}
	now := r.registry.now()
	for _, retained := range r.registry.retainedSessions {
		if retained != nil && now.Before(retained.expiresAt) {
			addCashOutPartyMember(&req.PartyMembers, member, retained.peerSession, snapshot)
		}
	}
	return req
}

func (e gameplayPeerSession) cashOutDNAAwards() [4]uint32 {
	dnaAwards := e.chainDNAAwards
	if e.zone == nil {
		return dnaAwards
	}
	missionDNAAwards, missionXPAwards := e.zone.MissionRewardAmounts()
	_ = missionXPAwards
	for slot, amount := range missionDNAAwards {
		dnaAwards[slot] += min(amount, ^uint32(0)-dnaAwards[slot])
	}
	return dnaAwards
}

func addCashOutPartyMember(members *[4]resultraknet.CashOutParticipant,
	recipient, candidate gameplayPeerSession, snapshot zoneresult.Snapshot,
) {
	binding := candidate.binding
	slot := binding.Slot
	if candidate.chainResult == nil || candidate.zone != recipient.zone ||
		binding.Mode != game.ModeChain || binding.GameID != snapshot.GameID || binding.UserID == 0 ||
		binding.UserID == snapshot.UserID || slot == recipient.binding.Slot || int(slot) >= len(members) ||
		members[slot].Receipt.IsCommitted || snapshot.ParticipantIDs[slot] != binding.UserID {
		return
	}
	otherResult := candidate.chainResult.Snapshot()
	if otherResult.Phase != zoneresult.ChainCashOut || otherResult.GameID != snapshot.GameID ||
		otherResult.UserID != binding.UserID || otherResult.ResultID != snapshot.ResultID ||
		otherResult.CompletedIndex != snapshot.CompletedIndex || otherResult.PlanetsCompleted != snapshot.PlanetsCompleted ||
		!otherResult.CashOutReceipt.IsCommitted || otherResult.CashOutReceipt.ResultID != snapshot.ResultID {
		return
	}
	members[slot] = resultraknet.CashOutParticipant{
		Receipt: otherResult.CashOutReceipt, StartingExperience: otherResult.StartingExperience,
		FinalExperience: otherResult.FinalExperience,
	}
}
