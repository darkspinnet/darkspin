package npc

import "time"

const BlastopodStanceModifierName = "CitadelSpecificFour_Passive"
const BlastopodStanceIdleAnimation = "ctd_minn_tc_x4_idle_combat"

func (e *Session) SetBlastopodDeployed(objectID uint32, generation uint64, isDeployed bool) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[objectID]
	if !isFound || actor.IsDefeated || !actor.IsActionStarted || actor.ActionGeneration != generation ||
		actor.IsBlastopodDeployed == isDeployed {
		return false
	}
	actor.IsBlastopodDeployed = isDeployed
	e.npcs[objectID] = actor
	return true
}

func (e *Session) PayBlastopodBoltCooldown(plan AttackPlan, startedAt time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[plan.SourceObjectID]
	if !isFound || actor.IsDefeated || !actor.IsActionStarted || actor.ActionGeneration != plan.ActionGeneration ||
		!actor.IsBlastopodDeployed || startedAt.Before(actor.BlastopodBoltReadyAt) {
		return
	}
	actor.BlastopodBoltReadyAt = startedAt.Add(plan.Profile.Cooldown)
	e.npcs[plan.SourceObjectID] = actor
}
