package zone

import (
	"errors"
	"fmt"
)

// ExperienceAward is one accepted live-to-dead NPC reward. BaseExperience
// preserves the authored class value before party and equipment bonuses.
type ExperienceAward struct {
	ObjectID       uint32
	BaseExperience uint32
	MemberAwards   map[uint64]uint32
}

// ExperienceCommit is the idempotent successful-mission persistence state for
// one zone member.
type ExperienceCommit struct {
	Amount       uint32
	CumulativeXP uint32
	Level        uint32
	IsReserved   bool
	IsCommitted  bool
}

// PartyExperience keeps fractional XP until each player's equipment bonus is applied.
func (e *Zone) PartyExperience(baseExperience uint32) float64 {
	const (
		extraPlayerPercent = 20
		botPercent         = 10
	)
	e.mu.RLock()
	defer e.mu.RUnlock()
	playerCount, botCount := 0, 0
	for _, member := range e.members {
		if !member.IsConnected {
			continue
		}
		if member.IsServerBot {
			botCount++
			continue
		}
		playerCount++
	}
	bonusPercent := max(0, playerCount-1)*extraPlayerPercent + botCount*botPercent
	return float64(baseExperience) * float64(100+bonusPercent) / 100
}

// RecordNPCExperience accepts one NPC reward exactly once and adds each
// member-specific modified award to the current mission ledger.
func (e *Zone) RecordNPCExperience(
	objectID uint32, baseExperience uint32, memberAwards map[uint64]uint32,
) (map[uint64]uint32, bool, error) {
	if e == nil || objectID == 0 || baseExperience == 0 || len(memberAwards) == 0 {
		return nil, false, errors.New("zone experience invalid")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.state != StateActive {
		return nil, false, errors.New("zone experience inactive")
	}
	if _, isFound := e.experienceAwards[objectID]; isFound {
		return nil, false, nil
	}
	award := ExperienceAward{
		ObjectID: objectID, BaseExperience: baseExperience,
		MemberAwards: make(map[uint64]uint32, len(memberAwards)),
	}
	totals := make(map[uint64]uint32, len(memberAwards))
	for userID, experience := range memberAwards {
		member, isMemberFound := e.members[userID]
		if !isMemberFound || member.IsServerBot || experience == 0 {
			continue
		}
		if experience > ^uint32(0)-e.experienceTotals[userID] {
			return nil, false, fmt.Errorf("zone experience overflow: user %d", userID)
		}
		award.MemberAwards[userID] = experience
		totals[userID] = e.experienceTotals[userID] + experience
	}
	if len(award.MemberAwards) == 0 {
		return nil, false, errors.New("zone experience members empty")
	}
	for userID, experience := range totals {
		e.experienceTotals[userID] = experience
	}
	e.experienceAwards[objectID] = award
	return totals, true, nil
}

// ProvisionalExperience returns one member's uncommitted current-mission XP.
func (e *Zone) ProvisionalExperience(userID uint64) uint32 {
	if e == nil || userID == 0 {
		return 0
	}
	e.mu.RLock()
	experience := e.experienceTotals[userID]
	e.mu.RUnlock()
	return experience
}

// ReserveExperienceCommit serializes the successful-mission persistence
// boundary. A committed result is returned for presentation retries.
func (e *Zone) ReserveExperienceCommit(userID uint64) (ExperienceCommit, bool) {
	if e == nil || userID == 0 {
		return ExperienceCommit{}, false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	member, isMemberFound := e.members[userID]
	if !isMemberFound || member.IsServerBot {
		return ExperienceCommit{}, false
	}
	current := e.experienceCommits[userID]
	if current.IsCommitted || current.IsReserved {
		return current, false
	}
	current.Amount = e.experienceTotals[userID]
	current.IsReserved = true
	e.experienceCommits[userID] = current
	return current, true
}

// CommitExperience records the persisted cumulative account result.
func (e *Zone) CommitExperience(userID uint64, cumulativeXP uint32, level uint32, awardedXP uint32) bool {
	if e == nil || userID == 0 || level == 0 {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	current := e.experienceCommits[userID]
	if !current.IsReserved || current.IsCommitted {
		return false
	}
	current.CumulativeXP = cumulativeXP
	current.Level = level
	current.Amount = awardedXP
	current.IsReserved = false
	current.IsCommitted = true
	e.experienceCommits[userID] = current
	return true
}

// RollbackExperienceCommit releases a failed persistence reservation.
func (e *Zone) RollbackExperienceCommit(userID uint64) {
	if e == nil || userID == 0 {
		return
	}
	e.mu.Lock()
	current := e.experienceCommits[userID]
	if current.IsReserved && !current.IsCommitted {
		current.IsReserved = false
		e.experienceCommits[userID] = current
	}
	e.mu.Unlock()
}
