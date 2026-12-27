package ability

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

type ChainLightningHopRequest struct {
	Random           *sim.SimulatorRandom
	Plan             BasicPlan
	Creature         game.GameplayCreature
	PreviousPosition game.Vec3
	VisitedObjectIDs []uint32
	HopIndex         uint32
}

// Build 103 TargetUtils chunk 406 rotates the creature list before checking hostility and prior hits.
func PlanChainLightningHop(
	enemies TargetReader, req ChainLightningHopRequest,
) (BasicPlan, zonenpc.Snapshot, bool, error) {
	plan := req.Plan
	chain := plan.Definition.ChainLightning
	if enemies == nil || chain.MaximumHopCount == 0 ||
		req.HopIndex == 0 || req.HopIndex > chain.MaximumHopCount {
		return BasicPlan{}, zonenpc.Snapshot{}, false, nil
	}
	var target zonenpc.Snapshot
	isFound := false
	var nearestDistance float32
	var candidates []zonenpc.Snapshot
	for _, enemy := range enemies.LiveSnapshots() {
		if enemy.Plan.NPCProfile.NounType == game.NounTypeCreature &&
			positionDistance(req.PreviousPosition, enemy.Plan.Position) < chain.LeapRadius+enemy.Plan.SpatialRadius() {
			candidates = append(candidates, enemy)
		}
	}
	start := 0
	if chain.IsRandomStart && len(candidates) > 1 {
		// Lua adds the one-based draw to the one-based iterator and wraps.
		draw, err := sim.ScriptRandom(req.Random, 1, float64(len(candidates)))
		if err != nil {
			return BasicPlan{}, zonenpc.Snapshot{}, false, fmt.Errorf("chainStart: %w", err)
		}
		start = int(draw)
	}
	for index := range candidates {
		enemy := candidates[(start+index)%len(candidates)]
		if !IsHostileMeleeTarget(enemy) || enemy.Plan.ObjectID == plan.SourceObjectID {
			continue
		}
		isVisited := false
		for _, objectID := range req.VisitedObjectIDs {
			if objectID == enemy.Plan.ObjectID {
				isVisited = true
				break
			}
		}
		if isVisited {
			continue
		}
		distance := positionDistance(req.PreviousPosition, enemy.Plan.Position)
		if isFound && distance > nearestDistance ||
			(isFound && distance == nearestDistance && enemy.Plan.ObjectID > target.Plan.ObjectID) {
			continue
		}
		target = enemy
		nearestDistance = distance
		isFound = true
		if chain.IsRandomStart {
			break
		}
	}
	if !isFound {
		return BasicPlan{}, zonenpc.Snapshot{}, false, nil
	}
	// OnChainHit scales the authored interval, then supplies the unchanged
	// coefficient to TakeDamage. Project after scaling so additive attack bonuses
	// and the final integer rounding retain their authored order.
	multiplier := 1 + chain.DamageIncrease*float32(req.HopIndex)
	damage, err := ProjectDamage(req.Creature, plan.Definition,
		plan.Definition.MinimumDamage*multiplier,
		plan.Definition.MaximumDamage*multiplier)
	if err != nil {
		return BasicPlan{}, zonenpc.Snapshot{}, false, fmt.Errorf("chainDamage: %w", err)
	}
	plan.Damage = damage
	plan.TargetObjectID = target.Plan.ObjectID
	return plan, target, true, nil
}
