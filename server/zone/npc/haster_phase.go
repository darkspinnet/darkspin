package npc

import "time"

func (e Snapshot) HasterBuffReadyAt() time.Time {
	return e.status.hasterBuffReadyAt
}

func (e Snapshot) HasterShotReadyAt() time.Time {
	return e.status.hasterShotReadyAt
}

// Both build-103 Haster casts pay at their hit step and anchor reuse at cast start.
func (e *Session) PayHasterCooldown(plan AttackPlan, startedAt time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[plan.SourceObjectID]
	if !isFound || actor.IsDefeated || !actor.IsActionStarted || actor.ActionGeneration != plan.ActionGeneration {
		return false
	}
	var readyAt *time.Time
	switch plan.Profile.AbilityName {
	case "CastZelemHasteBuff":
		readyAt = &actor.status.hasterBuffReadyAt
	case "ZelemHasterAttack":
		readyAt = &actor.status.hasterShotReadyAt
	default:
		return false
	}
	if startedAt.Before(*readyAt) {
		return false
	}
	*readyAt = startedAt.Add(plan.Profile.Cooldown)
	e.npcs[plan.SourceObjectID] = actor
	return true
}
