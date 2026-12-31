package gameplay

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/zone"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	geometryraknet "github.com/darkspinnet/darkspin/server/zone/geometry/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

const campaignCircleTargetTick = 200 * time.Millisecond

type campaignCircleTargetStep struct {
	runtime      campaignNPCActionRuntime
	packet       raknet.Packet
	sessionKey   string
	generation   uint64
	objectID     uint32
	timestamp    uint64
	endTimestamp uint64
	radius       float32
	isClockwise  bool

	actionGeneration uint64
}

func chooseCampaignCircle(world *zone.Zone, source game.Vec3, target zone.NPCTarget) (time.Duration, float32, bool) {
	random := world.NPCRandom()
	duration := time.Duration((1 + random.Float64()) * float64(time.Second))
	radius := float32(7 + random.Float64()*2)
	isClockwise := random.Float64() < 0.5
	if zonegeometry.Distance(source, target.Position) <= 1.5*radius {
		return duration, radius, isClockwise
	}
	// Chunk 75 takes cross(target - agent, up) dot target facing. Its true
	// branch uses the unnegated tangent, opposite the server's clockwise flag.
	facing := campaignCircleTargetFacing(world, target)
	direction := zonegeometry.Direction(source, target.Position)
	facingDot := direction.Y*facing.X - direction.X*facing.Y
	return duration, radius, facingDot >= 0
}

func campaignCircleTargetFacing(world *zone.Zone, target zone.NPCTarget) game.Vec3 {
	if target.IsHero {
		actor, isFound := world.Hero().SnapshotByObjectID(target.ObjectID)
		if isFound {
			facing, err := geometryraknet.Forward(raknet.Quaternion(actor.Orientation))
			if err == nil {
				return game.Vec3(facing)
			}
		}
	} else {
		actor, isFound := world.Companion().Snapshot(target.ObjectID)
		if isFound && actor.Facing != (game.Vec3{}) {
			return actor.Facing
		}
	}
	return game.Vec3{Y: 1} // Native GetFacing's forward basis before any rotation.
}

func campaignCircleTargetPoint(
	source game.Vec3, target game.Vec3, radius float32,
	movementSpeed float32, isClockwise bool,
) (game.Vec3, bool) {
	deltaX := source.X - target.X
	deltaY := source.Y - target.Y
	distance := float32(math.Sqrt(float64(deltaX*deltaX + deltaY*deltaY)))
	if distance <= 0 || radius <= 0 || movementSpeed <= 0 {
		return game.Vec3{}, false
	}
	directionX := deltaX / distance
	directionY := deltaY / distance
	lateralX := directionY
	lateralY := -directionX
	if isClockwise {
		lateralX = -lateralX
		lateralY = -lateralY
	}
	lateralDistance := movementSpeed * 0.25
	if radius < distance {
		lateralDistance = distance / radius * 5
	}
	candidateX := target.X + directionX*radius + lateralX*lateralDistance
	candidateY := target.Y + directionY*radius + lateralY*lateralDistance
	candidateDeltaX := candidateX - target.X
	candidateDeltaY := candidateY - target.Y
	candidateDistance := float32(math.Sqrt(float64(
		candidateDeltaX*candidateDeltaX + candidateDeltaY*candidateDeltaY,
	)))
	if candidateDistance <= 0 {
		return game.Vec3{}, false
	}
	return game.Vec3{
		X: target.X + candidateDeltaX/candidateDistance*radius,
		Y: target.Y + candidateDeltaY/candidateDistance*radius,
		Z: target.Z,
	}, true
}

type campaignCircleGoal struct {
	position     game.Vec3
	stopDistance float32
	isClockwise  bool
	isApproach   bool
}

// Build 103 chunk 75 probes from the target, then projects the shortened
// radius onto the circling actor's layer. Reverse only when that side works.
func campaignCircleDestination(mesh *navigation.Mesh, source zonenpc.Snapshot, target zone.NPCTarget,
	radius, speed float32, isClockwise bool,
) (campaignCircleGoal, error) {
	for _, isClockwiseAttempt := range [...]bool{isClockwise, !isClockwise} {
		point, isFound := campaignCircleTargetPoint(source.Plan.Position, target.Position, radius, speed, isClockwiseAttempt)
		if !isFound {
			break
		}
		destination, isAvailable, err := campaignCircleLanding(mesh, source, target, point, radius)
		if err != nil {
			return campaignCircleGoal{}, fmt.Errorf("circlePoint: %w", err)
		}
		if isAvailable {
			return campaignCircleGoal{position: destination, stopDistance: 0.1, isClockwise: isClockwiseAttempt}, nil
		}
	}
	return campaignCircleGoal{position: target.Position, stopDistance: 2, isClockwise: isClockwise, isApproach: true}, nil
}

