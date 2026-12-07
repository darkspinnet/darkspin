package npc

import "time"

func (e Snapshot) GhostChargerPoseReadyAt() time.Time {
	return e.status.ghostChargerPoseReadyAt
}

// Build 103's cosmetic pose starts its own cooldown at activation.
func (e *Session) PayGhostChargerPoseCooldown(objectID uint32, actionGeneration uint64, at time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[objectID]
	if !isFound || actor.IsDefeated || !actor.IsActionStarted || actor.ActionGeneration != actionGeneration ||
		at.Before(actor.GhostChargerPoseReadyAt()) {
		return false
	}
	actor.status.ghostChargerPoseReadyAt = at.Add(NoctGhostChargerPoseProfile().Cooldown)
	e.npcs[objectID] = actor
	return true
}
