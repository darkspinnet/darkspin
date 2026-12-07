package npc

import "time"

// NomadDragReadiness belongs to the actor across target and peer changes.
type NomadDragReadiness struct {
	ShieldAt time.Time
	MeteorAt time.Time
	TauntAt  time.Time
}

func (e Snapshot) NomadDragReadiness() NomadDragReadiness {
	return e.nomadDragReadiness
}

func (e *Session) PayNomadDragCooldown(objectID uint32, actionGeneration uint64, abilityName string, readyAt time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[objectID]
	if !isFound || actor.IsDefeated || !actor.IsActionStarted || actor.ActionGeneration != actionGeneration {
		return
	}
	switch abilityName {
	case "NomadDrag_SlowShield":
		actor.nomadDragReadiness.ShieldAt = readyAt
	case "NomadDrag_Meteor":
		actor.nomadDragReadiness.MeteorAt = readyAt
	case "NomadDrag_Taunt":
		actor.nomadDragReadiness.TauntAt = readyAt
	default:
		return
	}
	e.npcs[objectID] = actor
}