func campaignCircleLanding(mesh *navigation.Mesh, source zonenpc.Snapshot, target zone.NPCTarget,
	point game.Vec3, radius float32,
) (game.Vec3, bool, error) {
	if mesh == nil {
		return point, false, nil
	}
	layer, isLayerFound := mesh.SelectFootprintLayer(target.FootprintRadius)
	if isLayerFound {
		clearance := source.Plan.ActorFootprintRadius() + target.ActorFootprintRadius + 0.1
		probe, err := mesh.Probe(navigation.Vec3(target.Position), navigation.Vec3(point.Sub(target.Position)),
			max(radius, clearance), layer)
		if err == nil {
			if probe.Distance < clearance {
				return game.Vec3{}, false, nil
			}
			if probe.IsBlocked && clearance <= radius {
				point = game.Vec3(probe.Position)
			}
			goal, isProjected, projectErr := zoneaction.NPCProjectPosition(mesh, point, source.NavigationRadius(), source.Navigation)
			if projectErr != nil {
				return game.Vec3{}, false, fmt.Errorf("circleProject: %w", projectErr)
			}
			return goal, isProjected, nil
		}
		if !errors.Is(err, navigation.ErrProjectionUnavailable) {
			return game.Vec3{}, false, fmt.Errorf("circleProbe: %w", err)
		}
	}
	// Airborne targets may not have a ground ray origin.
	goal, isDirect, err := zoneaction.NPCDirectMovementDestination(mesh, source.Plan.Position, point,
		source.NavigationRadius(), source.Navigation)
	if err != nil {
		return game.Vec3{}, false, fmt.Errorf("circleDirect: %w", err)
	}
	return goal, isDirect, nil
}

func (e campaignCircleTargetStep) next() ([][]byte, error) {
	if !e.runtime.isActionCurrent(e.sessionKey, e.generation, e.objectID, e.actionGeneration) {
		return nil, nil
	}
	nextTimestamp := e.timestamp + uint64(campaignCircleTargetTick/time.Millisecond)
	if nextTimestamp >= e.endTimestamp {
		return e.runtime.produceEnemyCharge(
			e.packet, e.sessionKey, e.generation, e.objectID, e.endTimestamp,
		)
	}
	e.timestamp = nextTimestamp
	return e.produce()
}

func (e campaignCircleTargetStep) produce() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceActive(
		e.generation, e.objectID,
	)
	if !isCurrent {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	enemy, isEnemyFound := peerSession.zone.NPCs().NPC(e.objectID)
	target, isTargetFound := peerSession.campaignNPCTarget(
		e.generation, enemy.TargetObjectID,
	)
	profile, isProfileFound := zonenpc.ActionProfileForPlan(enemy.Plan)
	if !isEnemyFound || !isTargetFound || !isProfileFound ||
		profile.AbilityName != "DartingAttack" {
		e.runtime.registry.mutex.Unlock()
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.objectID, e.actionGeneration)
		return nil, nil
	}
	target, err := e.runtime.registry.sampleNPCTargetLocked(peerSession.zone, target, e.runtime.now())
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("enemyCircleTarget: %w", err)
	}
	goal, err := campaignCircleDestination(peerSession.zone.Navigation(), enemy, target, e.radius,
		profile.MovementSpeed, e.isClockwise)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("enemyCircleGoal: %w", err)
	}
	e.isClockwise = goal.isClockwise
	step, err := peerSession.zone.NPCs().AdvancePursuit(
		peerSession.zone.Navigation(), e.objectID, goal.position, goal.stopDistance,
		profile.MovementSpeed, enemy.Plan.NPCProfile.FootprintRadius,
		campaignCircleTargetTick,
	)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("enemyCircleAdvance: %w", err)
	}
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	var packets [][]byte
	if step.IsBlocked {
		packets, err = npcraknet.StopAtPose(e.objectID, step.Position, enemy.Facing)
	} else if goal.isApproach {
		packets, err = npcraknet.PursuitRedirect(e.objectID, step.Position, target.ObjectID, target.Position, goal.stopDistance)
	} else {
		// CircleTarget moves to its computed lateral point while facing the
		// hero. Sending the hero as the movement goal makes the client charge
		// straight inward while the authoritative actor circles elsewhere.
		packets, err = npcraknet.CircleTargetMovement(
			e.objectID, goal.position, target.ObjectID,
		)
	}
	if err != nil {
		return nil, fmt.Errorf("enemyCircleRedirect: %w", err)
	}
	cancel, err := scheduleNPCProducers(e.runtime.registry, e.packet, []raknet.ScheduledPacketProducer{{
		Delay: campaignCircleTargetTick, Produce: e.next,
	}})
	if err == nil && cancel == nil {
		err = errors.New("nil cancellation")
	}
	if err != nil {
		return nil, fmt.Errorf("enemyCircleSchedule: %w", err)
	}
	return packets, nil
}

func (r campaignNPCActionRuntime) produceVerdanthBasicSkeetCircle(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, error) {
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceActive(generation, objectID)
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	enemy, isEnemyFound := peerSession.zone.NPCs().NPC(objectID)
	target, isTargetFound := peerSession.campaignNPCTarget(
		generation, enemy.TargetObjectID,
	)
	profile, isProfileFound := zonenpc.ActionProfileForPlan(enemy.Plan)
	if !isEnemyFound || !isTargetFound || !isProfileFound ||
		profile.AbilityName != "DartingAttack" || peerSession.zone.NPCRandom() == nil {
		r.registry.mutex.Unlock()
		r.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	duration, radius, isClockwise := chooseCampaignCircle(peerSession.zone, enemy.Plan.Position, target)
	r.registry.mutex.Unlock()
	step := campaignCircleTargetStep{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, timestamp: timestamp,
		endTimestamp: timestamp + uint64(duration/time.Millisecond),
		radius:       radius, isClockwise: isClockwise,
		actionGeneration: enemy.ActionGeneration,
	}
	return step.produce()
}
