package companion

import "time"

func (e Actor) CombatSpeed(fallback float32) float32 {
	if isFinitePositive(e.MirroredAttributes.CombatSpeed) {
		return e.MirroredAttributes.CombatSpeed + e.auraSpeedBonus
	}
	if isFinitePositive(e.MovementSpeed) {
		return e.MovementSpeed + e.auraSpeedBonus
	}
	return fallback + e.auraSpeedBonus
}

func (e Actor) NonCombatSpeed(fallback float32) float32 {
	if isFinitePositive(e.MirroredAttributes.NonCombatSpeed) {
		return e.MirroredAttributes.NonCombatSpeed + e.auraSpeedBonus
	}
	if isFinitePositive(e.MovementSpeed) {
		return e.MovementSpeed + e.auraSpeedBonus
	}
	return fallback + e.auraSpeedBonus
}

// SetAuraSpeedBonus preserves the current walking path and retimes its remaining distance.
func (e *Session) SetAuraSpeedBonus(objectID uint32, at time.Time, bonus float32) (Actor, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.actors[objectID]
	if !isFound || actor.HitPoint <= 0 || actor.IsStationary {
		return Actor{}, false
	}
	if actor.auraSpeedBonus == bonus {
		return actor, true
	}
	actor = e.refreshMovementModifiersLocked(actor, at)
	previousSpeed := actor.NonCombatSpeed(CompatibilityMovementSpeed)
	if actor.PursuitObjectID != 0 {
		previousSpeed = actor.CombatSpeed(CompatibilityMovementSpeed)
	}
	previousBonus := actor.auraSpeedBonus
	actor.auraSpeedBonus = bonus
	if !at.Before(actor.SpawnMovementEndsAt) && (actor.IsFollowing || actor.PursuitObjectID != 0 && !actor.isForcedPursuit) {
		actor = e.rebaseMovementScaleLocked(actor, at, previousSpeed, previousSpeed-previousBonus+bonus)
	}
	e.actors[objectID] = actor
	return actor, true
}
