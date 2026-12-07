package npc

import "time"

func (e Snapshot) IsNocturnaHomerReady(at time.Time) bool {
	return !at.Before(e.nocturnaHomerReadyAt)
}

// The projectile template pays the cooldown at the hit-time launch.
func (e *Session) PayNocturnaHomerCooldown(plan AttackPlan, at time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[plan.SourceObjectID]
	if !isFound || actor.IsDefeated || !actor.IsActionStarted || actor.ActionGeneration != plan.ActionGeneration ||
		!actor.IsNocturnaHomerReady(at) {
		return false
	}
	actor.nocturnaHomerReadyAt = at.Add(plan.Profile.Cooldown)
	e.npcs[plan.SourceObjectID] = actor
	return true
}
