package npc

import "time"

func (e Snapshot) IsCitadelHomingStunReady(at time.Time) bool {
	return !at.Before(e.status.citadelHomingStunReadyAt)
}

// Build 103 pays at projectile launch and subtracts elapsed cast time.
func (e *Session) PayCitadelHomingStunCooldown(plan AttackPlan, startedAt, launchedAt time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[plan.SourceObjectID]
	if !isFound || actor.IsDefeated || !actor.IsActionStarted || actor.ActionGeneration != plan.ActionGeneration ||
		plan.Profile.AbilityName != "CitadelSpecialTwo_HomingStun" || !actor.IsCitadelHomingStunReady(launchedAt) {
		return false
	}
	actor.status.citadelHomingStunReadyAt = startedAt.Add(plan.Profile.Cooldown)
	e.npcs[plan.SourceObjectID] = actor
	return true
}
