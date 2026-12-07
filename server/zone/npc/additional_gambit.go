package npc

import (
	"strings"

	"github.com/darkspinnet/darkspin/server/game"
)

// These build-103 phases have one node, no transitions, and an implemented
// cast for every authored gambit. Leave other graphs with their current owner.
func additionalKitGambit(actor Snapshot, base ActionProfile, timestamp uint64, distance float32) (ActionProfile, int32, bool) {
	graph := actor.Plan.NPCProfile.AIGraph
	if graph == nil || len(graph.Nodes) != 1 || graph.IsRandomizeCooldowns || graph.UseSecondaryStart != 0 {
		return ActionProfile{}, -1, false
	}
	node := graph.Nodes[0]
	if node.PhaseName == nil || node.ConditionID != 0 || len(node.Outputs) != 0 {
		return ActionProfile{}, -1, false
	}
	phaseName := strings.ToLower(*node.PhaseName)
	switch phaseName {
	case "babymortar.phase", "creaturex.phase", "stagnant.phase", "verdanthspecialone.phase":
	default:
		return ActionProfile{}, -1, false
	}
	context, err := actor.GraphState.Resolve(graph)
	if err != nil || context.Phase == nil || context.Phase.PhaseType != game.AIPhasePrioritizedList || len(context.Phase.Gambits) == 0 {
		return ActionProfile{}, -1, false
	}
	var selected ActionProfile
	selectedIndex := int32(-1)
	for index, gambit := range context.Phase.Gambits {
		if gambit.Ability == nil || gambit.IsRandomizeCooldown || !areAdditionalKitAbilityPropsKnown(gambit) {
			return ActionProfile{}, -1, false
		}
		isConditionMet, isConditionKnown := additionalKitCondition(gambit, actor.AdditionalKit, distance)
		profile, isEligible, isAbilityKnown := additionalKitGambitProfile(actor.Plan, base, *gambit.Ability, distance)
		if !isConditionKnown || !isAbilityKnown {
			return ActionProfile{}, -1, false
		}
		if selectedIndex >= 0 || !isConditionMet || !isEligible {
			continue
		}
		slot := additionalKitCooldownSlot(profile.AbilityName)
		if profile.AbilityName == "Flee" || timestamp >= actor.AdditionalKit.ReadyTimestamps[slot] {
			selected, selectedIndex = profile, int32(index)
		}
	}
	return selected, selectedIndex, true
}

func areAdditionalKitAbilityPropsKnown(gambit game.CampaignAIGambit) bool {
	if len(gambit.AbilityProps) == 0 {
		return true
	}
	if *gambit.Ability != "PoisonSpit" || len(gambit.AbilityProps) != 1 {
		return false
	}
	property := gambit.AbilityProps[0]
	return property.Name == "DefinitionID" && property.Runtime.Kind == "uint32" && property.Runtime.Unsigned == 0
}

func additionalKitCondition(gambit game.CampaignAIGambit, state AdditionalKitState, distance float32) (isMet bool, isKnown bool) {
	if gambit.Condition == nil || *gambit.Condition == "" {
		return true, len(gambit.ConditionProps) == 0
	}
	switch *gambit.Condition {
	case "AllyDied":
		return state.IsAllyDeathPending, len(gambit.ConditionProps) == 0
	case "Distance":
		// Condition_Distance registers these defaults and uses inclusive bounds.
		limit := float32(10)
		isGreaterThan := false
		for _, property := range gambit.ConditionProps {
			switch {
			case property.Name == "Distance" && property.Runtime.Kind == "float":
				limit = property.Runtime.Float
			case property.Name == "GreaterThan" && property.Runtime.Kind == "bool":
				isGreaterThan = property.Runtime.IsTrue
			default:
				return false, false
			}
		}
		if isGreaterThan {
			return distance >= limit, true
		}
		return distance <= limit, true
	default:
		return false, false
	}
}

func additionalKitGambitProfile(plan SpawnPlan, base ActionProfile, abilityName string, distance float32) (ActionProfile, bool, bool) {
	if abilityName == base.AbilityName {
		isEligible := abilityName != "StagnantNovaAbove" || distance <= base.Range
		return base, isEligible, true
	}
	switch abilityName {
	case "Bite":
		return biteProfile(5.5, 5.5), true, base.AbilityName == "BabyToss"
	case "Burrow":
		return additionalKitBurrowProfile(base, plan), distance > 8, base.AbilityName == "StagnantNovaAbove" || base.AbilityName == "SlowNova"
	case "Flee":
		isKnown := base.AbilityName == "InstantNova"
		base.AbilityName, base.Range = "Flee", 55
		return base, true, isKnown
	case "PoisonSpit":
		return additionalKitPoisonSpitProfile(), true, base.AbilityName == "SlowNova"
	default:
		return ActionProfile{}, false, false
	}
}
