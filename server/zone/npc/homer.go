package npc

import "time"

func (e Snapshot) IsNocturnaHomerReady(at time.Time) bool {
	return !at.Before(e.nocturnaHomerReadyAt)
}

// Build 103 pays at launch with the elapsed windup deducted from reuse.
func (e *Session) PayNocturnaHomerCooldown(plan AttackPlan, startedAt time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[plan.SourceObjectID]
	if !isFound || actor.IsDefeated || !actor.IsActionStarted || actor.ActionGeneration != plan.ActionGeneration ||
		plan.Profile.AbilityName != "NocturnaSpecialHomer" || !actor.IsNocturnaHomerReady(startedAt) {
		return false
	}
	actor.nocturnaHomerReadyAt = startedAt.Add(plan.Profile.Cooldown)
	e.npcs[plan.SourceObjectID] = actor
	return true
}
