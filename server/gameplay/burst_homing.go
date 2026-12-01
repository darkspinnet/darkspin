package gameplay

import (
	"context"
	"fmt"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
)

// Called with the registry held. Native homing presentation and authoritative
// collision follow the same moving target, retaining each traveled segment.
func (e heroBurstStep) produceHomingImpactLocked(peerSession gameplayPeerSession) ([][]byte, error) {
	schedule := e.schedule
	e.deadline = max(e.deadline, schedule.run.Now())
	now := schedule.runtime.now()
	if minimum := schedule.startedAt.Add(e.deadline); now.Before(minimum) {
		now = minimum
	}
	enemies := schedule.runtime.registry.abilityTargetsLocked(schedule.runtime, peerSession,
		schedule.definition, schedule.packet.SourceTime+uint64(e.deadline.Milliseconds()))
	aim := sim.Position{}
	target, isTargetFound := enemies.NPC(schedule.targetObjectID)
	isTargetValid := isTargetFound && zoneability.IsHostileTarget(target)
	if isTargetValid {
		geometry, isFallback, geometryErr := abilityTargetProjectileGeometryLocked(schedule.runtime, peerSession, target)
		if geometryErr != nil {
			schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("burstHomingAim: %w", geometryErr)
		}
		if isFallback && geometry.TargetMinimum == geometry.TargetMaximum {
			isTargetValid = false
		} else {
			aim = sim.Position(campaignProjectileAimPosition(target.Plan.Position, target.Plan.NPCProfile.FootprintRadius, geometry))
		}
	}
	snapshot, segments, err := schedule.run.SampleHomingShot(e.index, now, aim, isTargetValid)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("burstHomingSample: %w", err)
	}
	if !snapshot.IsActive {
		schedule.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	flight := schedule.homingFlights[e.index]
	if flight == nil {
		position, direction := snapshot.Position, snapshot.Direction
		if len(segments) > 0 {
			position, direction = segments[0].Position, segments[0].Direction
		}
		flight, err = sim.NewProjectileFlight(sim.ProjectileFlightInput{
			Position: position, Direction: direction,
			HalfExtent: schedule.runtime.program.ProjectileHalfExtent,
			Speed:      schedule.definition.Speed, MaximumDistance: schedule.definition.Distance,
		})
		if err != nil {
			schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("burstHomingFlight: %w", err)
		}
		schedule.homingFlights[e.index] = flight
	}
	targets := make([]sim.ProjectileCollisionTarget, 0)
	for _, candidate := range enemies.LiveSnapshots() {
		if !zoneability.IsHostileTarget(candidate) {
			continue
		}
		geometry, isFallback, geometryErr := abilityTargetProjectileGeometryLocked(schedule.runtime, peerSession, candidate)
		if geometryErr != nil {
			schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("burstHomingGeometry[%d]: %w", candidate.Plan.ObjectID, geometryErr)
		}
		if isFallback && geometry.TargetMinimum == geometry.TargetMaximum {
			continue
		}
		targets = append(targets, sim.ProjectileCollisionTarget{
			ObjectID: candidate.Plan.ObjectID, Position: sim.Position(candidate.Plan.Position),
			Minimum: geometry.TargetMinimum, Maximum: geometry.TargetMaximum,
		})
	}
	if peerSession.zone != nil {
		segments = clipProjectileObstacles(peerSession.zone.Navigation(), segments)
	}
	result, err := flight.AdvanceMotion(now.Sub(schedule.startedAt)-schedule.definition.HitDelays[e.index],
		segments, snapshot.RemainingDistance <= 0, targets)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("burstHomingCollision: %w", err)
	}
	if !result.IsResolved {
		schedule.runtime.registry.mutex.Unlock()
		e.deadline += abilityraknet.ProjectileCollisionTick
		err = scheduleNPCProducer(schedule.runtime.registry, schedule.packet,
			abilityraknet.ProjectileCollisionTick, e.produceImpact)
		if err != nil {
			return nil, fmt.Errorf("burstHomingResume: %w", err)
		}
		return nil, nil
	}
	delete(schedule.homingFlights, e.index)
	if result.TargetObjectID == 0 {
		packets, resolveErr := schedule.run.ResolveCollision(context.Background(), e.index,
			e.deadline, false, false, 0, schedule.plan.Damage.Maximum, false,
			result.Position, snapshot.Direction)
		schedule.runtime.registry.mutex.Unlock()
		if resolveErr != nil {
			return nil, fmt.Errorf("burstHomingExpire: %w", resolveErr)
		}
		return packets, nil
	}
	liveNPC, isFound := enemies.NPC(result.TargetObjectID)
	if !isFound {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("burstHomingTarget: missing %d", result.TargetObjectID)
	}
	err = schedule.run.SetShotImpactTarget(e.index, result.TargetObjectID, result.Position)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("burstHomingBinding: %w", err)
	}
	random, err := schedule.runtime.registry.abilityRandomLocked(peerSession)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("burstHomingRandom: %w", err)
	}
	plan := schedule.plan
	plan.TargetObjectID = result.TargetObjectID
	plan.SourcePosition = schedule.shotSourcePositions[e.index]
	e.schedule.targetObjectID = result.TargetObjectID
	return e.finishTargetedImpactLocked(peerSession, enemies, plan, liveNPC, random,
		sim.ProjectileBoxCollision{Position: result.Position, TravelDistance: result.Distance, IsDirectHit: true},
		game.Vec3(result.Position).Sub(game.Vec3(snapshot.Direction)), raknet.Vector3(result.Position))
}
