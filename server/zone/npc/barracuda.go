package npc

import "time"

func (e *Session) PayBarracudaCooldown(plan AttackPlan, at time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[plan.SourceObjectID]
	if !isFound || actor.IsDefeated || !actor.IsActionStarted || actor.ActionGeneration != plan.ActionGeneration {
		return
	}
	switch plan.Profile.AbilityName {
	case "ZelemBasicRanged":
		actor.BarracudaShotReadyAt = at.Add(plan.Profile.Cooldown)
	case "ZelemBasicRanged_Blink":
		actor.BarracudaBlinkReadyAt = at.Add(plan.Profile.Cooldown)
	default:
		return
	}
	e.npcs[plan.SourceObjectID] = actor
}

func (e *Session) ResetBarracudaShotCooldown(plan AttackPlan) {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[plan.SourceObjectID]
	if !isFound || actor.IsDefeated || !actor.IsActionStarted || actor.ActionGeneration != plan.ActionGeneration {
		return
	}
	actor.BarracudaShotReadyAt = time.Time{}
	e.npcs[plan.SourceObjectID] = actor
}
