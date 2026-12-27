package npc

import "time"

// PayElectronBursterCooldown covers both a lightning cast and its close-range fizzle.
func (e *Session) PayElectronBursterCooldown(objectID uint32, generation uint64, at time.Time, cooldown time.Duration) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[objectID]
	if !isFound || actor.IsDefeated || !actor.IsActionStarted ||
		actor.ActionGeneration != generation || at.Before(actor.ElectronBursterReadyAt) {
		return false
	}
	actor.ElectronBursterReadyAt = at.Add(cooldown)
	e.npcs[objectID] = actor
	return true
}
