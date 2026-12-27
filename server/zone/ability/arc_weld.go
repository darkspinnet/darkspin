package ability

import (
	"errors"
	"fmt"
	"slices"
	"time"

	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
)

const (
	ArcWeldMaximumJumps           = 4
	campaignArcWeldDamageIncrease = float32(0.25)
	ArcWeldTimeBetweenChain       = 100 * time.Millisecond
)

var campaignArcWeldBeamEffectName = [...]string{
	"cyber_energy_arcweld_beam1.ServerEventDef",
	"cyber_energy_arcweld_beam2.ServerEventDef",
	"cyber_energy_arcweld_beam3.ServerEventDef",
	"cyber_energy_arcweld_beam4.ServerEventDef",
}

func PlanArcWeld(
	enemies *zonenpc.Session, sourceObjectID uint32, targetObjectID uint32,
	sourcePosition game.Vec3, sourceFootprint float32,
	creature game.GameplayCreature, definition sim.AbilityDefinition,
) (AreaPlan, error) {
	if enemies == nil || sourceObjectID == 0 || targetObjectID == 0 || creature.Noun == 0 ||
		definition.Name != "EnergySentinelActive" || definition.Kind != sim.AbilityKindMelee ||
		definition.Range <= 0 || definition.AnimationName == "" || definition.HitEffectName == "" ||
		definition.HitDelay < 0 || definition.ReleaseDelay < definition.HitDelay ||
		!isFinitePosition(sourcePosition) || invalidNumber(sourceFootprint) || sourceFootprint < 0 {
		return AreaPlan{}, errors.New("invalid Arc Weld ability")
	}
	projected, err := ProjectTiming(creature, definition)
	if err != nil {
		return AreaPlan{}, fmt.Errorf("arcWeldTiming: %w", err)
	}
	damage, err := ProjectDamage(
		creature, projected, projected.MinimumDamage, projected.MaximumDamage,
	)
	if err != nil {
		return AreaPlan{}, fmt.Errorf("arcWeldDamage: %w", err)
	}
	primary, isPrimaryFound := enemies.NPC(targetObjectID)
	admissionRange := creature.AbilityAdmissionRange(
		projected.Range, projected.DescriptorMask,
		projected.IsDescriptorFound,
	)
	if !isPrimaryFound || !IsHostileMeleeTarget(primary) {
		return AreaPlan{}, errors.New("Arc Weld target unavailable or out of range")
	}
	primaryFootprintRadius := primary.Plan.ActorFootprintRadius()
	if positionDistance(sourcePosition, primary.Plan.Position) >
		admissionRange+sourceFootprint+primaryFootprintRadius {
		return AreaPlan{}, errors.New("Arc Weld target unavailable or out of range")
	}
	return AreaPlan{
		SourceObjectID: sourceObjectID, AbilityID: util.HashID(projected.Name),
		Definition: projected, Damage: damage, Center: sourcePosition, Target: []zonenpc.Snapshot{primary},
	}, nil
}

// ArcWeldChain stores each victim's position at impact, before the 100 ms wait
// and fresh target search in build 103 TargetUtils (406).
type ArcWeldChain struct {
	victims []uint32
	origin  game.Vec3
}

func (e *ArcWeldChain) NextHit(enemies *zonenpc.Session, plan AreaPlan, creature game.GameplayCreature, index int) (AreaPlan, uint32, bool, error) {
	if index != len(e.victims) || index > ArcWeldMaximumJumps || len(plan.Target) != 1 {
		return AreaPlan{}, 0, false, nil
	}
	previous := plan.SourceObjectID
	var target zonenpc.Snapshot
	if index == 0 {
		primary, isFound := enemies.NPC(plan.Target[0].Plan.ObjectID)
		if !isFound || !IsHostileMeleeTarget(primary) {
			return AreaPlan{}, 0, false, nil
		}
		target = primary
	} else {
		previous = e.victims[index-1]
		var nearest float32
		for _, enemy := range enemies.LiveSnapshots() {
			id := enemy.Plan.ObjectID
			if enemy.Plan.NPCProfile.NounType != game.NounTypeCreature || id == plan.SourceObjectID ||
				slices.Contains(e.victims, id) || !IsHostileMeleeTarget(enemy) {
				continue
			}
			distance := positionDistance(e.origin, enemy.Plan.Position)
			if distance >= plan.Definition.ChainLightning.LeapRadius+enemy.Plan.SpatialRadius() {
				continue
			}
			if target.Plan.ObjectID == 0 || distance < nearest || distance == nearest && id < target.Plan.ObjectID {
				target, nearest = enemy, distance
			}
		}
		if target.Plan.ObjectID == 0 {
			return AreaPlan{}, 0, false, nil
		}
	}
	plan.Target = []zonenpc.Snapshot{target}
	if index > 0 {
		// Chunk 966 scales each jump's base range before TakeDamage adds
		// the flat Direct Attack Damage contribution.
		multiplier := 1 + campaignArcWeldDamageIncrease*float32(index)
		damage, err := ProjectDamage(creature, plan.Definition,
			plan.Definition.MinimumDamage*multiplier, plan.Definition.MaximumDamage*multiplier)
		if err != nil {
			return AreaPlan{}, 0, false, fmt.Errorf("arcWeldJump: %w", err)
		}
		plan.Damage = damage
	}
	return plan, previous, true, nil
}

func (e *ArcWeldChain) RecordHit(target zonenpc.Snapshot) {
	e.victims = append(e.victims, target.Plan.ObjectID)
	e.origin = target.Plan.Position
}

func ArcWeldBeamAsset(index int) uint32 {
	if index < 0 {
		return 0
	}
	index = min(index, len(campaignArcWeldBeamEffectName)-1)
	return util.HashID(campaignArcWeldBeamEffectName[index])
}
