package npc

import "time"

func (e Snapshot) RuptionMeleeReadyAt() time.Time {
	return e.status.ruptionMeleeReadyAt
}

func (e *Session) PayRuptionMeleeCooldown(plan AttackPlan, startedAt time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[plan.SourceObjectID]
	if !isFound || actor.IsDefeated || !actor.IsActionStarted ||
		actor.ActionGeneration != plan.ActionGeneration || plan.Profile.AbilityName != "NomadRuptionMeleeAttack" {
		return
	}
	actor.status.ruptionMeleeReadyAt = startedAt.Add(plan.Profile.Cooldown)
	e.npcs[plan.SourceObjectID] = actor
}
