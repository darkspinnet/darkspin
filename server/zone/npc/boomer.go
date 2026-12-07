package npc

import (
	"strings"

	"github.com/darkspinnet/darkspin/server/game"
)

// SelectBoomerCharge applies the Boomer.Phase priority list before pursuit.
// Older plans without an authored graph use the same build-103 condition.
func (e *Session) SelectBoomerCharge(objectID uint32, distance float32, isChargeReady bool) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[objectID]
	if !isFound || actor.IsDefeated {
		return false
	}
	isChargeEligible, isAuthored := boomerChargeCondition(actor, distance)
	if !isAuthored {
		return isChargeReady && distance >= 2
	}
	isChargeSelected := isChargeReady && isChargeEligible
	actor.GraphState.CurrentGambitIndex = 1
	if isChargeSelected {
		actor.GraphState.CurrentGambitIndex = 0
	}
	e.npcs[objectID] = actor
	return isChargeSelected
}

func boomerChargeCondition(actor Snapshot, distance float32) (bool, bool) {
	graph := actor.Plan.NPCProfile.AIGraph
	if graph == nil || len(graph.Nodes) != 1 || graph.IsRandomizeCooldowns || graph.UseSecondaryStart != 0 {
		return false, false
	}
	node := graph.Nodes[0]
	if node.PhaseName == nil || !strings.EqualFold(*node.PhaseName, "Boomer.Phase") ||
		node.ConditionID != 0 || len(node.Outputs) != 0 {
		return false, false
	}
	context, err := actor.GraphState.Resolve(graph)
	if err != nil || context.Phase == nil || context.Phase.PhaseType != game.AIPhasePrioritizedList || len(context.Phase.Gambits) != 2 {
		return false, false
	}
	charge, smash := context.Phase.Gambits[0], context.Phase.Gambits[1]
	if charge.Ability == nil || *charge.Ability != "BoomerCharge" || charge.Condition == nil || *charge.Condition != "Distance" ||
		charge.IsRandomizeCooldown || len(charge.AbilityProps) != 0 ||
		smash.Ability == nil || *smash.Ability != "Smash" || smash.Condition != nil ||
		smash.IsRandomizeCooldown || len(smash.ConditionProps) != 0 || len(smash.AbilityProps) != 0 {
		return false, false
	}
	return additionalKitCondition(charge, actor.AdditionalKit, distance)
}
