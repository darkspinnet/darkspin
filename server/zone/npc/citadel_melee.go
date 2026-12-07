package npc

import "time"

func (e Snapshot) IsCitadelMeleeReady(at time.Time) bool {
	return !at.Before(e.status.citadelMeleeReadyAt)
}

func (e Snapshot) CitadelPhaseRetryAt() time.Time {
	if e.status.citadelHomingStunReadyAt.Before(e.status.citadelMeleeReadyAt) {
		return e.status.citadelHomingStunReadyAt
	}
	return e.status.citadelMeleeReadyAt
}

func (e *Session) PayCitadelMeleeCooldown(plan AttackPlan, startedAt time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[plan.SourceObjectID]
	if !isFound || actor.IsDefeated || !actor.IsActionStarted || actor.ActionGeneration != plan.ActionGeneration ||
		plan.Profile.AbilityName != "CitadelSpecialTwo_Melee" || !actor.IsCitadelMeleeReady(startedAt) {
		return
	}
	actor.status.citadelMeleeReadyAt = startedAt.Add(plan.Profile.Cooldown)
	e.npcs[plan.SourceObjectID] = actor
}
