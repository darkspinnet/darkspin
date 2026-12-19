package npc

import (
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
)

// EntangleRecovery is build 103 chunk 497's post-hit animation wait.
const EntangleRecovery = 4 * time.Second

// MendingHealCondition reads the first gambit in VerdanthSpecialTwo.Phase.
// Older encounter snapshots can fall back to the installed phase values.
func (e Snapshot) MendingHealCondition() (float32, float32) {
	radius, healthFraction := float32(20), float32(0.5)
	context, err := e.GraphState.Resolve(e.Plan.NPCProfile.AIGraph)
	if err != nil || context.Phase == nil || context.Phase.PhaseType != game.AIPhasePrioritizedList || len(context.Phase.Gambits) == 0 {
		return radius, healthFraction
	}
	gambit := context.Phase.Gambits[0]
	if gambit.Condition == nil || *gambit.Condition != "LowAllyHealth" || gambit.Ability == nil || *gambit.Ability != "DirectHeal" {
		return radius, healthFraction
	}
	for _, property := range gambit.ConditionProps {
		if property.Runtime.Kind != "float" {
			continue
		}
		switch property.Name {
		case "Radius":
			if zonegeometry.IsFinitePositiveScalar(property.Runtime.Float) {
				radius = property.Runtime.Float
			}
		case "HealthPercent":
			if property.Runtime.Float > 0 && property.Runtime.Float < 100 {
				healthFraction = property.Runtime.Float / 100
			}
		}
	}
	return radius, healthFraction
}

func (e Snapshot) IsMendingHealReady(at time.Time) bool {
	return !at.Before(e.status.mendingHealReadyAt)
}

func (e Snapshot) IsMendingEntangleReady(at time.Time) bool {
	return !at.Before(e.status.mendingEntangleReadyAt)
}

func (e *Session) PayMendingCooldown(objectID uint32, actionGeneration uint64, profile ActionProfile, at time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[objectID]
	if !isFound || actor.IsDefeated || actor.ActionGeneration != actionGeneration {
		return
	}
	switch profile.AbilityName {
	case "DirectHeal":
		actor.status.mendingHealReadyAt = at.Add(profile.Cooldown)
	case "Entangle":
		actor.status.mendingEntangleReadyAt = at.Add(profile.Cooldown)
	default:
		return
	}
	e.npcs[objectID] = actor
}
