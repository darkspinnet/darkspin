package npc

import "time"

func (e *Session) PayNomadLeapCooldown(plan AttackPlan, startedAt time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[plan.SourceObjectID]
	if !isFound || actor.IsDefeated || !actor.IsActionStarted ||
		actor.ActionGeneration != plan.ActionGeneration || startedAt.Before(actor.NomadLeapReadyAt) {
		return
	}
	actor.NomadLeapReadyAt = startedAt.Add(plan.Profile.Cooldown)
	e.npcs[plan.SourceObjectID] = actor
}
