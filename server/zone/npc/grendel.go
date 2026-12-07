package npc

import "time"

func (e Snapshot) GrendelHeadbuttReadyAt() time.Time {
	return e.status.grendelHeadbuttReadyAt
}

func (e *Session) PayGrendelHeadbuttCooldown(plan AttackPlan, startedAt time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[plan.SourceObjectID]
	if !isFound || actor.IsDefeated || !actor.IsActionStarted || actor.ActionGeneration != plan.ActionGeneration ||
		plan.Profile.AbilityName != "CryosBasicChargeHeadbutt" || startedAt.Before(actor.GrendelHeadbuttReadyAt()) {
		return
	}
	actor.status.grendelHeadbuttReadyAt = startedAt.Add(plan.Profile.Cooldown)
	e.npcs[plan.SourceObjectID] = actor
}
