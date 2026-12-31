package zone

import (
	"errors"
	"fmt"
	"time"

	zoneboss "github.com/darkspinnet/darkspin/server/zone/boss"
	zoneoutcome "github.com/darkspinnet/darkspin/server/zone/outcome"
	zoneresult "github.com/darkspinnet/darkspin/server/zone/result"
)

// ReserveResult admits one current zone member into the result transaction
// after the shared boss encounter reaches its completed phase.
func (e *Zone) ReserveResult(member Member) (uint32, bool) {
	if e == nil {
		return 0, false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.isCurrentHumanMember(member) || e.info.Boss == nil ||
		e.info.Outcome == nil {
		return 0, false
	}
	boss := e.info.Boss.Snapshot()
	if boss.Phase != zoneboss.PhaseComplete || boss.LeaderObjectID == 0 {
		return 0, false
	}
	isReserved := e.info.Outcome.Reserve(
		outcomeMember(member), boss.LeaderObjectID,
	)
	if !isReserved {
		return 0, false
	}
	if e.missionCompletedAt.IsZero() {
		e.missionCompletedAt = time.Now()
	}
	return boss.LeaderObjectID, true
}

// MissionActivity counts pickups even when the player subsequently converts a part.
func (e *Zone) MissionActivity(userID uint64, now time.Time) (time.Duration, uint32, uint32) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	start := e.startedAt
	if !e.survival.startedAt.IsZero() {
		start = e.survival.startedAt
	}
	if !e.missionCompletedAt.IsZero() {
		now = e.missionCompletedAt
	}
	return max(0, now.Sub(start)), e.missionPickupCounts[userID], e.missionDNAAwards[userID]
}

func (e *Zone) MissionCompletionDuration() time.Duration {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return max(0, e.missionCompletedAt.Sub(e.startedAt))
}

// RecordMissionDNAAwards records the recipients whose accounts accepted this pickup.
func (e *Zone) RecordMissionDNAAwards(userIDs []uint64, amount uint32) {
	if amount == 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, userID := range userIDs {
		member, isFound := e.members[userID]
		if !isFound || member.IsServerBot {
			continue
		}
		e.missionDNAAwards[userID] += min(amount, ^uint32(0)-e.missionDNAAwards[userID])
	}
}

// MissionRewardAmounts presents committed awards in the current player slots.
func (e *Zone) MissionRewardAmounts() (dnaAwards, xpAwards [4]uint32) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	dnaAwards, xpAwards = e.completedDNAAwards, e.completedXPAwards
	for userID, member := range e.members {
		if member.IsServerBot || int(member.Slot) >= len(dnaAwards) {
			continue
		}
		dnaAwards[member.Slot] = e.missionDNAAwards[userID]
		if commit := e.experienceCommits[userID]; commit.IsCommitted {
			xpAwards[member.Slot] = commit.Amount
		}
	}
	return dnaAwards, xpAwards
}

