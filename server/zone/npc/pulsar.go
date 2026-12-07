package npc

import "time"

func (e Snapshot) FastSwipeReadyAt() time.Time {
	return e.status.fastSwipeReadyAt
}

func (e *Session) PayFastSwipeCooldown(plan AttackPlan, at time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[plan.SourceObjectID]
	if !isFound || actor.IsDefeated || !actor.IsActionStarted ||
		actor.ActionGeneration != plan.ActionGeneration || plan.Profile.AbilityName != "FastSwipe" ||
		at.Before(actor.FastSwipeReadyAt()) {
		return false
	}
	actor.status.fastSwipeReadyAt = at.Add(plan.Profile.Cooldown)
	e.npcs[plan.SourceObjectID] = actor
	return true
}
