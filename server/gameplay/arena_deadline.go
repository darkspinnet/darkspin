package gameplay

import (
	"math/rand/v2"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/squad"
)

type arenaDeadlineSquad struct {
	team            uint32
	survivorCount   int
	hitPoint        float64
	maximumHitPoint float64
}

func (e *arenaRoundClock) recordRoundSquadsLocked() {
	e.squadsBySlot = make(map[uint16]arenaDeadlineSquad)
	for _, member := range e.registry.sessions {
		if e.isRoundSquad(member) {
			e.squadsBySlot[member.binding.Slot] = arenaDeadlineSquadScore(member)
		}
	}
}

func (e *arenaRoundClock) deadlineWinnerLocked() uint32 {
	var teams [2]arenaDeadlineSquad
	activeSlots := make(map[uint16]bool, len(e.squadsBySlot))
	for _, member := range e.registry.sessions {
		if !e.isRoundSquad(member) {
			continue
		}
		score := arenaDeadlineSquadScore(member)
		team := &teams[score.team-1]
		team.survivorCount += score.survivorCount
		team.hitPoint += score.hitPoint
		team.maximumHitPoint += score.maximumHitPoint
		activeSlots[member.binding.Slot] = true
	}
	// Keep a departing squad's round-entry maximum in the denominator, with
	// zero living heroes and zero current health. Leaving cannot raise team health.
	for slot, score := range e.squadsBySlot {
		if !activeSlots[slot] {
			teams[score.team-1].maximumHitPoint += score.maximumHitPoint
		}
	}
	first, second := teams[0], teams[1]
	switch {
	case first.survivorCount > second.survivorCount:
		return 1
	case second.survivorCount > first.survivorCount:
		return 2
	}
	// Compare sums of current health divided by sums of effective maximums.
	// Every available squad slot contributes to the denominator, even if dead.
	firstHealth := first.hitPoint * second.maximumHitPoint
	secondHealth := second.hitPoint * first.maximumHitPoint
	switch {
	case firstHealth > secondHealth:
		return 1
	case secondHealth > firstHealth:
		return 2
	default:
		// The round lock protects the single fair draw and the result it settles.
		return uint32(1 + rand.IntN(2))
	}
}

func (e *arenaRoundClock) isRoundSquad(member gameplayPeerSession) bool {
	return member.binding.GameID == e.gameID && member.binding.Mode == game.ModeArena &&
		member.binding.Team >= 1 && member.binding.Team <= 2 &&
		member.isArenaCombatActive && member.stage.IsDungeon() && member.squad != nil
}

func arenaDeadlineSquadScore(member gameplayPeerSession) arenaDeadlineSquad {
	score := arenaDeadlineSquad{team: uint32(member.binding.Team)}
	for index := uint32(0); index < squad.Size; index++ {
		character, isFound := member.squad.Character(index)
		if !isFound || !character.IsAvailable {
			continue
		}
		maximum := max(0, float64(member.characterHitPointMaximum(index)))
		score.maximumHitPoint += maximum
		if character.HitPoints > 0 {
			score.survivorCount++
			score.hitPoint += min(float64(character.HitPoints), maximum)
		}
	}
	return score
}