func (e *Zone) ReservedResultBossObjectID(member Member) (uint32, bool) {
	if e == nil {
		return 0, false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	if !e.isCurrentHumanMember(member) || e.info.Outcome == nil {
		return 0, false
	}
	return e.info.Outcome.ReservedBossObjectID(outcomeMember(member))
}

func (e *Zone) RollbackResult(member Member) error {
	if e == nil {
		return errors.New("nil zone")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.isCurrentHumanMember(member) || e.info.Outcome == nil {
		return errors.New("zone result member unavailable")
	}
	err := e.info.Outcome.Rollback(outcomeMember(member))
	if err != nil {
		return fmt.Errorf("resultRollback: %w", err)
	}
	return nil
}

// CommitResult coordinates the zone-owned vote, result ledger, boss outcome,
// and member outcome authorities. Transport adapters only project the result.
func (e *Zone) CommitResult(
	member Member, snapshot zoneresult.Snapshot,
) (*zoneresult.Session, error) {
	if e == nil {
		return nil, errors.New("nil zone")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.isCurrentHumanMember(member) || e.info.Boss == nil ||
		e.info.Outcome == nil || e.info.ResultVote == nil ||
		e.info.Result == nil {
		return nil, errors.New("zone result authority unavailable")
	}
	bossObjectID, isReserved := e.info.Outcome.ReservedBossObjectID(
		outcomeMember(member),
	)
	if !isReserved {
		return nil, errors.New("zone result not reserved")
	}
	if snapshot.BossObjectID != 0 && snapshot.BossObjectID != bossObjectID {
		return nil, errors.New("zone result boss mismatch")
	}
	snapshot.BossObjectID = bossObjectID
	for _, participant := range e.members {
		if !participant.IsServerBot && int(participant.Slot) < len(snapshot.ParticipantIDs) {
			snapshot.ParticipantIDs[participant.Slot] = participant.UserID
		}
	}
	voteSnapshot := e.info.ResultVote.Snapshot()
	if voteSnapshot.Epoch == 0 {
		err := e.info.ResultVote.Begin(snapshot.ResultID)
		if err != nil {
			rollbackErr := e.info.Outcome.Rollback(outcomeMember(member))
			return nil, fmt.Errorf(
				"resultVote: %w", errors.Join(err, rollbackErr),
			)
		}
	}
	resultSession, err := e.info.Result.Put(resultVoter(member), snapshot)
	if err != nil {
		rollbackErr := e.info.Outcome.Rollback(outcomeMember(member))
		return nil, fmt.Errorf(
			"resultLedger: %w", errors.Join(err, rollbackErr),
		)
	}
	if !e.info.Boss.CommitOutcome() ||
		!e.info.Outcome.Commit(outcomeMember(member)) {
		e.info.Result.Remove(resultVoter(member))
		return nil, errors.New("zone result commit rejected")
	}
	slot := e.members[member.UserID].Slot
	e.completedDNAAwards[slot] = e.missionDNAAwards[member.UserID]
	if commit := e.experienceCommits[member.UserID]; commit.IsCommitted {
		e.completedXPAwards[slot] = commit.Amount
	}
	isAllCommitted := e.info.Outcome.AreAllCommitted()
	if isAllCommitted {
		e.state = StateComplete
		// A pre-result checkpoint cannot faithfully represent the shared vote.
		// Keep it while any participant still needs to enter results so a process
		// exit cannot strand that participant, then retire it at the shared
		// completion boundary. Durable XP receipts make encounter replay safe.
		if e.info.Checkpoint != nil && !e.isSuperseded {
			e.info.Checkpoint.Discard(e.id)
		}
	}
	return resultSession, nil
}

func (e *Zone) CastResultVote(
	member Member, epoch uint64, choice zoneresult.VoteChoice, squadID uint32,
) (zoneresult.VoteSnapshot, bool) {
	if e == nil {
		return zoneresult.VoteSnapshot{}, false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	if !e.isCurrentHumanMember(member) || e.info.ResultVote == nil {
		return zoneresult.VoteSnapshot{}, false
	}
	return e.info.ResultVote.Cast(
		resultVoter(member), epoch, choice, squadID,
	)
}

func (e *Zone) ResultVoteOutcome(
	member Member, epoch uint64,
) (zoneresult.VoteOutcome, bool) {
	if e == nil {
		return zoneresult.VoteOutcome{}, false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	if !e.isCurrentHumanMember(member) || e.info.ResultVote == nil {
		return zoneresult.VoteOutcome{}, false
	}
	return e.info.ResultVote.Outcome(resultVoter(member), epoch)
}

func (e *Zone) ResultVoteCountdown(member Member, epoch uint64) (time.Duration, bool) {
	if e == nil {
		return 0, false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	if !e.isCurrentHumanMember(member) || e.info.ResultVote == nil {
		return 0, false
	}
	return e.info.ResultVote.Countdown(resultVoter(member), epoch)
}

// CompleteMission advances the ordinary boss authority to its completed
// phase. It creates only the stable leader identity needed by the normal
// result transaction when the authored boss was not spawned.
func (e *Zone) CompleteMission() (uint32, error) {
	if e == nil {
		return 0, errors.New("nil zone")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.info.Boss == nil || e.info.ObjectID == nil {
		return 0, errors.New("zone completion unavailable")
	}
	bossObjectID := e.info.Boss.Snapshot().LeaderObjectID
	if bossObjectID == 0 {
		var err error
		bossObjectID, err = e.info.ObjectID.Reserve(1)
		if err != nil {
			return 0, fmt.Errorf("resultObjectID: %w", err)
		}
	}
	err := e.info.Boss.CompleteWithLeader(bossObjectID)
	if err != nil {
		return 0, fmt.Errorf("resultBoss: %w", err)
	}
	return bossObjectID, nil
}

func (e *Zone) isCurrentHumanMember(member Member) bool {
	current, isFound := e.members[member.UserID]
	return isFound && !current.IsServerBot && current.PeerGeneration == member.PeerGeneration
}

func outcomeMember(member Member) zoneoutcome.Member {
	return zoneoutcome.Member{
		UserID: member.UserID, PeerGeneration: member.PeerGeneration,
	}
}

func resultVoter(member Member) zoneresult.Voter {
	return zoneresult.Voter{
		UserID: member.UserID, PeerGeneration: member.PeerGeneration, Slot: member.Slot,
	}
}
