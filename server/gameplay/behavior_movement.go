package gameplay

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

// moveLocked advances only the current behavior lease. Its caller owns the
// registry lock, interruptions, the deadline, and the final movement cleanup.
func (e *campaignNPCBehaviorRun) moveLocked(member *gameplayPeerSession,
	source zonenpc.Snapshot, now time.Time,
) ([][]byte, bool, error) {
	behavior := strings.ToLower(e.run.Choice.Behavior)
	switch behavior {
	case "nbehavior_wander", "nbehavior_stroll", "nbehavior_strafe", "nbehavior_smallstrafe",
		"nbehavior_flee", "nbehavior_fleefacing", "nbehavior_strafeoridle":
	default:
		// Patrol requires an authored initial waypoint and its target links.
		// No route can be inferred from unrelated marker or teleporter order.
		return nil, true, nil
	}
	if now.Before(e.pauseUntil) {
		return nil, false, nil
	}
	isWander := behavior == "nbehavior_wander"
	isStroll := behavior == "nbehavior_stroll"
	isStrafeOrIdle := behavior == "nbehavior_strafeoridle"
	isStrafe := behavior == "nbehavior_strafe" || behavior == "nbehavior_smallstrafe" || isStrafeOrIdle
	isFlee := behavior == "nbehavior_flee" || behavior == "nbehavior_fleefacing"
	isFacing := isStrafe || behavior == "nbehavior_fleefacing"
	safeDistance := float32(14)
	if isFacing {
		safeDistance = 10
	}
	targetObjectID := source.TargetObjectID
	if (behavior == "nbehavior_strafe" || behavior == "nbehavior_smallstrafe") && e.strafe != nil {
		targetObjectID = e.strafeTargetID
	}
	target, isTargetFound := member.campaignNPCTarget(e.generation, targetObjectID)
	if isFlee && !isTargetFound {
		return nil, true, nil
	}
	if isFlee {
		// Build 103 GetObjectDistance excludes both footprints at each flee check.
		safeDistance += source.Plan.ActorFootprintRadius() + target.ActorFootprintRadius
	}
	if member.zone.NPCRandom() == nil {
		return nil, true, nil
	}
	stopDistance := max(source.Plan.ActorFootprintRadius()*1.5, float32(0.01))
	if isStroll || isWander {
		stopDistance = 0.25
	}
	var packets [][]byte
	// Keep this as a variable so Duration truncates the Lua float32 seconds
	// at runtime; Go rejects a fractional-nanosecond constant conversion.
	flavorPauseSeconds := float32(4.4)
	flavorPause := time.Duration(float64(flavorPauseSeconds) * float64(time.Second))
	if !e.isMoving {
		if behavior == "nbehavior_strafe" || behavior == "nbehavior_smallstrafe" {
			startPackets, startErr := e.startLuaStrafeLocked(member, source, target, isTargetFound, now)
			if errors.Is(startErr, errStrafeDestinationUnavailable) {
				// Keep the idle slot until its deadline so every peer poll won't retry the same blocked strafe.
				e.pauseUntil = e.run.Deadline
				return nil, e.pauseUntil.IsZero(), nil
			}
			if startErr != nil {
				return nil, false, fmt.Errorf("behaviorStrafeStart: %w", startErr)
			}
			packets = append(packets, startPackets...)
			updated, isFound := member.zone.NPCs().NPC(source.Plan.ObjectID)
			if !isFound {
				return packets, true, nil
			}
			source = updated
		}
		// Build-103 chunks 400 and 451 both define StrafeOrIdle, with
		// different probabilities (.8 and .5). Preserve Dark Spin's existing
		// .5 policy until the native global registration winner is established.
		if isStrafeOrIdle {
			if member.zone.NPCRandom().Float64() >= 0.5 {
				e.pauseUntil = now.Add(flavorPause)
				idlePackets, err := e.strafeIdleLocked(member, source, target.ObjectID, target.Position)
				if err != nil {
					return nil, false, fmt.Errorf("behaviorStrafeIdle: %w", err)
				}
				return idlePackets, false, nil
			}
			if !isTargetFound {
				return nil, false, nil
			}
		}
		if isFlee {
			if e.flee == nil {
				delay := 3 * time.Second
				if isFacing {
					delay = time.Second
				}
				e.flee = &campaignNPCSupportIdle{nextAt: now.Add(delay)}
			}
			if now.Before(e.flee.pauseUntil) {
				return nil, false, nil
			}
			if zonegeometry.Distance(source.Plan.Position, target.Position) >= safeDistance {
				e.pauseUntil = now.Add(500 * time.Millisecond)
				if isFacing {
					turns, err := e.faceMovementTargetLocked(member, source, target.ObjectID, target.Position)
					if err != nil {
						return nil, false, fmt.Errorf("behaviorSafeFace: %w", err)
					}
					return turns, false, nil
				}
				return nil, false, nil
			}
		}
		destination, isFound, err := e.movementDestinationLocked(member, source, target.Position)
		if err != nil {
			return nil, false, fmt.Errorf("behaviorDestination: %w", err)
		}
		if !isFound {
			return nil, true, nil
		}
		e.destination = destination
		e.route = zoneaction.PursuitRoute{}
		e.isWaypointPublished = false
		e.isMoving = true
		e.clock.start(now)
	}
	if behavior == "nbehavior_strafe" || behavior == "nbehavior_smallstrafe" {
		stopDistance = e.strafePlan.NearGoalDistance
	}
	baseSpeed := source.Plan.NPCProfile.BaseCombatSpeed
	if (isWander || isStroll) && e.run.ActionGeneration == 0 {
		baseSpeed = source.Plan.NPCProfile.IdleMovementSpeed
	}
	slowScale := member.zone.NPCs().SlowMovementScale(source.Plan.ObjectID, now)
	movementScale := max(float32(0), 1+zonenpc.EffectiveMovementSpeedBuff(source.Plan)) * slowScale
	speed := baseSpeed * movementScale
	if speed <= 0 {
		return packets, true, nil
	}
	isFixedFlee := isFlee && !isFacing
	if (isWander || isStroll || isFixedFlee) && (!e.isIdleSpeedPublished || e.idleMovementSpeed != speed) {
		// Dormant actors start with zero noncombat speed. A fixed flee goal
		// carries no combat target, so supply its walking speed explicitly.
		attributePacket, attributeErr := raknet.MarshalApplication(raknet.AttributeDataUpdateMessage{
			ObjectID: source.Plan.ObjectID, Value: map[uint8]float32{
				11: baseSpeed,
				48: movementScale - 1,
			},
		})
		if attributeErr != nil {
			return nil, false, fmt.Errorf("behaviorIdleSpeed: %w", attributeErr)
		}
		e.isIdleSpeedPublished = true
		e.idleMovementSpeed = speed
		packets = append(packets, attributePacket)
		member.zone.NPCs().CommitSlowMovementPublication(source.Plan.ObjectID, slowScale, false)
	} else if isFacing {
		speedPackets, speedErr := npcMoveSpeedPackets(member.zone.NPCs(), source, slowScale, now)
		if speedErr != nil {
			return nil, false, fmt.Errorf("behaviorSlow: %w", speedErr)
		}
		packets = append(packets, speedPackets...)
	}
	previousPosition := source.Plan.Position
	step, err := member.zone.NPCs().AdvancePursuit(member.zone.Navigation(), source.Plan.ObjectID,
		e.destination, stopDistance, speed, source.NavigationRadius(), e.clock.elapsed(now), &e.route)
	if err != nil {
		return nil, false, fmt.Errorf("behaviorAdvance: %w", err)
	}
	e.moveDelay = e.clock.nextTick(step, e.destination, stopDistance, speed, campaignNPCBehaviorTick)
	isArrived := step.IsInRange
	if e.run.ActionGeneration == 0 && (isWander || isStroll) && (isArrived || !now.Before(e.nextAcquisitionAt)) {
		e.nextAcquisitionAt = now.Add(500 * time.Millisecond)
		isAcquired, acquireErr := member.zone.AcquireWanderTarget(source.Plan.ObjectID)
		if acquireErr != nil {
			return nil, true, fmt.Errorf("behaviorAcquire: %w", acquireErr)
		}
		if isAcquired {
			return packets, true, nil
		}
	}
	if isFlee && isArrived && !step.IsBlocked {
		source.Plan.Position = step.Position
		if movementScale > 0.5 {
			e.flee.advance(now, isFacing)
			attributes, updated, buffErr := e.setMovementBuffLocked(member, source, e.flee.movementBuff, now)
			if buffErr != nil {
				return nil, false, fmt.Errorf("behaviorFleeBuff: %w", buffErr)
			}
			packets = append(packets, attributes...)
			if updated.IsDefeated || updated.HitPoint <= 0 {
				return packets, true, nil
			}
			source = updated
		}
		// Build 103's WaitForNearGoal can lead straight into another MoveToPointExact.
		if !now.Before(e.flee.pauseUntil) && zonegeometry.Distance(step.Position, target.Position) < safeDistance {
			next, isFound, nextErr := e.movementDestinationLocked(member, source, target.Position)
			if nextErr != nil {
				return nil, false, fmt.Errorf("behaviorFleeNext: %w", nextErr)
			}
			if isFound && zonegeometry.Distance(step.Position, next) > stopDistance {
				e.destination = next
				e.route = zoneaction.PursuitRoute{}
				e.isWaypointPublished = false
				step.IsWaypointKnown = false
				isArrived = false
			}
		}
	}
	if step.IsBlocked || isArrived {
		e.isMoving = false
		if !isWander || step.IsBlocked {
			stops, stopErr := npcraknet.StopAtPose(source.Plan.ObjectID, step.Position, source.Facing)
			if stopErr != nil {
				return nil, false, fmt.Errorf("behaviorArrivalStop: %w", stopErr)
			}
			packets = append(packets, stops...)
		}
		if step.IsBlocked {
			return packets, true, nil
		}
		source.Plan.Position = step.Position
		if isStroll || isWander {
			isTurnNeeded := isStroll
			if isWander && member.zone.NPCRandom().Float64() < float64(float32(0.35)) {
				isTurnNeeded = true
				e.pauseUntil = now.Add(flavorPause)
			}
			if isTurnNeeded && isTargetFound {
				turns, turnErr := e.faceMovementTargetLocked(member, source, target.ObjectID, target.Position)
				if turnErr != nil {
					return nil, false, fmt.Errorf("behaviorArrivalFace: %w", turnErr)
				}
				packets = append(packets, turns...)
			}
			return packets, isStroll, nil
		}
		if isStrafe {
			return packets, !isStrafeOrIdle, nil
		}
		return packets, false, nil
	}
	waypoint := e.destination
	if step.IsWaypointKnown {
		waypoint = step.Waypoint
	}
	var moves [][]byte
	// Build 103 permits a strafe destination without a facing target.
	if isFacing && isTargetFound && stopDistance > 0 {
		moves, err = e.clock.facingMove(source.Plan.ObjectID, previousPosition, step.Position, waypoint,
			target.ObjectID, target.Position, stopDistance, now)
		isFacingCommitted := member.zone.NPCs().CommitFacing(zonenpc.AttackPlan{SourceObjectID: source.Plan.ObjectID,
			TargetObjectID: target.ObjectID, ActionGeneration: source.ActionGeneration,
			SourcePosition: step.Position, TargetPosition: target.Position})
		if !isFacingCommitted {
			return packets, true, nil
		}
	} else if !e.isWaypointPublished || e.publishedWaypoint != waypoint {
		// Position corrections here snap the client's root each tick.
		if isFixedFlee {
			moves, err = npcraknet.FleeRedirect(source.Plan.ObjectID, step.Position, waypoint)
		} else {
			moves, err = npcraknet.PursuitWaypoint(source.Plan.ObjectID, waypoint)
		}
		if err == nil {
			e.isWaypointPublished = true
			e.publishedWaypoint = waypoint
		}
	}
	if err != nil {
		return nil, false, fmt.Errorf("behaviorMoveMarshal: %w", err)
	}
	return append(packets, moves...), false, nil
}

