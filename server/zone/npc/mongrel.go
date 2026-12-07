package npc

import "time"

func (e Snapshot) IsMongrelDistractionReady(at time.Time) bool {
	return !at.Before(e.status.mongrelDistractionReadyAt)
}

func (e *Session) PayMongrelDistraction(objectID uint32, actionGeneration uint64, at time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[objectID]
	if !isFound || actor.IsDefeated || !actor.IsActionStarted ||
		actor.ActionGeneration != actionGeneration || !actor.IsMongrelDistractionReady(at) {
		return false
	}
	actor.status.mongrelDistractionReadyAt = at.Add(8 * time.Second)
	e.npcs[objectID] = actor
	return true
}
