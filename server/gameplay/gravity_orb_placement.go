package gameplay

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/zone"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// Build-103 summon chunks 408 and 42 capture the caster's origin before
// waiting. They query and place around the current target positions at birth.
func (e campaignNPCGravityOrbSchedule) planSummonedOrbsLocked(member gameplayPeerSession, casterPosition game.Vec3) ([]zonenpc.SpawnPlan, uint32, error) {
	targets, targetObjectID, err := e.summonedOrbTargetsLocked(&member)
	if err != nil {
		return nil, 0, fmt.Errorf("orbTargets: %w", err)
	}
	var ownedObjects []zonenpc.GravityOrbOccupant
	for _, actor := range member.zone.NPCs().LiveSnapshots() {
		if actor.Plan.OwnerObjectID == e.sourceID && actor.IsPublished {
			ownedObjects = append(ownedObjects, zonenpc.GravityOrbOccupant{
				Position: actor.Plan.Position, SpatialRadius: actor.Plan.SpatialRadius(),
			})
		}
	}
	positions, err := zonenpc.PlanGravityOrbPositions(member.zone.Navigation(), member.zone.NPCRandom(), zonenpc.GravityOrbPlacement{
		SourcePosition: e.run.sourcePosition, CasterPosition: casterPosition, Targets: targets, OwnedObjects: ownedObjects,
		FootprintRadius: e.run.orbPlan.NPCProfile.FootprintRadius,
		SpatialRadius:   e.run.orbPlan.SpatialRadius(), Profile: e.run.profile,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("orbCandidates: %w", err)
	}
	if len(positions) == 0 {
		return nil, 0, nil
	}
	var nextObjectID uint32
	if len(positions) > 1 {
		nextObjectID, err = member.zone.ReserveObjectIDs(uint32(len(positions) - 1))
		if err != nil {
			return nil, 0, fmt.Errorf("orbReserve: %w", err)
		}
	}
	plans := make([]zonenpc.SpawnPlan, 0, len(positions))
	for index, position := range positions {
		plan := e.run.orbPlan
		plan.ObjectID = e.run.firstOrbID
		if index > 0 {
			plan.ObjectID = nextObjectID + uint32(index-1)
		}
		plan.Position = position
		plans = append(plans, plan)
	}
	return plans, targetObjectID, nil
}

func (e campaignNPCGravityOrbSchedule) summonedOrbTargetsLocked(member *gameplayPeerSession) ([]zonenpc.GravityOrbTarget, uint32, error) {
	targetObjectID := uint32(0)
	now := e.runtime.now()
	var targets []zonenpc.GravityOrbTarget
	heroes := liveOrbHeroes(member.zone)
	primary, isPrimaryFound := member.campaignNPCTarget(e.generation, e.run.targetObjectID)
	for _, hero := range heroes {
		if hero.ObjectID == e.run.targetObjectID {
			primary, isPrimaryFound = hero, true
			break
		}
	}
	if isPrimaryFound && !e.runtime.isNPCTargetIntangibleLocked(member, primary, now) {
		target, err := e.runtime.registry.sampleNPCTargetLocked(member.zone, primary, now)
		if err != nil {
			return nil, 0, fmt.Errorf("orbPrimaryPose: %w", err)
		}
		targetObjectID = target.ObjectID
		targets = append(targets, zonenpc.GravityOrbTarget{Position: target.Position, FootprintRadius: target.ActorFootprintRadius})
	}
	for _, candidate := range heroes {
		if candidate.ObjectID == e.run.targetObjectID {
			continue
		}
		target, err := e.runtime.registry.sampleNPCTargetLocked(member.zone, candidate, now)
		if err != nil {
			return nil, 0, fmt.Errorf("orbNearbyPose: %w", err)
		}
		searchRadius := e.run.profile.MaximumTargetDistance + member.zone.NPCTargetSpatialRadius(target)
		if !zonegeometry.ContainsSphereStrict(target.Position, e.run.sourcePosition, searchRadius) {
			continue
		}
		if targetObjectID == 0 {
			targetObjectID = target.ObjectID
		}
		targets = append(targets, zonenpc.GravityOrbTarget{Position: target.Position, FootprintRadius: target.ActorFootprintRadius})
	}
	return targets, targetObjectID, nil
}

func liveOrbHeroes(world *zone.Zone) []zone.NPCTarget {
	var targets []zone.NPCTarget
	for _, member := range world.Snapshot().Members {
		if !member.IsConnected {
			continue
		}
		actor, isFound := world.Hero().Snapshot(member.UserID, member.PeerGeneration)
		if !isFound || actor.HitPoint <= 0 || actor.ObjectID == 0 {
			continue
		}
		targets = append(targets, zone.NPCTarget{
			ActorFootprintRadius: world.CreatureActorFootprintRadius(actor.UserID, actor.PeerGeneration, actor.CreatureIndex),
			UserID:               actor.UserID, PeerGeneration: actor.PeerGeneration,
			ObjectID: actor.ObjectID, Position: actor.Position, LinearVelocity: actor.LinearVelocity,
			FootprintRadius: actor.FootprintRadius, HitPoint: actor.HitPoint, IsHero: true,
		})
	}
	slices.SortFunc(targets, func(first, second zone.NPCTarget) int {
		return cmp.Compare(first.ObjectID, second.ObjectID)
	})
	return targets
}
