package gameplay

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

type campaignNashiraFiendPosition struct {
	runtime          campaignNPCActionRuntime
	packet           raknet.Packet
	sessionKey       string
	generation       uint64
	objectID         uint32
	actionGeneration uint64
	targetObjectID   uint32
	timestamp        uint64
	advancedAt       time.Time
	destination      game.Vec3
	waypoint         game.Vec3
	attempt          uint8
	isMoving         bool
	isMovementPaused bool
}

func (e campaignNPCActionRuntime) produceNashiraFiendPosition(
	packet raknet.Packet, sessionKey string, generation uint64,
	source zonenpc.Snapshot, timestamp uint64,
) ([][]byte, bool, error) {
	now := e.now()
	position := campaignNashiraFiendPosition{
		runtime: e, packet: packet, sessionKey: sessionKey, generation: generation,
		objectID: source.Plan.ObjectID, actionGeneration: source.ActionGeneration,
		timestamp: timestamp, advancedAt: now,
	}
	e.registry.mutex.Lock()
	member, isFound := e.registry.sessions[sessionKey]
	if !isFound || !member.isCampaignNPCActionActiveAt(generation, position.objectID, now) ||
		!member.isCampaignNPCSourceGenerationActive(generation, position.objectID, position.actionGeneration) {
		e.registry.mutex.Unlock()
		return nil, false, nil
	}
	owner, isOwnerFound := member.zone.NPCs().LiveNPC(source.NashiraFiendOwnerObjectID)
	target, isTargetFound := member.campaignNPCTarget(generation, owner.TargetObjectID)
	if !isOwnerFound || !isTargetFound || target.HitPoint <= 0 ||
		source.Plan.Position.Sub(target.Position).Length() > 60 {
		e.registry.mutex.Unlock()
		return nil, false, nil
	}
	position.targetObjectID = target.ObjectID
	clearance := source.Plan.ActorFootprintRadius() + owner.Plan.ActorFootprintRadius()
	if nashiraFiendSegmentOffset(source.Plan.Position, owner.Plan.Position, target.Position).Length() >= clearance {
		e.registry.mutex.Unlock()
		return nil, false, nil
	}
	var packets [][]byte
	var err error
	if member.zone.NPCs().RootRemaining(position.objectID, now) == 0 {
		packets, err = position.planLeg(&member, source, owner.Plan.Position, target.Position, clearance+1)
	}
	e.registry.mutex.Unlock()
	if err != nil {
		e.releaseActionGeneration(sessionKey, generation, position.objectID, position.actionGeneration)
		return nil, true, fmt.Errorf("fiendPositionPlan: %w", err)
	}
	err = position.schedule()
	if err != nil {
		e.releaseActionGeneration(sessionKey, generation, position.objectID, position.actionGeneration)
		return nil, true, fmt.Errorf("fiendPositionStart: %w", err)
	}
	return packets, true, nil
}