// Build 103 0xa0de57 samples each axis independently for the false flag.
func behaviorSquareOffset(random *sim.SimulatorRandom, radius float32) game.Vec3 {
	return game.Vec3{
		X: float32(2*random.Float64()-1) * radius,
		Y: float32(2*random.Float64()-1) * radius,
	}
}

func (e *campaignNPCBehaviorRun) movementDestinationLocked(member *gameplayPeerSession,
	source zonenpc.Snapshot, target game.Vec3,
) (game.Vec3, bool, error) {
	behavior := strings.ToLower(e.run.Choice.Behavior)
	if behavior == "nbehavior_strafe" || behavior == "nbehavior_smallstrafe" {
		return game.Vec3(e.strafePlan.Destination), e.strafePlan.IsMoveRequested && e.strafePlan.IsWaiting, nil
	}
	random := member.zone.NPCRandom()
	if behavior == "nbehavior_flee" || behavior == "nbehavior_fleefacing" {
		minimum, maximum := float32(5), float32(10)
		if e.flee.isTired {
			minimum, maximum = 7, 8
		}
		destination, isFound, err := supportRetreatDestination(*member, source, target, minimum, maximum)
		if err != nil {
			return game.Vec3{}, false, fmt.Errorf("behaviorRetreat: %w", err)
		}
		if isFound {
			return destination, true, nil
		}
		destination, isProjected, projectErr := npcCornerEscapeDestination(*member, source, target)
		if projectErr != nil {
			return game.Vec3{}, false, fmt.Errorf("behaviorFallbackProject: %w", projectErr)
		}
		return destination, isProjected, nil
	}
	if behavior == "nbehavior_strafeoridle" {
		delta := target.Sub(source.Plan.Position)
		length := delta.Length()
		if length == 0 {
			return game.Vec3{}, false, nil
		}
		distance := float32(8)
		side := float32(1)
		if random.Float64() <= 0.5 {
			side = -1
		}
		desired := source.Plan.Position.Add(game.Vec3{
			X: -delta.Y / length * distance * side,
			Y: delta.X / length * distance * side, Z: delta.Z / length * distance,
		})
		destination, isProjected, projectErr := zoneaction.NPCProjectPosition(member.zone.Navigation(), desired,
			source.NavigationRadius(), source.Navigation)
		if projectErr != nil {
			return game.Vec3{}, false, fmt.Errorf("behaviorStrafeProject: %w", projectErr)
		}
		return destination, isProjected, nil
	}
	radius, attempts := float32(5), 1
	if behavior == "nbehavior_stroll" {
		radius, attempts = 7, 4
	}
	for range attempts {
		desired := source.Plan.Position.Add(behaviorSquareOffset(random, radius))
		destination, isFound, err := zoneaction.NPCProjectPosition(member.zone.Navigation(), desired,
			source.NavigationRadius(), source.Navigation)
		if err != nil {
			return game.Vec3{}, false, fmt.Errorf("behaviorIdleProject: %w", err)
		}
		if !isFound {
			continue
		}
		if behavior == "nbehavior_stroll" {
			destination, isFound, err = zoneaction.NPCDirectMovementDestination(member.zone.Navigation(),
				source.Plan.Position, destination, source.NavigationRadius(), source.Navigation)
			if err != nil {
				return game.Vec3{}, false, fmt.Errorf("behaviorStrollPath: %w", err)
			}
			if !isFound || zonegeometry.Distance(source.Plan.Position, destination) <= radius*float32(0.8) {
				continue
			}
		}
		return destination, true, nil
	}
	return game.Vec3{}, false, nil
}

