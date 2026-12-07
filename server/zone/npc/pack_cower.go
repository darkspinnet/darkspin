package npc

import "time"

const packCowerCooldown = 24 * time.Second

func (e Snapshot) CanPackCower(at time.Time) bool {
	return !at.Before(e.status.packCowerReadyAt)
}

func (e *Session) TryBeginPackCower(objectID uint32, actionGeneration uint64, at time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[objectID]
	if !isFound || actor.IsDefeated || actor.ActionGeneration != actionGeneration || !actor.CanPackCower(at) {
		return false
	}
	actor.status.packCowerReadyAt = at.Add(packCowerCooldown)
	e.npcs[objectID] = actor
	return true
}

func (e *Session) RollbackPackCower(objectID uint32, at time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[objectID]
	if !isFound || !actor.status.packCowerReadyAt.Equal(at.Add(packCowerCooldown)) {
		return
	}
	actor.status.packCowerReadyAt = time.Time{}
	e.npcs[objectID] = actor
}