func (e campaignNashiraFiendPosition) advance() ([][]byte, error) {
	now := e.runtime.now()
	e.runtime.registry.mutex.Lock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !isFound || !member.isCampaignNPCSourceGenerationActive(e.generation, e.objectID, e.actionGeneration) {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	npcSession := member.zone.NPCs()
	source, isSourceFound := npcSession.LiveNPC(e.objectID)
	if !isSourceFound {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	owner, isOwnerFound := npcSession.LiveNPC(source.NashiraFiendOwnerObjectID)
	target, isTargetFound := member.campaignNPCTarget(e.generation, e.targetObjectID)
	clearance := float32(0)
	if isOwnerFound {
		clearance = source.Plan.ActorFootprintRadius() + owner.Plan.ActorFootprintRadius() + 1
	}
	isComplete := !isOwnerFound || !isTargetFound || target.HitPoint <= 0 ||
		nashiraFiendSegmentOffset(source.Plan.Position, owner.Plan.Position, target.Position).Length() > clearance
	speed := source.Plan.NPCProfile.BaseCombatSpeed
	if speed <= 0 {
		speed = source.Plan.ActionProfile.MovementSpeed
	}
	speed *= max(float32(0), 1+zonenpc.EffectiveMovementSpeedBuffAt(source.Plan, now))
	speed *= npcSession.SlowMovementScale(e.objectID, now)
	isMovementDisabled := speed <= 0 || npcSession.RootRemaining(e.objectID, now) > 0 ||
		!member.isCampaignNPCActionActiveAt(e.generation, e.objectID, now)
	if !isComplete && isMovementDisabled {
		e.runtime.registry.mutex.Unlock()
		return e.pause(source, now)
	}
	var packets [][]byte
	wasMoving := e.isMoving
	if !isComplete && e.isMoving {
		elapsed := now.Sub(e.advancedAt)
		if elapsed > 0 {
			step, err := npcSession.AdvancePursuit(member.zone.Navigation(), e.objectID,
				e.destination, 0.25, speed, source.NavigationRadius(), elapsed)
			if err != nil {
				e.runtime.registry.mutex.Unlock()
				return e.fail("fiendPositionAdvance", err)
			}
			source.Plan.Position = step.Position
			isComplete = nashiraFiendSegmentOffset(step.Position, owner.Plan.Position, target.Position).Length() > clearance
			e.isMoving = !step.IsBlocked && !step.IsInRange &&
				nashiraFiendSegmentOffset(e.destination, owner.Plan.Position, target.Position).Length() >= clearance
			waypoint := e.destination
			if step.IsWaypointKnown {
				waypoint = step.Waypoint
			}
			if e.isMoving && !isComplete && (e.isMovementPaused || waypoint != e.waypoint) {
				packets, err = npcraknet.PursuitWaypoint(e.objectID, waypoint)
				if err != nil {
					e.runtime.registry.mutex.Unlock()
					return e.fail("fiendPositionWaypoint", err)
				}
				e.waypoint = waypoint
			}
			e.isMovementPaused = false
		}
	}
	e.advancedAt = now
	if !isComplete && !e.isMoving {
		moves, err := e.planLeg(&member, source, owner.Plan.Position, target.Position, clearance)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return e.fail("fiendPositionLeg", err)
		}
		packets = append(packets, moves...)
	}
	if isComplete || (wasMoving && !e.isMoving) {
		latest, isLatestFound := npcSession.LiveNPC(e.objectID)
		if isLatestFound {
			stops, err := npcraknet.StopAtPose(e.objectID, latest.Plan.Position, latest.Facing)
			if err != nil {
				e.runtime.registry.mutex.Unlock()
				return e.fail("fiendPositionStop", err)
			}
			packets = append(packets, stops...)
		}
	}
	e.runtime.registry.mutex.Unlock()
	if isComplete {
		shots, err := e.runtime.produceZelemShot(e.packet, e.sessionKey, e.generation, e.objectID, e.timestamp)
		if err != nil {
			return e.fail("fiendPositionResume", err)
		}
		return append(packets, shots...), nil
	}
	err := e.schedule()
	if err != nil {
		return e.fail("fiendPositionNext", err)
	}
	return packets, nil
}

func (e campaignNashiraFiendPosition) pause(source zonenpc.Snapshot, now time.Time) ([][]byte, error) {
	var packets [][]byte
	if e.isMoving && !e.isMovementPaused {
		stops, err := npcraknet.MovementPause(e.objectID, source.Plan.Position, source.Facing)
		if err != nil {
			return e.fail("fiendPositionPause", err)
		}
		packets = stops
		e.isMovementPaused = true
	}
	e.advancedAt = now
	err := e.schedule()
	if err != nil {
		return e.fail("fiendPositionWait", err)
	}
	return packets, nil
}

func (e *campaignNashiraFiendPosition) planLeg(member *gameplayPeerSession, source zonenpc.Snapshot,
	ownerPosition game.Vec3, targetPosition game.Vec3, clearance float32,
) ([][]byte, error) {
	var offset game.Vec3
	isRandom := e.attempt >= 2
	switch e.attempt {
	case 0:
		offset = nashiraFiendSegmentOffset(source.Plan.Position, ownerPosition, targetPosition)
		e.attempt++
	case 1:
		offset = source.Plan.Position.Sub(ownerPosition)
		e.attempt++
	default:
		// Stock RandomPosition ignores its call arguments and samples the
		// installed Fear template's minDist/maxDist (5 and 10).
		random := member.zone.NPCRandom()
		if random == nil {
			return nil, errors.New("fiend movement random unavailable")
		}
		sin, cos := math.Sincos(random.Float64() * 2 * math.Pi)
		offset = game.Vec3{X: float32(cos), Y: float32(sin)}
		length := 5 + 5*float32(random.Float64())
		offset = offset.Scale(length)
	}
	length := offset.Length()
	if length <= 0.001 {
		return nil, nil
	}
	if !isRandom {
		offset = offset.Scale(clearance / length)
	}
	desired := source.Plan.Position.Add(offset)
	mesh := member.zone.Navigation()
	destination, isFound, err := zoneaction.NPCProjectPosition(mesh, desired, source.NavigationRadius(), source.Navigation)
	if err != nil {
		return nil, fmt.Errorf("fiendPositionProject: %w", err)
	}
	if (mesh != nil && !isFound) || nashiraFiendSegmentOffset(destination, ownerPosition, targetPosition).Length() < clearance {
		return nil, nil
	}
	waypoint := destination
	if mesh != nil {
		projection, routeErr := zoneaction.AdvancePursuitPathStep(mesh, source.Plan.Position,
			destination, source.NavigationRadius(), 0.0001, source.Navigation)
		if routeErr != nil {
			return nil, nil // Try the next authored leg when this corridor is blocked.
		}
		waypoint = projection.Waypoint
	}
	moves, err := npcraknet.PursuitWaypoint(e.objectID, waypoint)
	if err != nil {
		return nil, fmt.Errorf("fiendPositionMove: %w", err)
	}
	e.destination, e.waypoint, e.isMoving = destination, waypoint, true
	return moves, nil
}

func (e *campaignNashiraFiendPosition) schedule() error {
	e.timestamp += uint64(campaignPursuitFallbackTick / time.Millisecond)
	err := scheduleNPCProducer(e.runtime.registry, e.packet, campaignPursuitFallbackTick, e.advance)
	if err != nil {
		return fmt.Errorf("fiendPositionSchedule: %w", err)
	}
	return nil
}

func (e campaignNashiraFiendPosition) fail(step string, err error) ([][]byte, error) {
	e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.objectID, e.actionGeneration)
	return nil, fmt.Errorf("%s: %w", step, err)
}

func nashiraFiendSegmentOffset(position game.Vec3, start game.Vec3, end game.Vec3) game.Vec3 {
	segment := end.Sub(start)
	lengthSquared := segment.LengthSquared()
	offset := position.Sub(start)
	if lengthSquared == 0 {
		return offset
	}
	dot := offset.X*segment.X + offset.Y*segment.Y + offset.Z*segment.Z
	return offset.Sub(segment.Scale(max(0, min(1, dot/lengthSquared))))
}
