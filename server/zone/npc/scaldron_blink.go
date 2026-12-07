package npc

import "time"

func IsScaldronBasicBlinkNoun(nounName string) bool {
	profile, isFound := ActionProfileForNoun(nounName)
	return isFound && profile.AbilityName == "ScaldronBasicBlink_AttackBlink"
}

func ScaldronBlinkMeleeProfile(plan SpawnPlan, profile ActionProfile) ActionProfile {
	profile.AbilityName = "ScaldronBasicBlink_Attack"
	profile.Cooldown = [...]time.Duration{5 * time.Second, 4 * time.Second, 3 * time.Second}[EffectiveNPCRank(plan)-1]
	profile.Range = 3
	profile.DescriptorMask |= 1 << 1
	profile.ImpactEffectName = "spacetime_bite.ServerEventDef"
	return profile
}

func (e Snapshot) IsScaldronBlinkReady(abilityName string, at time.Time) bool {
	if abilityName == "ScaldronBasicBlink_Attack" {
		return !at.Before(e.scaldronBlinkMeleeReadyAt)
	}
	return !at.Before(e.scaldronBlinkTeleportReadyAt)
}

// The inherited melee template pays once after its first windup, including
// the extra leading blink animation when that gambit was selected.
func (e *Session) PayScaldronBlinkCooldown(plan AttackPlan, at time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[plan.SourceObjectID]
	if !isFound || actor.IsDefeated || !actor.IsActionStarted || actor.ActionGeneration != plan.ActionGeneration ||
		!actor.IsScaldronBlinkReady(plan.Profile.AbilityName, at) {
		return false
	}
	switch plan.Profile.AbilityName {
	case "ScaldronBasicBlink_Attack":
		actor.scaldronBlinkMeleeReadyAt = at.Add(plan.Profile.Cooldown)
	case "ScaldronBasicBlink_AttackBlink":
		actor.scaldronBlinkTeleportReadyAt = at.Add(plan.Profile.Cooldown)
	default:
		return false
	}
	e.npcs[plan.SourceObjectID] = actor
	return true
}
