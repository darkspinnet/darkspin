package npc

import (
	"strings"

	"github.com/darkspinnet/darkspin/server/game"
)

const CryosBasicFieryPassive = "CryosBasicPassiveModifier"

func HasCryosBasicFieryPassive(plan SpawnPlan) bool {
	graph := plan.NPCProfile.AIGraph
	if graph == nil || !graph.IsResolved {
		return nounSpecies(plan.NounName) == "cryosbasicfiery"
	}
	return graph.PassiveAbility != nil &&
		strings.EqualFold(strings.TrimSuffix(*graph.PassiveAbility, ".Ability"), CryosBasicFieryPassive)
}

func PlanCryosBasicFieryRetaliation(
	npc Snapshot, targetObjectID uint32, targetPosition game.Vec3,
) (AttackPlan, bool) {
	if npc.IsDefeated || npc.HitPoint <= 0 || targetObjectID == 0 || !HasCryosBasicFieryPassive(npc.Plan) {
		return AttackPlan{}, false
	}
	profile, isFound := ActionProfileForNoun(npc.Plan.NounName)
	if !isFound || profile.ModifierName != "CryosBasicFieryBurn" ||
		profile.ModifierDuration <= 0 || profile.ModifierTickDuration <= 0 ||
		profile.ModifierMaximumStack == 0 {
		return AttackPlan{}, false
	}
	profile.ModifierMaximumStack = uint32(3 * EffectivePassiveRank(npc.Plan))
	return AttackPlan{
		SourceObjectID:   npc.Plan.ObjectID,
		TargetObjectID:   targetObjectID,
		ActionGeneration: npc.ActionGeneration,
		SourcePosition:   npc.Plan.Position,
		TargetPosition:   targetPosition,
		Profile:          profile,
	}, true
}
