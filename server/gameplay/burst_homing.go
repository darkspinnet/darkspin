package gameplay

import (
	"context"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
)

// Build 103 chunk 243 uses the projectile template's first contact even
// when the cursor provided the direction without selecting a victim.
func (e heroBurstStep) produceSweptImpactLocked(peerSession gameplayPeerSession) ([][]byte, error) {
	schedule := e.schedule
	e.deadline = max(e.deadline, schedule.run.Now())
	now := schedule.runtime.now()
	if minimum := schedule.startedAt.Add(e.deadline); now.Before(minimum) {
		now = minimum
	}
	enemies := schedule.runtime.registry.abilityTargetsLocked(schedule.runtime, peerSession,
		schedule.definition, schedule.packet.SourceTime+uint64(e.deadline.Milliseconds()))
	var snapshot abilityraknet.ProjectileSnapshot
	var segments []sim.ProjectileMotionSegment
	var targetObjectID uint32
	var aim sim.Position
	var err error
	if schedule.definition.IsHoming {
		motion := schedule.run.HomingShotSnapshot(e.index, now)
		if !motion.IsActive {
			schedule.runtime.registry.mutex.Unlock()
			return nil, nil
		}
		if !motion.IsGravityDeflected {
			targetObjectID, aim, err = e.homingShotAim(peerSession, enemies, motion, now)
			if err != nil {
				schedule.runtime.registry.mutex.Unlock()
				return nil, fmt.Errorf("burstHomingAim: %w", err)
			}
		}
	}
	snapshot, segments, err = schedule.run.SampleSweptShot(e.index, now, aim, targetObjectID != 0)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("burstSample: %w", err)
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
			Volume: schedule.runtime.program.ProjectileDefinition(schedule.definition.ProjectileNoun, 0).CreatureVolumeFor(false),
			Speed:  schedule.definition.Speed, MaximumDistance: schedule.definition.Distance,
		})
		if err != nil {
			schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("burstHomingFlight: %w", err)
		}
		schedule.homingFlights[e.index] = flight
	}
	targets := make([]sim.ProjectileCollisionTarget, 0)
	arena, isArena := enemies.(*arenaAbilityTargets)
	var ghostIDs []uint32
	volume := schedule.runtime.program.ProjectileDefinition(schedule.definition.ProjectileNoun, 0).OtherVolume
	for _, candidate := range flightCandidates(enemies, snapshot, segments, volume) {
		if !zoneability.IsHostileTarget(candidate) || candidate.IsIntangibleAt(now) ||
			!schedule.definition.IsHoming && candidate.Plan.IsFixture {
			continue
		}
		if isArena {
			if arena.isIntangible(candidate.Plan.ObjectID, now) {
				continue
			}
			if arena.isGhostFormTarget(candidate.Plan.ObjectID) {
				ghostIDs = append(ghostIDs, candidate.Plan.ObjectID)
			}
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
	mesh := schedule.runtime.registry.abilityNavigationLocked(peerSession)
	segments, err = clipProjectileObstacles(mesh, segments, volume)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("burstHomingObstacles: %w", err)
	}
	result, ghostPackets, err := schedule.ghostContacts[e.index].advance(flight, now.Sub(schedule.startedAt)-schedule.definition.HitDelays[e.index],
		segments, snapshot.RemainingDistance <= 0, targets, ghostIDs)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("burstHomingCollision: %w", err)
	}
	for _, objectID := range schedule.ghostContacts[e.index].newContactIDs {
		ghostPackets = append(ghostPackets, arena.ghostSpeedPacketsLocked(objectID)...)
	}
	if !result.IsResolved {
		packets := ghostPackets
		if schedule.definition.Name == "SoulRavagerSupport" {
			homingPacket, homingErr := schedule.run.SetDeferredHomingShotTarget(e.index, targetObjectID, aim)
			if homingErr != nil {
				schedule.runtime.registry.mutex.Unlock()
				return nil, fmt.Errorf("burstHomingReflect: %w", homingErr)
			}
			if homingPacket != nil {
				packets = append(packets, homingPacket)
			}
		}
		schedule.runtime.registry.mutex.Unlock()
		e.deadline += abilityraknet.ProjectileCollisionTick
		err = scheduleNPCProducer(schedule.runtime.registry, schedule.packet,
			abilityraknet.ProjectileCollisionTick, e.produceImpact)
		if err != nil {
			return nil, fmt.Errorf("burstHomingResume: %w", err)
		}
		return packets, nil
	}
	// A collision poll must not launch the next shot before its aim is prepared.
	if !schedule.definition.IsHoming {
		if next := e.index + 1; next < len(schedule.definition.HitDelays) && !schedule.run.IsShotLaunched(next) {
			e.deadline = min(e.deadline, schedule.definition.HitDelays[next]-time.Nanosecond)
		}
		if schedule.run.Now() < schedule.definition.ReleaseDelay {
			e.deadline = min(e.deadline, schedule.definition.ReleaseDelay-time.Nanosecond)
		}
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
		return append(ghostPackets, packets...), nil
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
	if !schedule.definition.IsHoming {
		plan.SourcePosition = schedule.sourcePosition
	}
	packets, err := e.finishTargetedImpactLocked(peerSession, enemies, plan, liveNPC, random,
		sim.ProjectileBoxCollision{Position: result.Position, TravelDistance: result.Distance, IsDirectHit: true},
		game.Vec3(result.Position).Sub(game.Vec3(snapshot.Direction)), raknet.Vector3(result.Position))
	if err != nil {
		return nil, fmt.Errorf("burstSweepHit: %w", err)
	}
	return append(ghostPackets, packets...), nil
}

func (e heroBurstStep) homingShotAim(member gameplayPeerSession, enemies zoneability.TargetReader,
	motion abilityraknet.ProjectileSnapshot, now time.Time,
) (uint32, sim.Position, error) {
	schedule := e.schedule
	if schedule.definition.Name == "SoulRavagerSupport" {
		target := findHeroHomingTarget(member, enemies, schedule.sourceObjectID, motion, now)
		aim, err := heroHomingAim(schedule.runtime, member, target)
		if err != nil {
			return 0, sim.Position{}, fmt.Errorf("burstDefaultHomingAim: %w", err)
		}
		return target.Plan.ObjectID, aim, nil
	}
	target, isFound := enemies.NPC(schedule.targetObjectID)
	if !isFound || !zoneability.IsHostileTarget(target) {
		return 0, sim.Position{}, nil
	}
	geometry, isFallback, err := abilityTargetProjectileGeometryLocked(schedule.runtime, member, target)
	if err != nil {
		return 0, sim.Position{}, fmt.Errorf("burstHomingGeometry: %w", err)
	}
	if isFallback && geometry.TargetMinimum == geometry.TargetMaximum {
		return 0, sim.Position{}, nil
	}
	aim := campaignProjectileAimPosition(target.Plan.Position, target.Plan.NPCProfile.FootprintRadius, geometry)
	return target.Plan.ObjectID, sim.Position(aim), nil
}