func (e *campaignNPCBehaviorRun) strafeIdleLocked(member *gameplayPeerSession,
	source zonenpc.Snapshot, targetObjectID uint32, targetPosition game.Vec3,
) ([][]byte, error) {
	packets, err := npcraknet.StopAtPose(source.Plan.ObjectID, source.Plan.Position, source.Facing)
	if err != nil {
		return nil, fmt.Errorf("strafeIdleStop: %w", err)
	}
	if targetObjectID != 0 {
		turns, err := e.faceMovementTargetLocked(member, source, targetObjectID, targetPosition)
		if err != nil {
			return nil, fmt.Errorf("strafeIdleFace: %w", err)
		}
		packets = append(packets, turns...)
	}
	animationPacket, err := raknet.MarshalApplication(raknet.SetAnimationStateMessage{
		ObjectID: source.Plan.ObjectID, State: util.HashID("wander_flavor"), Timestamp: e.timestamp, Scale: 1,
	})
	if err != nil {
		return nil, fmt.Errorf("strafeIdleAnimation: %w", err)
	}
	return append(packets, animationPacket), nil
}

func (e *campaignNPCBehaviorRun) setMovementBuffLocked(member *gameplayPeerSession,
	source zonenpc.Snapshot, movementBuff float32, now time.Time,
) ([][]byte, zonenpc.Snapshot, error) {
	if e.movementBuff == movementBuff {
		return nil, source, nil
	}
	updated, isFound, err := member.zone.NPCs().SetSupportIdleMovementBuff(source.Plan.ObjectID, movementBuff)
	if err != nil {
		return nil, source, fmt.Errorf("behaviorBuffStore: %w", err)
	}
	if !isFound {
		return nil, source, errors.New("behavior movement actor unavailable")
	}
	e.movementBuff = movementBuff
	packet, err := npcSupportMovementAttribute(source.Plan.ObjectID,
		(1+zonenpc.EffectiveMovementSpeedBuff(updated.Plan))*member.zone.NPCs().SlowMovementScale(source.Plan.ObjectID, now)-1)
	if err != nil {
		return nil, updated, fmt.Errorf("behaviorBuffMarshal: %w", err)
	}
	member.zone.NPCs().CommitSlowMovementPublication(source.Plan.ObjectID, member.zone.NPCs().SlowMovementScale(source.Plan.ObjectID, now), false)
	return [][]byte{packet}, updated, nil
}

func (e *campaignNPCBehaviorRun) faceMovementTargetLocked(member *gameplayPeerSession,
	source zonenpc.Snapshot, targetObjectID uint32, targetPosition game.Vec3,
) ([][]byte, error) {
	plan := zonenpc.AttackPlan{SourceObjectID: source.Plan.ObjectID,
		TargetObjectID: targetObjectID, ActionGeneration: source.ActionGeneration,
		SourcePosition: source.Plan.Position, TargetPosition: targetPosition}
	if !member.zone.NPCs().CommitFacing(plan) {
		return nil, nil
	}
	packets, err := npcraknet.FaceTarget(plan, false)
	if err != nil {
		return nil, fmt.Errorf("behaviorFaceMarshal: %w", err)
	}
	return packets, nil
}
