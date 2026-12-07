package npc

import "time"

func (e Snapshot) CannonatorShotReadyAt() time.Time {
	return e.status.cannonatorShotReadyAt
}

func (e Snapshot) CannonatorMeleeReadyAt() time.Time {
	return e.status.cannonatorMeleeReadyAt
}

// Build 103's projectile template pays at launch and anchors reuse at cast start.
func (e *Session) PayCannonatorShotCooldown(plan AttackPlan, startedAt time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[plan.SourceObjectID]
	if !isFound || actor.IsDefeated || !actor.IsActionStarted || actor.ActionGeneration != plan.ActionGeneration ||
		plan.Profile.AbilityName != "ZelemBasicHybridProjectile" || startedAt.Before(actor.CannonatorShotReadyAt()) {
		return false
	}
	actor.status.cannonatorShotReadyAt = startedAt.Add(plan.Profile.Cooldown)
	e.npcs[plan.SourceObjectID] = actor
	return true
}

// Build 103's melee template waits for contact timing before payment.
func (e *Session) PayCannonatorMeleeCooldown(plan AttackPlan, startedAt time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[plan.SourceObjectID]
	if !isFound || actor.IsDefeated || !actor.IsActionStarted || actor.ActionGeneration != plan.ActionGeneration ||
		plan.Profile.AbilityName != "ZelemBasicHybridMelee" || startedAt.Before(actor.CannonatorMeleeReadyAt()) {
		return
	}
	actor.status.cannonatorMeleeReadyAt = startedAt.Add(plan.Profile.Cooldown)
	e.npcs[plan.SourceObjectID] = actor
}
