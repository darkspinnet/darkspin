package npc

import (
	"fmt"
	"time"
)

// Build 103 Modifiers/0x270EAC51.lua restores 60% health and holds Immune
// throughout gen_death_resurrected, then removes it after this float32 wait.
const StalkerResurrectionDuration = time.Duration(2_029_999_971)

const stalkerResurrectionPassive = "NomadBioSpecialTwoPassiveModifier"

type stalkerResurrectionCycle struct {
	startedAt         time.Time
	spentWindow       time.Time
	diedAt            time.Time
	period            time.Duration
	armingDelay       time.Duration
	isEffectPublished bool
}

func HasStalkerResurrection(plan SpawnPlan) bool {
	if graph := plan.NPCProfile.AIGraph; graph != nil && graph.IsResolved {
		return graph.PassiveAbility != nil && *graph.PassiveAbility == stalkerResurrectionPassive
	}
	return nounSpecies(plan.NounName) == "nomadbiospecialtwo"
}

func startStalkerResurrection(plan SpawnPlan, at time.Time) stalkerResurrectionCycle {
	if !HasStalkerResurrection(plan) {
		return stalkerResurrectionCycle{}
	}
	index := EffectivePassiveRank(plan) - 1
	return stalkerResurrectionCycle{
		startedAt:   at,
		period:      [...]time.Duration{15 * time.Second, 12 * time.Second, 9 * time.Second}[index],
		armingDelay: [...]time.Duration{10 * time.Second, 6 * time.Second, 3 * time.Second}[index],
	}
}

// The passive re-requests the same ranked child on expiry. The child checks
// whether the agent is alive after its initial wait, then can revive once.
func (e stalkerResurrectionCycle) armedWindow(at time.Time) time.Time {
	if e.startedAt.IsZero() || at.Before(e.startedAt) {
		return time.Time{}
	}
	phase := at.Sub(e.startedAt) % e.period
	if phase < e.armingDelay {
		return time.Time{}
	}
	return at.Add(-phase)
}

func (e *stalkerResurrectionCycle) defeat(at time.Time, isForced bool) bool {
	if e.startedAt.IsZero() {
		return false
	}
	e.diedAt = at
	window := e.armedWindow(at)
	if isForced || window.IsZero() || window.Equal(e.spentWindow) {
		return false
	}
	e.spentWindow = window
	return true
}

func (e *stalkerResurrectionCycle) revive(at time.Time) {
	window := e.armedWindow(at)
	if !window.IsZero() && !e.diedAt.IsZero() && !e.diedAt.After(window.Add(e.armingDelay)) {
		// Another source can raise a corpse that was already dead when this
		// window armed. Its original resurrection callback missed that life.
		e.spentWindow = window
	}
	e.diedAt = time.Time{}
}

func (e Snapshot) IsStalkerResurrectionEffectActive(at time.Time) bool {
	return e.IsPublished && !e.IsBirthPending && !e.IsDefeated && e.HitPoint > 0 &&
		!e.stalkerResurrection.armedWindow(at).IsZero()
}

type StalkerResurrectionEffect struct {
	ObjectID uint32
	IsActive bool
}

func (e *Session) StalkerResurrectionEffects(at time.Time) []StalkerResurrectionEffect {
	if e == nil || at.IsZero() {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	var effects []StalkerResurrectionEffect
	for _, objectID := range e.objectIDs {
		actor := e.npcs[objectID]
		cycle := &actor.stalkerResurrection
		if cycle.startedAt.IsZero() || !actor.IsPublished || actor.IsBirthPending || actor.IsDefeated {
			continue
		}
		isActive := actor.IsStalkerResurrectionEffectActive(at)
		if cycle.isEffectPublished != isActive {
			cycle.isEffectPublished = isActive
			e.npcs[objectID] = actor
			effects = append(effects, StalkerResurrectionEffect{ObjectID: objectID, IsActive: isActive})
		}
	}
	return effects
}

func (e *Session) ResurrectStalker(objectID uint32) (Snapshot, error) {
	npc, err := e.resurrect(objectID, 0.6, true, StalkerResurrectionDuration)
	if err != nil {
		return Snapshot{}, fmt.Errorf("stalkerResurrect: %w", err)
	}
	return npc, nil
}
