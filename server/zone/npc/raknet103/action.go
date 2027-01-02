package raknet103

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

func Blink(
	plan zonenpc.AttackPlan, destination game.Vec3, timestamp uint64,
) ([][]byte, error) {
	facing := plan.TargetPosition.Sub(destination)
	facing.Z = 0
	if facing.Length() <= 0 {
		facing.Y = 1
	}
	return BlinkWithFacing(plan, destination, facing, timestamp)
}

// BlinkWithFacing models TeleportObject, which retains the actor's orientation.
// Abilities that explicitly turn on arrival can continue to use Blink.
func BlinkWithFacing(
	plan zonenpc.AttackPlan, destination game.Vec3, facing game.Vec3, timestamp uint64,
) ([][]byte, error) {
	if plan.SourceObjectID == 0 || plan.Profile.TeleportAnimationName == "" ||
		!isFiniteVec3(destination) {
		return nil, errors.New("npc blink invalid")
	}
	posePacket, err := RestorePose(plan.SourceObjectID, destination, facing)
	if err != nil {
		return nil, fmt.Errorf("blinkPose: %w", err)
	}
	position := raknet.Vector3{
		X: destination.X, Y: destination.Y, Z: destination.Z,
	}
	messages := []raknet.ApplicationMessage{
		raknet.ObjectUpdateMessage{
			ObjectID: plan.SourceObjectID, PositionX: destination.X,
			PositionY: destination.Y, PositionZ: destination.Z,
			IsVisible: true,
		},
		raknet.ObjectPlayerMoveMessage{
			ObjectID: plan.SourceObjectID, GoalFlags: 0x20,
			GoalPosition: position,
		},
		raknet.SetAnimationStateMessage{
			ObjectID:  plan.SourceObjectID,
			State:     util.HashID(plan.Profile.TeleportAnimationName),
			Timestamp: timestamp, Scale: 1,
		},
	}
	packets, err := marshalMessages(messages, "blink")
	if err != nil {
		return nil, fmt.Errorf("blinkPresentation: %w", err)
	}
	return append([][]byte{posePacket}, packets...), nil
}

func RandomTeleport(
	plan zonenpc.AttackPlan, destination game.Vec3, timestamp uint64, orientation raknet.Quaternion,
) ([][]byte, error) {
	if plan.SourceObjectID == 0 || plan.TargetObjectID == 0 ||
		plan.Profile.TeleportReactionName == "" ||
		plan.Profile.TeleportEffectName == "" || !isFiniteVec3(destination) {
		return nil, errors.New("npc random teleport invalid")
	}
	position := vector(destination)
	goalFlags := uint32(0x20)
	targetObjectID := uint32(0)
	externalMotion := raknet.Vector3{}
	stopDistance := float32(0)
	return marshalMessages([]raknet.ApplicationMessage{
		// Build 103's fixed movement receiver skips the controlling hero.
		// Reflection clears its old route, and 5392F0 resets the physics root
		// and owner input pose; an ObjectUpdate only changes object fields.
		raknet.LocomotionUpdateContractMessage{
			ObjectID: plan.TargetObjectID,
			Locomotion: raknet.LocomotionReflection{
				GoalFlags: &goalFlags, GoalPosition: &position,
				PartialGoalPosition: &position, TargetObjectID: &targetObjectID,
				ExternalLinearVelocity: &externalMotion, ExternalForce: &externalMotion,
				AllowedStopDistance: &stopDistance, DesiredStopDistance: &stopDistance,
			},
		},
		raknet.ObjectTeleportMessage{
			ObjectID: plan.TargetObjectID, Position: position,
			Orientation: orientation,
		},
		raknet.SetAnimationStateMessage{
			ObjectID:  plan.TargetObjectID,
			State:     util.HashID(plan.Profile.TeleportReactionName),
			Timestamp: timestamp, Scale: 1,
		},
		raknet.ObjectEffectMessage{
			Asset:    util.HashID(plan.Profile.TeleportEffectName),
			ObjectID: plan.TargetObjectID, AttackerID: plan.SourceObjectID,
		},
	}, "randomTeleport")
}

func ForcedMovement(
	plan zonenpc.AttackPlan, destination game.Vec3, timestamp uint64,
) ([][]byte, error) {
	profile := plan.Profile
	jump, isNativeJump := profile.NativeForcedJump()
	if isNativeJump {
		packets, err := ForcedJump(plan, destination, timestamp, jump.ArcParameters)
		if err != nil {
			return nil, fmt.Errorf("movementJump: %w", err)
		}
		return packets, nil
	}
	if plan.SourceObjectID == 0 || plan.TargetObjectID == 0 ||
		profile.ForcedMovementSpeed <= 0 || !isFiniteVec3(destination) {
		return nil, errors.New("npc forced movement invalid")
	}
	facing := plan.SourcePosition.Sub(plan.TargetPosition)
	yaw := math.Atan2(-float64(facing.X), float64(facing.Y))
	messages := []raknet.ApplicationMessage{
		raknet.ObjectPlayerMoveMessage{
			ObjectID: plan.TargetObjectID, GoalFlags: 0x20, GoalPosition: vector(destination),
		},
		// A reflected pose does not reset the locally controlled physics mover.
		// Match the authoritative teleport used by the server's motion state.
		raknet.ObjectTeleportMessage{
			ObjectID: plan.TargetObjectID, Position: vector(destination),
			Orientation: raknet.Quaternion{
				Z: float32(math.Sin(yaw / 2)), W: float32(math.Cos(yaw / 2)),
			},
		},
	}
	if profile.ForcedMovementReactionName != "" {
		messages = append(messages, raknet.SetAnimationStateMessage{
			ObjectID:  plan.TargetObjectID,
			State:     util.HashID(profile.ForcedMovementReactionName),
			Timestamp: timestamp, Scale: 1,
		})
	}
	if profile.ForcedMovementEffectName != "" {
		messages = append(messages, raknet.ObjectEffectMessage{
			Asset:    util.HashID(profile.ForcedMovementEffectName),
			ObjectID: plan.TargetObjectID, AttackerID: plan.SourceObjectID,
		})
	}
	return marshalMessages(messages, "forcedMovement")
}

func ForcedMovementEffect(
	objectID uint32, slot uint8, effectName string, isRemovalRequested bool,
) ([]byte, error) {
	if objectID == 0 || (!isRemovalRequested && effectName == "") {
		return nil, errors.New("npc forced movement effect invalid")
	}
	message := raknet.AttachedEffectMessage{
		Slot: slot + 1, ObjectID: objectID,
		IsRemovalRequested: isRemovalRequested,
		IsHardStop:         isRemovalRequested,
	}
	if !isRemovalRequested {
		message.Asset = util.HashID(effectName)
		message.IsForceAttached = true
	}
	packet, err := raknet.MarshalApplication(message)
	if err != nil {
		return nil, fmt.Errorf("forcedMovementEffectMarshal: %w", err)
	}
	return packet, nil
}

func Pursuit(plan zonenpc.FirstActionPlan) ([][]byte, error) {
	packets, err := pursuit(plan)
	if err != nil {
		return nil, fmt.Errorf("pursuitPlan: %w", err)
	}
	if plan.Profile.AbilityName != "CitadelBasicRanged_Bolt" &&
		plan.Profile.AbilityName != "CitadelSpecificFour_Bolt" {
		return packets, nil
	}
	// Dormant actors have zero idle movement speed. These profiles omit a
	// first-aggro animation, but must still enter combat before they approach.
	combatPacket, err := raknet.MarshalApplication(raknet.AgentBlackboardUpdateMessage{
		ObjectID: plan.ObjectID, TargetID: plan.TargetObjectID,
		IsInCombat: true, IsTargetable: true, AttackerCount: 1,
		Stealth: uint8(plan.Profile.StealthType),
	})
	if err != nil {
		return nil, fmt.Errorf("pursuitCombat: %w", err)
	}
	return append([][]byte{combatPacket}, packets...), nil
}

func pursuit(plan zonenpc.FirstActionPlan) ([][]byte, error) {
	if plan.ObjectID == 0 || plan.TargetObjectID == 0 || !plan.IsPursuitNeeded ||
		plan.Profile.Range <= 0 || math.IsNaN(float64(plan.Profile.Range)) ||
		math.IsInf(float64(plan.Profile.Range), 0) ||
		!isFiniteVec3(plan.SourcePosition) || !isFiniteVec3(plan.TargetPosition) {
		return nil, errors.New("npc pursuit invalid")
	}
	source := vector(plan.SourcePosition)
	target := vector(plan.TargetPosition)
	if plan.Profile.AbilityName == "Flee" || plan.Profile.AbilityName == "GhostlyBoltFlee" || plan.Profile.AbilityName == "SupportFlee" {
		return fleeMovement(plan.ObjectID, source, target, plan.Profile.Range)
	}
	if plan.Profile.AbilityName == "StealthAttack" ||
		plan.Profile.AbilityName == "NocturnaSpecialDriftCharge" ||
		plan.Profile.AbilityName == "NoctGhostCharge" {
		// These actions travel to a fixed point. Following the target object
		// instead stops pass-through charges at the hero's collision footprint.
		return marshalMessages([]raknet.ApplicationMessage{
			raknet.ObjectPlayerMoveMessage{
				ObjectID: plan.ObjectID, GoalFlags: 0x01, GoalPosition: target,
				Facing: direction(source, target),
			},
			raknet.LocomotionUnreliableMessage{
				ObjectID: plan.ObjectID, GoalPosition: target,
			},
		}, "fixedTravel")
	}
	if plan.Profile.Family == zonenpc.ActionProjectile {
		goal := pursuitGoal(source, target, plan.Profile.Range)
		return marshalMessages([]raknet.ApplicationMessage{
			raknet.ObjectPlayerMoveMessage{
				ObjectID: plan.ObjectID, GoalFlags: 0x01, GoalPosition: goal,
			},
			raknet.LocomotionUnreliableMessage{
				ObjectID: plan.ObjectID, GoalPosition: goal,
			},
		}, "projectilePursuit")
	}
	// Native A149C0 installs the target center and a separate stopping distance.
	// Shortening the goal here applies that distance twice in client movement.
	// Let 0x91 build its own path; 0x95 would overwrite its corridor waypoint.
	// Reflected field 5 initializes full goal +352 before the partial +340
	// publication. Remote 103 locomotion subtracts their gap from the stop.
	return marshalMessages([]raknet.ApplicationMessage{
		raknet.LocomotionUpdateContractMessage{
			ObjectID:   plan.ObjectID,
			Locomotion: raknet.LocomotionReflection{GoalPosition: &target},
		},
		raknet.ObjectPlayerMoveMessage{
			ObjectID: plan.ObjectID, GoalFlags: 0x41, GoalPosition: target,
			Facing:              direction(source, target),
			AllowedStopDistance: plan.Profile.Range,
			DesiredStopDistance: plan.Profile.Range,
			TargetPosition:      target, TargetObjectID: plan.TargetObjectID,
		},
	}, "pursuit")
}

// BurrowTravel preserves the authored underground animation while the
// Tunneler moves to the point where its poison nova will emerge.
func BurrowTravel(plan zonenpc.AttackPlan, timestamp uint64) ([][]byte, error) {
	if plan.SourceObjectID == 0 || !isFiniteVec3(plan.SourcePosition) ||
		!isFiniteVec3(plan.TargetPosition) || plan.Profile.AnimationName == "" {
		return nil, errors.New("npc burrow travel invalid")
	}
	source := vector(plan.SourcePosition)
	target := vector(plan.TargetPosition)
	return marshalMessages([]raknet.ApplicationMessage{
		raknet.ObjectPlayerMoveMessage{
			ObjectID: plan.SourceObjectID, GoalFlags: 0x01,
			GoalPosition: target, Facing: direction(source, target),
		},
		raknet.LocomotionUnreliableMessage{
			ObjectID: plan.SourceObjectID, GoalPosition: target,
		},
		raknet.SetAnimationStateMessage{
			ObjectID: plan.SourceObjectID, State: util.HashID(plan.Profile.AnimationName),
			Timestamp: timestamp, Scale: 1,
		},
	}, "burrowTravel")
}

// BurrowEffect follows the moving actor and is explicitly stopped on emergence.
func BurrowEffect(objectID uint32, slot uint8, isRemovalRequested bool) ([]byte, error) {
	if objectID == 0 {
		return nil, errors.New("npc burrow effect invalid")
	}
	message := raknet.AttachedEffectMessage{
		ObjectID: objectID, Slot: slot + 1,
		IsRemovalRequested: isRemovalRequested, IsHardStop: isRemovalRequested,
	}
	if !isRemovalRequested {
		message.Asset = util.HashID("burrower_tunnelling.ServerEventDef")
		message.IsForceAttached = true
	}
	packet, err := raknet.MarshalApplication(message)
	if err != nil {
		return nil, fmt.Errorf("burrowEffectMarshal: %w", err)
	}
	return packet, nil
}

// BurrowArrival reconciles the moving client root with the authoritative
// destination before playing the emerge attack.
func BurrowArrival(
	objectID uint32, position game.Vec3, facing game.Vec3, timestamp uint64,
) ([][]byte, error) {
	if objectID == 0 || !isFiniteVec3(position) || !isFiniteVec3(facing) ||
		facing.Length() <= 0 {
		return nil, errors.New("npc burrow arrival invalid")
	}
	yaw := math.Atan2(-float64(facing.X), float64(facing.Y))
	return marshalMessages([]raknet.ApplicationMessage{
		raknet.ObjectPlayerMoveMessage{
			ObjectID: objectID, GoalFlags: 0x20, GoalPosition: vector(position),
		},
		raknet.ObjectTeleportMessage{
			ObjectID: objectID, Position: vector(position),
			Orientation: raknet.Quaternion{
				Z: float32(math.Sin(yaw / 2)), W: float32(math.Cos(yaw / 2)),
			},
		},
		raknet.SetAnimationStateMessage{
			ObjectID: objectID, State: util.HashID("burrow_attack1"),
			Timestamp: timestamp, Scale: 1,
		},
	}, "burrowArrival")
}

func FleeRedirect(
	objectID uint32, sourcePosition game.Vec3, targetPosition game.Vec3,
) ([][]byte, error) {
	if objectID == 0 || !isFiniteVec3(sourcePosition) ||
		!isFiniteVec3(targetPosition) {
		return nil, errors.New("npc flee redirect invalid")
	}
	return fleeMovement(
		objectID, vector(sourcePosition), vector(targetPosition), 0,
	)
}

func fleeMovement(
	objectID uint32, source raknet.Vector3, target raknet.Vector3,
	stopDistance float32,
) ([][]byte, error) {
	// MoveToPointWithinRange installs a fixed goal and separate stop distances
	// (103 A148C0). A goal-only 0x95 would replace its corridor waypoint.
	return marshalMessages([]raknet.ApplicationMessage{
		raknet.ObjectPlayerMoveMessage{
			ObjectID: objectID, GoalFlags: 0x01, GoalPosition: target,
			Facing:              direction(source, target),
			AllowedStopDistance: stopDistance, DesiredStopDistance: stopDistance,
		},
	}, "flee")
}

func PursuitRedirect(
	objectID uint32, sourcePosition game.Vec3, targetObjectID uint32,
	targetPosition game.Vec3, stopDistance float32,
) ([][]byte, error) {
	return pursuitRedirect(
		objectID, sourcePosition, targetObjectID, targetPosition, stopDistance, false,
	)
}

func BoundedStrafe(
	objectID uint32, sourcePosition game.Vec3, destination game.Vec3,
	targetObjectID uint32, targetPosition game.Vec3, stopDistance float32,
) ([][]byte, error) {
	if objectID == 0 || targetObjectID == 0 || stopDistance <= 0 ||
		math.IsNaN(float64(stopDistance)) || math.IsInf(float64(stopDistance), 0) ||
		!isFiniteVec3(sourcePosition) || !isFiniteVec3(destination) ||
		!isFiniteVec3(targetPosition) {
		return nil, errors.New("npc bounded strafe invalid")
	}
	source := vector(sourcePosition)
	goal := vector(destination)
	target := vector(targetPosition)
	return marshalMessages([]raknet.ApplicationMessage{
		raknet.ObjectPositionUpdateMessage{
			ObjectID: objectID, PositionX: source.X,
			PositionY: source.Y, PositionZ: source.Z,
		},
		raknet.ObjectPlayerMoveMessage{
			// Build-103 A0A8A0 -> A14C80 uses an exact point plus facing
			// target (0x101), not object-follow (0x40). The server owns
			// WaitForNearGoal stopping; native desired/allowed distances are zero.
			ObjectID: objectID, GoalFlags: 0x101,
			GoalPosition: goal, Facing: direction(source, target),
			TargetPosition: target, TargetObjectID: targetObjectID,
		},
		raknet.LocomotionUnreliableMessage{
			ObjectID: objectID, GoalPosition: goal,
		},
	}, "boundedStrafe")
}

func ProjectilePursuitRedirect(
	objectID uint32, sourcePosition game.Vec3, targetObjectID uint32,
	targetPosition game.Vec3, stopDistance float32,
) ([][]byte, error) {
	return pursuitRedirect(
		objectID, sourcePosition, targetObjectID, targetPosition, stopDistance, true,
	)
}

func pursuitRedirect(
	objectID uint32, sourcePosition game.Vec3, targetObjectID uint32,
	targetPosition game.Vec3, stopDistance float32, isProjectile bool,
) ([][]byte, error) {
	if objectID == 0 || targetObjectID == 0 || stopDistance <= 0 ||
		math.IsNaN(float64(stopDistance)) ||
		math.IsInf(float64(stopDistance), 0) ||
		!isFiniteVec3(sourcePosition) || !isFiniteVec3(targetPosition) {
		return nil, errors.New("npc pursuit redirect invalid")
	}
	source := vector(sourcePosition)
	target := vector(targetPosition)
	if isProjectile {
		goal := pursuitGoal(source, target, stopDistance)
		return marshalMessages([]raknet.ApplicationMessage{
			raknet.ObjectPlayerMoveMessage{
				ObjectID: objectID, GoalFlags: 0x01, GoalPosition: goal,
			},
			raknet.LocomotionUnreliableMessage{
				ObjectID: objectID, GoalPosition: goal,
			},
		}, "projectilePursuitRedirect")
	}
	return marshalMessages([]raknet.ApplicationMessage{
		raknet.LocomotionUpdateContractMessage{
			ObjectID:   objectID,
			Locomotion: raknet.LocomotionReflection{GoalPosition: &target},
		},
		raknet.ObjectPlayerMoveMessage{
			ObjectID: objectID, GoalFlags: 0x41, GoalPosition: target,
			Facing:              direction(source, target),
			AllowedStopDistance: stopDistance,
			DesiredStopDistance: stopDistance,
			TargetPosition:      target, TargetObjectID: targetObjectID,
		},
	}, "pursuitRedirect")
}

func pursuitGoal(
	source raknet.Vector3, target raknet.Vector3, stopDistance float32,
) raknet.Vector3 {
	deltaX := source.X - target.X
	deltaY := source.Y - target.Y
	deltaZ := source.Z - target.Z
	distance := float32(math.Sqrt(float64(
		deltaX*deltaX + deltaY*deltaY + deltaZ*deltaZ,
	)))
	if distance <= stopDistance || distance == 0 {
		return source
	}
	ratio := stopDistance / distance
	return raknet.Vector3{
		X: target.X + deltaX*ratio,
		Y: target.Y + deltaY*ratio,
		Z: target.Z + deltaZ*ratio,
	}
}

func PursuitProgress(
	progress []zonenpc.PursuitProgress, targetObjectID uint32,
) ([][]byte, error) {
	if targetObjectID == 0 {
		return nil, errors.New("npc pursuit progress target invalid")
	}
	packets := make([][]byte, 0, len(progress)*2)
	for index, step := range progress {
		if step.ObjectID == 0 || step.StopDistance <= 0 ||
			math.IsNaN(float64(step.StopDistance)) ||
			math.IsInf(float64(step.StopDistance), 0) ||
			!isFiniteVec3(step.Position) ||
			!isFiniteVec3(step.TargetPosition) {
			return nil, fmt.Errorf("pursuitProgress[%d]: invalid", index)
		}
		source := vector(step.Position)
		target := vector(step.TargetPosition)
		goal := pursuitGoal(source, target, step.StopDistance)
		stepPackets, err := marshalMessages([]raknet.ApplicationMessage{
			raknet.ObjectPositionUpdateMessage{
				ObjectID: step.ObjectID, PositionX: source.X,
				PositionY: source.Y, PositionZ: source.Z,
			},
			raknet.ObjectPlayerMoveMessage{
				ObjectID: step.ObjectID, GoalFlags: 0x41,
				GoalPosition: goal, Facing: direction(source, target),
				AllowedStopDistance: step.StopDistance,
				DesiredStopDistance: step.StopDistance,
				TargetPosition:      target,
				TargetObjectID:      targetObjectID,
			},
		}, "pursuitProgress")
		if err != nil {
			return nil, fmt.Errorf("pursuitProgress[%d]: %w", index, err)
		}
		packets = append(packets, stepPackets...)
	}
	return packets, nil
}

func FirstAggro(plan zonenpc.FirstActionPlan, timestamp uint64) ([][]byte, error) {
	packets, err := firstAggro(plan, timestamp, plan.Profile.FirstAggroCinematicDuration, true)
	if err != nil {
		return nil, fmt.Errorf("aggroMarshal: %w", err)
	}
	return packets, nil
}

func firstAggro(plan zonenpc.FirstActionPlan, timestamp uint64, cameraDuration time.Duration, isRevealPending bool) ([][]byte, error) {
	if plan.ObjectID == 0 || plan.TargetObjectID == 0 ||
		!isFiniteVec3(plan.SourcePosition) ||
		!plan.Profile.IsFirstAggroDurationKnown {
		return nil, errors.New("npc first aggro invalid")
	}
	source := vector(plan.SourcePosition)
	messages := make([]raknet.ApplicationMessage, 0, 6)
	if cameraDuration > 0 {
		messages = append(messages, raknet.NewCinematicMessage(
			cameraDuration, vector(plan.IntroductionFocus()),
			plan.Profile.FirstAggroCinematicRadius,
		))
	}
	isDelayedReveal := plan.Profile.FirstAggroRevealDelay > 0
	isCinematic := plan.Profile.FirstAggroCinematicDuration > 0
	targetObjectID := plan.TargetObjectID
	attackerCount := uint32(1)
	if isDelayedReveal || isCinematic {
		targetObjectID = 0
		attackerCount = 0
	}
	messages = append(messages,
		actionVisibility(plan.ObjectID, source, plan.Profile.FirstAggroRevealDelay <= 0 || !isRevealPending,
			plan.Profile.IsNativeOrbitControlled),
		raknet.AgentBlackboardUpdateMessage{
			ObjectID: plan.ObjectID, TargetID: targetObjectID,
			IsInCombat: !isDelayedReveal && !isCinematic,
			// Chunk301 makes the owned mode-5 drone non-targetable;
			// entering combat must not reverse that authored state.
			IsTargetable:  !isDelayedReveal && !isCinematic && !plan.Profile.IsNativeOrbitControlled,
			AttackerCount: attackerCount,
		},
	)
	if isDelayedReveal && isRevealPending && plan.Profile.FirstAggroIdleState != 0 {
		messages = append(messages, raknet.SetAnimationStateMessage{
			ObjectID: plan.ObjectID, State: plan.Profile.FirstAggroIdleState, Timestamp: timestamp, Scale: 1,
		})
	}
	turn := attackTurn(plan.FirstAggroFacingPlan())
	if plan.Profile.FirstAggroAnimationName == "shadowboss_onaggro" ||
		plan.Profile.FirstAggroAnimationName == "ctd_boss_tc_aggro" {
		// TurnToFace(..., true): build 103 sub_A0A800 adds 0x800 to the
		// captured-point goal produced by sub_A15610.
		turn.GoalFlags |= 0x800
	}
	messages = append(messages, turn)
	if plan.Profile.FirstAggroRevealDelay <= 0 && plan.Profile.FirstAggroAnimationDelay <= 0 && plan.Profile.FirstAggroAnimationName != "" {
		messages = append(messages, raknet.SetAnimationStateMessage{
			ObjectID:  plan.ObjectID,
			State:     util.HashID(plan.Profile.FirstAggroAnimationName),
			Timestamp: timestamp, Scale: 1,
		})
	}
	if plan.Profile.FirstAggroEffectName != "" &&
		plan.Profile.FirstAggroEffectDelay <= 0 && !plan.Profile.IsIntroductionAttachment() {
		messages = append(messages, firstAggroEffectMessage(plan.Profile.FirstAggroEffectName, source))
	}
	packets, err := marshalMessages(messages, "firstAggro")
	if err != nil {
		return nil, fmt.Errorf("firstAggroEncode: %w", err)
	}
	if plan.Profile.FirstAggroAbilityName != "FirstAggro_Lowblow" {
		return packets, nil
	}
	// Lowblow waits for the current locomotion goal after Wander stops.
	// Reconcile the accepted stopped pose ahead of the turn and animation.
	stoppedPackets, err := StopAtPose(plan.ObjectID, plan.SourcePosition, plan.SourceFacing)
	if err != nil {
		return nil, fmt.Errorf("lowblowStop: %w", err)
	}
	return append(stoppedPackets, packets...), nil
}

func FirstAggroEffect(plan zonenpc.FirstActionPlan) ([][]byte, error) {
	if plan.ObjectID == 0 || !isFiniteVec3(plan.SourcePosition) ||
		plan.Profile.FirstAggroEffectName == "" ||
		plan.Profile.FirstAggroEffectDelay <= 0 {
		return nil, errors.New("npc first aggro effect invalid")
	}
	source := vector(plan.SourcePosition)
	return marshalMessages([]raknet.ApplicationMessage{
		firstAggroEffectMessage(plan.Profile.FirstAggroEffectName, source),
	}, "firstAggroEffect")
}

func firstAggroEffectMessage(effectName string, position raknet.Vector3) raknet.ApplicationMessage {
	effectID := util.HashID(effectName)
	switch effectName {
	case "black_hole_effect", "shadow_lob_impact_spawn_creature":
		return raknet.ServerEventContractMessage{SimpleSwarmEffectID: &effectID, Position: &position}
	default:
		return raknet.PositionedEffectMessage{Asset: effectID, Position: position}
	}
}

func FirstAggroReveal(plan zonenpc.FirstActionPlan, timestamp uint64) ([][]byte, error) {
	if plan.ObjectID == 0 || !isFiniteVec3(plan.SourcePosition) ||
		plan.Profile.FirstAggroRevealDelay <= 0 ||
		plan.Profile.FirstAggroAnimationName == "" {
		return nil, errors.New("npc first aggro reveal invalid")
	}
	source := vector(plan.SourcePosition)
	beforeReveal := actionVisibility(plan.ObjectID, source, true, plan.Profile.IsNativeOrbitControlled)
	if plan.Profile.FirstAggroAnimationName == "shadowboss_onaggro" {
		// Build 103's mover can overwrite a reflected position. Reset it while hidden.
		facing := plan.FirstAggroFacingPlan().TargetPosition.Sub(plan.SourcePosition)
		beforeReveal = raknet.ObjectTeleportMessage{
			ObjectID: plan.ObjectID, Position: source, Orientation: FacingOrientation(facing),
		}
	}
	return marshalMessages([]raknet.ApplicationMessage{
		beforeReveal,
		actionVisibility(plan.ObjectID, source, true, plan.Profile.IsNativeOrbitControlled),
		raknet.SetAnimationStateMessage{
			ObjectID:  plan.ObjectID,
			State:     util.HashID(plan.Profile.FirstAggroAnimationName),
			Timestamp: timestamp, Scale: 1,
		},
		raknet.AgentBlackboardUpdateMessage{
			ObjectID: plan.ObjectID, TargetID: 0,
			IsInCombat: false, IsTargetable: false, AttackerCount: 0,
		},
	}, "firstAggroReveal")
}

func FirstAggroActivate(plan zonenpc.FirstActionPlan) ([][]byte, error) {
	if plan.ObjectID == 0 || plan.TargetObjectID == 0 ||
		!isFiniteVec3(plan.SourcePosition) ||
		(plan.Profile.FirstAggroRevealDelay <= 0 && plan.Profile.FirstAggroCinematicDuration <= 0) {
		return nil, errors.New("npc first aggro activation invalid")
	}
	source := vector(plan.SourcePosition)
	messages := make([]raknet.ApplicationMessage, 0, 4)
	if !plan.Profile.IsNativeOrbitControlled {
		messages = append(messages, raknet.ObjectPositionUpdateMessage{
			ObjectID: plan.ObjectID, PositionX: source.X, PositionY: source.Y, PositionZ: source.Z})
	}
	messages = append(messages,
		raknet.ObjectPlayerMoveMessage{
			ObjectID: plan.ObjectID, GoalFlags: 0x20, GoalPosition: source,
		},
		raknet.LocomotionUnreliableMessage{
			ObjectID: plan.ObjectID, GoalPosition: source,
		},
		raknet.AgentBlackboardUpdateMessage{
			ObjectID: plan.ObjectID, TargetID: plan.TargetObjectID,
			IsInCombat: true, IsTargetable: !plan.Profile.IsNativeOrbitControlled, AttackerCount: 1,
		},
	)
	return marshalMessages(messages, "firstAggroActivate")
}

func AttackStart(plan zonenpc.AttackPlan, timestamp uint64) ([][]byte, error) {
	if plan.SourceObjectID == 0 || plan.TargetObjectID == 0 ||
		plan.Profile.AnimationName == "" {
		return nil, errors.New("npc attack start invalid")
	}
	source := vector(plan.SourcePosition)
	messages := make([]raknet.ApplicationMessage, 0, 3)
	if !plan.Profile.IsNativeOrbitControlled {
		messages = append(messages, raknet.ObjectPositionUpdateMessage{
			ObjectID: plan.SourceObjectID, PositionX: source.X,
			PositionY: source.Y, PositionZ: source.Z,
		})
	}
	messages = append(messages, attackTurn(plan))
	if plan.CastAnimationDelay <= 0 {
		scale := plan.Profile.AnimationScale
		if scale <= 0 {
			scale = 1
		}
		messages = append(messages, raknet.SetAnimationStateMessage{
			ObjectID: plan.SourceObjectID, State: util.HashID(plan.Profile.AnimationName),
			Timestamp: timestamp, Scale: scale,
		})
	}
	if plan.Profile.AbilityName == "CitadelBasicRanged_Bolt" ||
		plan.Profile.AbilityName == "CitadelSpecificFour_Bolt" {
		// These profiles have no separate first-aggro presentation. Their
		// animation reset must return to combat idle rather than dormancy.
		messages = append([]raknet.ApplicationMessage{raknet.AgentBlackboardUpdateMessage{
			ObjectID: plan.SourceObjectID, TargetID: plan.TargetObjectID,
			IsInCombat: true, IsTargetable: true, AttackerCount: 1,
			Stealth: uint8(plan.Profile.StealthType),
		}}, messages...)
	}
	return marshalMessages(messages, "attackStart")
}

func MovementStop(objectID uint32, position game.Vec3) ([][]byte, error) {
	if objectID == 0 || !isFiniteVec3(position) {
		return nil, errors.New("npc movement stop invalid")
	}
	source := vector(position)
	return marshalMessages([]raknet.ApplicationMessage{
		raknet.ObjectUpdateMessage{
			ObjectID: objectID, PositionX: position.X,
			PositionY: position.Y, PositionZ: position.Z,
			IsVisible: true,
		},
		raknet.ObjectPlayerMoveMessage{
			ObjectID: objectID, GoalFlags: 0x20, GoalPosition: source,
		},
	}, "movementStop")
}

func MovementGoalUpdate(objectID uint32, goalPosition game.Vec3) ([]byte, error) {
	if objectID == 0 || !isFiniteVec3(goalPosition) {
		return nil, errors.New("npc movement goal update invalid")
	}
	goal := vector(goalPosition)
	packet, err := raknet.MarshalApplication(raknet.LocomotionUnreliableMessage{
		ObjectID: objectID, GoalPosition: goal,
	})
	if err != nil {
		return nil, fmt.Errorf("movementGoalUpdateMarshal: %w", err)
	}
	return packet, nil
}

func ProjectileGoalUpdate(
	objectID uint32, sourcePosition game.Vec3, targetPosition game.Vec3,
	stopDistance float32,
) ([]byte, error) {
	if objectID == 0 || stopDistance <= 0 ||
		math.IsNaN(float64(stopDistance)) ||
		math.IsInf(float64(stopDistance), 0) ||
		!isFiniteVec3(sourcePosition) || !isFiniteVec3(targetPosition) {
		return nil, errors.New("npc projectile goal update invalid")
	}
	goal := pursuitGoal(
		vector(sourcePosition), vector(targetPosition), stopDistance,
	)
	packet, err := MovementGoalUpdate(
		objectID, game.Vec3{X: goal.X, Y: goal.Y, Z: goal.Z},
	)
	if err != nil {
		return nil, fmt.Errorf("projectileGoalUpdate: %w", err)
	}
	return packet, nil
}

func StationaryCastStart(
	plan zonenpc.AttackPlan, timestamp uint64,
) ([][]byte, error) {
	if plan.SourceObjectID == 0 || plan.Profile.AnimationName == "" ||
		!isFiniteVec3(plan.SourcePosition) {
		return nil, errors.New("npc stationary cast start invalid")
	}
	source := vector(plan.SourcePosition)
	return marshalMessages([]raknet.ApplicationMessage{
		raknet.ObjectPositionUpdateMessage{
			ObjectID: plan.SourceObjectID, PositionX: source.X,
			PositionY: source.Y, PositionZ: source.Z,
		},
		raknet.ObjectPlayerMoveMessage{
			ObjectID: plan.SourceObjectID, GoalFlags: 0x20,
			GoalPosition: source,
		},
		raknet.LocomotionUnreliableMessage{
			ObjectID: plan.SourceObjectID, GoalPosition: source,
		},
		raknet.SetAnimationStateMessage{
			ObjectID:  plan.SourceObjectID,
			State:     util.HashID(plan.Profile.AnimationName),
			Timestamp: timestamp, Scale: 1,
		},
	}, "stationaryCastStart")
}

// InterruptForShock stops the current presentation without changing visibility or teleporting the actor.
func InterruptForShock(objectID uint32, position game.Vec3, timestamp uint64) ([][]byte, error) {
	if objectID == 0 || !isFiniteVec3(position) {
		return nil, errors.New("npc shock interruption invalid")
	}
	return marshalMessages([]raknet.ApplicationMessage{
		raknet.ObjectPlayerMoveMessage{ObjectID: objectID, GoalFlags: 0x20, GoalPosition: vector(position)},
		raknet.SetAnimationStateMessage{ObjectID: objectID, Timestamp: timestamp, Scale: 1},
	}, "shockInterrupt")
}

func CancelAction(
	objectID uint32, position game.Vec3, timestamp uint64,
) ([][]byte, error) {
	if objectID == 0 || !isFiniteVec3(position) {
		return nil, errors.New("npc action cancellation invalid")
	}
	source := vector(position)
	return marshalMessages([]raknet.ApplicationMessage{
		raknet.ObjectUpdateMessage{
			ObjectID: objectID, PositionX: position.X,
			PositionY: position.Y, PositionZ: position.Z,
			IsVisible: true,
		},
		raknet.ObjectPlayerMoveMessage{
			ObjectID: objectID, GoalFlags: 0x20, GoalPosition: source,
		},
		raknet.SetAnimationStateMessage{
			ObjectID: objectID, Timestamp: timestamp, Scale: 1,
		},
	}, "cancelAction")
}

func CancelActions(
	npcs []zonenpc.Snapshot, timestamp uint64,
) ([][]byte, error) {
	packets := make([][]byte, 0, len(npcs)*3)
	for index, npc := range npcs {
		if !npc.IsActionStarted {
			continue
		}
		currentPackets, err := CancelAction(
			npc.Plan.ObjectID, npc.Plan.Position, timestamp,
		)
		if err != nil {
			return nil, fmt.Errorf("cancelActions[%d]: %w", index, err)
		}
		packets = append(packets, currentPackets...)
	}
	return packets, nil
}

func ChannelImpact(plan zonenpc.AttackPlan) ([]byte, error) {
	if plan.SourceObjectID == 0 || plan.TargetObjectID == 0 ||
		plan.Profile.TargetEffectName == "" {
		return nil, errors.New("npc channel impact invalid")
	}
	packet, err := raknet.MarshalApplication(raknet.ObjectEffectMessage{
		Asset:    util.HashID(plan.Profile.TargetEffectName),
		ObjectID: plan.TargetObjectID, AttackerID: plan.SourceObjectID,
	})
	if err != nil {
		return nil, fmt.Errorf("channelImpactMarshal: %w", err)
	}
	return packet, nil
}

func AttackImpact(plan zonenpc.AttackPlan) ([]byte, error) {
	if plan.SourceObjectID == 0 || plan.TargetObjectID == 0 ||
		plan.Profile.ImpactEffectName == "" {
		return nil, errors.New("npc attack impact invalid")
	}
	// Build 103 FastSwipe notifies only the victim. A vertical facing can make the effect rotation singular.
	if plan.Profile.AbilityName == "FastSwipe" {
		packet, err := raknet.MarshalApplication(raknet.ObjectPresentationMessage{
			Asset: util.HashID(plan.Profile.ImpactEffectName), ObjectID: plan.TargetObjectID,
		})
		if err != nil {
			return nil, fmt.Errorf("fastSwipeImpact: %w", err)
		}
		return packet, nil
	}
	facing := plan.TargetPosition.Sub(plan.SourcePosition)
	if distance := facing.Length(); distance > 0 {
		facing = facing.Scale(1 / distance)
	}
	packet, err := raknet.MarshalApplication(raknet.ObjectEffectMessage{
		Asset:    util.HashID(plan.Profile.ImpactEffectName),
		ObjectID: plan.TargetObjectID, AttackerID: plan.SourceObjectID,
		Facing: vector(facing),
	})
	if err != nil {
		return nil, fmt.Errorf("attackImpactMarshal: %w", err)
	}
	return packet, nil
}

func BeamEffect(plan zonenpc.AttackPlan) ([]byte, error) {
	if plan.SourceObjectID == 0 || plan.TargetObjectID == 0 ||
		plan.Profile.TrailEffectName == "" {
		return nil, errors.New("npc beam effect invalid")
	}
	packet, err := raknet.MarshalApplication(raknet.ChainedEffectMessage{
		Asset:    util.HashID(plan.Profile.TrailEffectName),
		ObjectID: plan.SourceObjectID, SecondaryObjectID: plan.TargetObjectID,
	})
	if err != nil {
		return nil, fmt.Errorf("beamEffectMarshal: %w", err)
	}
	return packet, nil
}

func CryosBossChainStart(plan zonenpc.AttackPlan) ([][]byte, error) {
	if plan.SourceObjectID == 0 || plan.TargetObjectID == 0 ||
		plan.Profile.TargetEffectName == "" {
		return nil, errors.New("npc Cryos boss chain start invalid")
	}
	return marshalMessages([]raknet.ApplicationMessage{
		raknet.AttachedEffectMessage{
			Slot: 1, IsForceAttached: true,
			Asset:    util.HashID(plan.Profile.TargetEffectName),
			ObjectID: plan.SourceObjectID, SecondaryObjectID: plan.TargetObjectID,
		},
	}, "cryosBossChainStart")
}

func CryosBossChainEnd(plan zonenpc.AttackPlan) ([][]byte, error) {
	if plan.SourceObjectID == 0 || plan.TargetObjectID == 0 {
		return nil, errors.New("npc Cryos boss chain end invalid")
	}
	return marshalMessages([]raknet.ApplicationMessage{
		raknet.AttachedEffectMessage{
			Slot: 1, ObjectID: plan.SourceObjectID,
			IsRemovalRequested: true,
		},
	}, "cryosBossChainEnd")
}

const twinLaserEndpointNounName = "SweepingBeamMarker.Noun"

func TwinLaserStart(
	plan zonenpc.AttackPlan, endpointObjectID uint32, timestamp uint64,
) ([][]byte, error) {
	packets, err := TwinLaserPairStart(plan, [2]uint32{endpointObjectID, endpointObjectID},
		[2]game.Vec3{plan.TargetPosition, plan.TargetPosition}, timestamp)
	if err != nil {
		return nil, fmt.Errorf("twinStart: %w", err)
	}
	return packets, nil
}

func TwinLaserPairStart(plan zonenpc.AttackPlan, endpointIDs [2]uint32,
	positions [2]game.Vec3, timestamp uint64,
) ([][]byte, error) {
	endpointObjectID := endpointIDs[0]
	if !isFiniteVec3(positions[0]) || !isFiniteVec3(positions[1]) {
		return nil, errors.New("npc twin laser endpoints invalid")
	}
	profile := plan.Profile
	if plan.SourceObjectID == 0 || plan.TargetObjectID == 0 ||
		endpointObjectID == 0 || endpointIDs[1] == 0 ||
		profile.LoopAnimationName == "" || profile.TrailEffectName == "" ||
		profile.SecondaryTrailEffectName == "" || profile.SourceEffectName == "" ||
		profile.SecondarySourceEffectName == "" || profile.GroundEffectName == "" ||
		!isFiniteVec3(plan.TargetPosition) {
		return nil, errors.New("npc twin laser start invalid")
	}
	createPacket, err := raknet.MarshalApplication(raknet.ObjectCreateMessage{
		ObjectID: endpointObjectID, Noun: util.HashID(twinLaserEndpointNounName),
		PositionX: positions[0].X, PositionY: positions[0].Y,
		PositionZ: positions[0].Z, Scale: 1,
		OwnerID: plan.SourceObjectID, IsCollisionEnabled: false,
	})
	if err != nil {
		return nil, fmt.Errorf("twinLaserEndpointCreate: %w", err)
	}
	effectPackets, err := marshalMessages([]raknet.ApplicationMessage{
		raknet.SetAnimationStateMessage{
			ObjectID: plan.SourceObjectID,
			State:    util.HashID(profile.LoopAnimationName), Timestamp: timestamp, Scale: 1,
		},
		raknet.AttachedEffectMessage{
			Slot: 1, IsForceAttached: true,
			Asset:    util.HashID(profile.TrailEffectName),
			ObjectID: plan.SourceObjectID, SecondaryObjectID: endpointObjectID,
		},
		raknet.AttachedEffectMessage{
			Slot: 2, IsForceAttached: true,
			Asset:    util.HashID(profile.SecondaryTrailEffectName),
			ObjectID: plan.SourceObjectID, SecondaryObjectID: endpointIDs[1],
		},
		raknet.AttachedEffectMessage{
			Slot: 3, IsForceAttached: true,
			Asset: util.HashID(profile.SourceEffectName), ObjectID: plan.SourceObjectID,
			SecondaryObjectID: endpointObjectID,
		},
		raknet.AttachedEffectMessage{
			Slot: 4, IsForceAttached: true,
			Asset:    util.HashID(profile.SecondarySourceEffectName),
			ObjectID: plan.SourceObjectID, SecondaryObjectID: endpointIDs[1],
		},
		raknet.AttachedEffectMessage{
			Slot: 1, IsForceAttached: true, Asset: util.HashID(profile.GroundEffectName),
			ObjectID: endpointObjectID,
		},
	}, "twinLaserStart")
	if err != nil {
		return nil, fmt.Errorf("twinLaserEffects: %w", err)
	}
	packets := [][]byte{createPacket}
	if endpointIDs[1] != endpointObjectID {
		secondPackets, secondErr := marshalMessages([]raknet.ApplicationMessage{
			raknet.ObjectCreateMessage{ObjectID: endpointIDs[1], Noun: util.HashID(twinLaserEndpointNounName),
				PositionX: positions[1].X, PositionY: positions[1].Y, PositionZ: positions[1].Z,
				Scale: 1, OwnerID: plan.SourceObjectID, IsCollisionEnabled: false},
			raknet.AttachedEffectMessage{Slot: 1, ObjectID: endpointIDs[1], IsForceAttached: true,
				Asset: util.HashID(profile.GroundEffectName)},
		}, "twinLaserSecond")
		if secondErr != nil {
			return nil, fmt.Errorf("twinLaserPair: %w", secondErr)
		}
		packets = append(packets, secondPackets...)
	}
	return append(packets, effectPackets...), nil
}

func TwinLaserEnd(
	plan zonenpc.AttackPlan, endpointObjectID uint32, timestamp uint64,
) ([][]byte, error) {
	return TwinLaserCleanup(plan, endpointObjectID, timestamp, true)
}

// TwinLaserCleanup always removes the cast-owned endpoint. Retired casts must
// not clear slots or overwrite the animation of a newer attack on the source.
func TwinLaserCleanup(
	plan zonenpc.AttackPlan, endpointObjectID uint32, timestamp uint64, isSourceCurrent bool,
) ([][]byte, error) {
	packets, err := twinLaserCleanup(plan, endpointObjectID, timestamp, isSourceCurrent, true)
	if err != nil {
		return nil, fmt.Errorf("twinCleanup: %w", err)
	}
	return packets, nil
}

// TwinLaserSweepCleanup preserves the end animation begun during the sweep.
func TwinLaserSweepCleanup(plan zonenpc.AttackPlan, endpointObjectID uint32,
	timestamp uint64, isSourceCurrent bool,
) ([][]byte, error) {
	packets, err := twinLaserCleanup(plan, endpointObjectID, timestamp, isSourceCurrent, false)
	if err != nil {
		return nil, fmt.Errorf("sweepCleanup: %w", err)
	}
	return packets, nil
}

func twinLaserCleanup(plan zonenpc.AttackPlan, endpointObjectID uint32,
	timestamp uint64, isSourceCurrent bool, isAnimationRequired bool,
) ([][]byte, error) {
	if plan.SourceObjectID == 0 || plan.TargetObjectID == 0 ||
		endpointObjectID == 0 ||
		plan.Profile.EndAnimationName == "" {
		return nil, errors.New("npc twin laser end invalid")
	}
	if !isSourceCurrent {
		return marshalMessages([]raknet.ApplicationMessage{
			raknet.AttachedEffectMessage{
				Slot: 1, ObjectID: endpointObjectID,
				IsRemovalRequested: true, IsHardStop: true,
			},
			raknet.ObjectDeleteMessage{ObjectID: []uint32{endpointObjectID}},
		}, "twinLaserRetired")
	}
	messages := []raknet.ApplicationMessage{
		raknet.AttachedEffectMessage{
			Slot: 1, ObjectID: plan.SourceObjectID,
			IsRemovalRequested: true, IsHardStop: true,
		},
		raknet.AttachedEffectMessage{
			Slot: 2, ObjectID: plan.SourceObjectID,
			IsRemovalRequested: true, IsHardStop: true,
		},
		raknet.AttachedEffectMessage{
			Slot: 3, ObjectID: plan.SourceObjectID,
			IsRemovalRequested: true, IsHardStop: true,
		},
		raknet.AttachedEffectMessage{
			Slot: 4, ObjectID: plan.SourceObjectID,
			IsRemovalRequested: true, IsHardStop: true,
		},
		raknet.AttachedEffectMessage{
			Slot: 1, ObjectID: endpointObjectID,
			IsRemovalRequested: true, IsHardStop: true,
		},
	}
	if isAnimationRequired {
		messages = append(messages, raknet.SetAnimationStateMessage{
			ObjectID: plan.SourceObjectID,
			State:    util.HashID(plan.Profile.EndAnimationName), Timestamp: timestamp, Scale: 1,
		})
	}
	messages = append(messages, raknet.ObjectDeleteMessage{ObjectID: []uint32{endpointObjectID}})
	return marshalMessages(messages, "twinLaserEnd")
}

func CopterLinkEffect(
	objectID uint32, secondaryObjectID uint32, slot uint8,
	effectName string, isRemovalRequested bool,
) ([]byte, error) {
	if objectID == 0 || (!isRemovalRequested &&
		(secondaryObjectID == 0 || effectName == "")) {
		return nil, errors.New("npc copter link effect invalid")
	}
	message := raknet.AttachedEffectMessage{
		Slot: slot + 1, ObjectID: objectID,
		SecondaryObjectID:  secondaryObjectID,
		IsRemovalRequested: isRemovalRequested,
		IsHardStop:         isRemovalRequested,
	}
	if !isRemovalRequested {
		message.Asset = util.HashID(effectName)
		message.IsForceAttached = true
	}
	packet, err := raknet.MarshalApplication(message)
	if err != nil {
		return nil, fmt.Errorf("copterLinkEffectMarshal: %w", err)
	}
	return packet, nil
}

func VoltroidEffect(
	objectID uint32, secondaryObjectID uint32, slot uint8,
	effectName string, isRemovalRequested bool,
) ([]byte, error) {
	if objectID == 0 || (!isRemovalRequested && effectName == "") {
		return nil, errors.New("npc voltroid effect invalid")
	}
	message := raknet.AttachedEffectMessage{
		Slot: slot + 1, ObjectID: objectID,
		SecondaryObjectID:  secondaryObjectID,
		IsRemovalRequested: isRemovalRequested,
		IsHardStop:         isRemovalRequested,
	}
	if !isRemovalRequested {
		message.Asset = util.HashID(effectName)
		message.IsForceAttached = true
	}
	packet, err := raknet.MarshalApplication(message)
	if err != nil {
		return nil, fmt.Errorf("voltroidEffectMarshal: %w", err)
	}
	return packet, nil
}

func AnimationState(
	objectID uint32, animationName string, timestamp uint64,
) ([]byte, error) {
	if objectID == 0 || animationName == "" {
		return nil, errors.New("npc animation state invalid")
	}
	packet, err := AnimationStateID(objectID, util.HashID(animationName), timestamp)
	if err != nil {
		return nil, fmt.Errorf("animationStateName: %w", err)
	}
	return packet, nil
}

func AnimationStateID(objectID uint32, state uint32, timestamp uint64) ([]byte, error) {
	if objectID == 0 || state == 0 {
		return nil, errors.New("npc animation state invalid")
	}
	packet, err := raknet.MarshalApplication(raknet.SetAnimationStateMessage{
		ObjectID: objectID, State: state,
		Timestamp: timestamp, Scale: 1,
	})
	if err != nil {
		return nil, fmt.Errorf("animationStateMarshal: %w", err)
	}
	return packet, nil
}

func ResetAnimation(objectID uint32, timestamp uint64) ([]byte, error) {
	if objectID == 0 {
		return nil, errors.New("npc animation reset invalid")
	}
	packet, err := raknet.MarshalApplication(raknet.SetAnimationStateMessage{
		ObjectID: objectID, Timestamp: timestamp, Scale: 1,
	})
	if err != nil {
		return nil, fmt.Errorf("animationResetMarshal: %w", err)
	}
	return packet, nil
}

func Position(objectID uint32, position game.Vec3) ([]byte, error) {
	if objectID == 0 || !isFiniteVec3(position) {
		return nil, errors.New("npc position invalid")
	}
	packet, err := raknet.MarshalApplication(raknet.ObjectPositionUpdateMessage{
		ObjectID: objectID, PositionX: position.X,
		PositionY: position.Y, PositionZ: position.Z,
	})
	if err != nil {
		return nil, fmt.Errorf("positionMarshal: %w", err)
	}
	return packet, nil
}

func StealthReveal(
	objectID uint32, position game.Vec3, effectName string,
) ([][]byte, error) {
	if objectID == 0 || effectName == "" || !isFiniteVec3(position) {
		return nil, errors.New("npc stealth reveal invalid")
	}
	return marshalMessages([]raknet.ApplicationMessage{
		raknet.ObjectEffectMessage{
			Asset: util.HashID(effectName), ObjectID: objectID,
		},
		raknet.ObjectUpdateMessage{
			ObjectID: objectID, PositionX: position.X,
			PositionY: position.Y, PositionZ: position.Z,
			IsVisible: true,
		},
	}, "stealthReveal")
}

func StealthState(
	objectID uint32, stealthType game.StealthType,
) ([]byte, error) {
	if objectID == 0 {
		return nil, errors.New("npc stealth state invalid")
	}
	packet, err := raknet.MarshalApplication(raknet.AgentStealthMessage{
		ObjectID: objectID, Stealth: uint8(stealthType),
	})
	if err != nil {
		return nil, fmt.Errorf("stealthStateMarshal: %w", err)
	}
	return packet, nil
}

func ChargeupEffect(
	objectID uint32, effectName string, isRemovalRequested bool,
) ([]byte, error) {
	if objectID == 0 || effectName == "" {
		return nil, errors.New("npc chargeup effect invalid")
	}
	message := raknet.AttachedEffectMessage{
		Slot: 1, ObjectID: objectID,
		IsRemovalRequested: isRemovalRequested,
		IsHardStop:         isRemovalRequested,
	}
	if !isRemovalRequested {
		message.Asset = util.HashID(effectName)
		message.IsForceAttached = true
	}
	packet, err := raknet.MarshalApplication(message)
	if err != nil {
		return nil, fmt.Errorf("chargeupEffectMarshal: %w", err)
	}
	return packet, nil
}

func ResurrectionCast(
	sourceObjectID uint32, targetObjectID uint32,
	profile zonenpc.ActionProfile, timestamp uint64,
) ([][]byte, error) {
	if sourceObjectID == 0 || targetObjectID == 0 ||
		profile.AnimationName == "" ||
		(profile.TrailEffectName == "" && profile.TargetEffectName == "") {
		return nil, errors.New("npc resurrection cast invalid")
	}
	messages := []raknet.ApplicationMessage{
		raknet.SetAnimationStateMessage{
			ObjectID: sourceObjectID, State: util.HashID(profile.AnimationName),
			Timestamp: timestamp, Scale: 1,
		},
	}
	if profile.TrailEffectName != "" {
		messages = append(messages, raknet.ObjectEffectMessage{
			Asset:    util.HashID(profile.TrailEffectName),
			ObjectID: sourceObjectID, AttackerID: sourceObjectID,
		})
	}
	if profile.TargetEffectName != "" {
		messages = append(messages, raknet.ObjectEffectMessage{
			Asset:    util.HashID(profile.TargetEffectName),
			ObjectID: targetObjectID, AttackerID: sourceObjectID,
		})
	}
	return marshalMessages(messages, "resurrectionCast")
}

func ResurrectionState(target zonenpc.Snapshot) ([][]byte, error) {
	if target.Plan.ObjectID == 0 || target.HitPoint <= 0 {
		return nil, errors.New("npc resurrection state invalid")
	}
	return marshalMessages([]raknet.ApplicationMessage{
		raknet.CombatantDataDeltaMessage{
			ObjectID: target.Plan.ObjectID, HitPoints: target.HitPoint,
			IsHitPointChanged: true,
		},
		raknet.ObjectCollisionUpdateMessage{
			ObjectID: target.Plan.ObjectID, IsCollisionEnabled: true,
		},
		raknet.AgentBlackboardUpdateMessage{
			ObjectID: target.Plan.ObjectID, TargetID: target.TargetObjectID,
			IsInCombat:    zonenpc.IsCombatMovementState(target.Plan, target.TargetObjectID),
			IsTargetable:  target.Plan.NPCProfile.IsTargetable,
			AttackerCount: 1,
		},
	}, "resurrectionState")
}

func ResurrectionHit(
	sourceObjectID uint32, target zonenpc.Snapshot,
	profile zonenpc.ActionProfile,
) ([][]byte, error) {
	if sourceObjectID == 0 || profile.ImpactEffectName == "" {
		return nil, errors.New("npc resurrection hit invalid")
	}
	packets, err := ResurrectionState(target)
	if err != nil {
		return nil, fmt.Errorf("resurrectionHitState: %w", err)
	}
	effectPacket, err := raknet.MarshalApplication(raknet.ObjectEffectMessage{
		Asset: util.HashID(profile.ImpactEffectName), ObjectID: target.Plan.ObjectID,
		AttackerID: sourceObjectID,
	})
	if err != nil {
		return nil, fmt.Errorf("resurrectionHitEffect: %w", err)
	}
	return append(packets, effectPacket), nil
}

func HealCast(
	sourceObjectID uint32, target zonenpc.Snapshot,
	profile zonenpc.ActionProfile, timestamp uint64,
) ([][]byte, error) {
	if sourceObjectID == 0 || target.Plan.ObjectID == 0 ||
		profile.AnimationName == "" || profile.TargetEffectName == "" {
		return nil, errors.New("npc heal cast invalid")
	}
	return marshalMessages([]raknet.ApplicationMessage{
		raknet.SetAnimationStateMessage{
			ObjectID: sourceObjectID, State: util.HashID(profile.AnimationName),
			Timestamp: timestamp, Scale: 1,
		},
		raknet.ObjectEffectMessage{
			Asset:    util.HashID(profile.TargetEffectName),
			ObjectID: target.Plan.ObjectID, AttackerID: sourceObjectID,
		},
	}, "healCast")
}

func HealHit(
	sourceObjectID uint32, target zonenpc.Snapshot, healedAmount float32,
	profile zonenpc.ActionProfile,
) ([][]byte, error) {
	if sourceObjectID == 0 || target.Plan.ObjectID == 0 || target.HitPoint <= 0 ||
		healedAmount <= 0 || profile.ImpactEffectName == "" {
		return nil, errors.New("npc heal hit invalid")
	}
	previousHitPoint := target.HitPoint - healedAmount
	integerChange := int32(target.HitPoint) - int32(previousHitPoint)
	return marshalMessages([]raknet.ApplicationMessage{
		raknet.ObjectEffectMessage{
			Asset:    util.HashID(profile.ImpactEffectName),
			ObjectID: target.Plan.ObjectID, AttackerID: sourceObjectID,
		},
		raknet.DamageCombatEventMessage{
			Flags: 0x0002, DeltaHealth: -healedAmount,
			TargetID: target.Plan.ObjectID, SourceID: sourceObjectID,
			IntegerHPChange: -integerChange,
		},
		raknet.CombatantDataDeltaMessage{
			ObjectID: target.Plan.ObjectID, HitPoints: target.HitPoint,
			IsHitPointChanged: true,
		},
	}, "healHit")
}

func RootedHealStart(
	sourceObjectID uint32, profile zonenpc.ActionProfile, timestamp uint64,
) ([][]byte, error) {
	if sourceObjectID == 0 || profile.LoopAnimationName == "" ||
		profile.TrailEffectName == "" {
		return nil, errors.New("npc rooted heal start invalid")
	}
	return marshalMessages([]raknet.ApplicationMessage{
		raknet.SetAnimationStateMessage{
			ObjectID: sourceObjectID, State: util.HashID(profile.LoopAnimationName),
			Timestamp: timestamp, Scale: 1,
		},
		raknet.AttachedEffectMessage{
			Slot: 16, IsForceAttached: true,
			Asset: util.HashID(profile.TrailEffectName), ObjectID: sourceObjectID,
		},
	}, "rootedHealStart")
}

func RootedHealStop(sourceObjectID uint32) ([][]byte, error) {
	if sourceObjectID == 0 {
		return nil, errors.New("npc rooted heal stop invalid")
	}
	// RootedHeal's client Tick and Deactivate both remove auraEffect.
	return marshalMessages([]raknet.ApplicationMessage{
		raknet.AttachedEffectMessage{
			Slot: 16, ObjectID: sourceObjectID,
			IsRemovalRequested: true, IsHardStop: true,
		},
	}, "rootedHealStop")
}

func HealDelta(
	sourceObjectID uint32, target zonenpc.Snapshot, healedAmount float32,
) ([][]byte, error) {
	return HealDeltaWithCritical(sourceObjectID, target, healedAmount, false)
}

func HealDeltaWithCritical(
	sourceObjectID uint32, target zonenpc.Snapshot, healedAmount float32, isCritical bool,
) ([][]byte, error) {
	if sourceObjectID == 0 || target.Plan.ObjectID == 0 || target.HitPoint <= 0 ||
		healedAmount <= 0 {
		return nil, errors.New("npc heal delta invalid")
	}
	previousHitPoint := target.HitPoint - healedAmount
	integerChange := int32(target.HitPoint) - int32(previousHitPoint)
	flags := uint16(0x0002)
	if isCritical {
		flags |= 0x0008
	}
	return marshalMessages([]raknet.ApplicationMessage{
		raknet.DamageCombatEventMessage{
			Flags: flags, DeltaHealth: -healedAmount,
			TargetID: target.Plan.ObjectID, SourceID: sourceObjectID,
			IntegerHPChange: -integerChange,
		},
		raknet.CombatantDataDeltaMessage{
			ObjectID: target.Plan.ObjectID, HitPoints: target.HitPoint,
			IsHitPointChanged: true,
		},
	}, "healDelta")
}

func OozeGrowthCast(
	sourceObjectID uint32, targetObjectID uint32, position game.Vec3,
	profile zonenpc.ActionProfile, timestamp uint64,
) ([][]byte, error) {
	if sourceObjectID == 0 || targetObjectID == 0 ||
		!isFiniteVec3(position) || profile.AnimationName == "" {
		return nil, errors.New("npc ooze growth cast invalid")
	}
	return marshalMessages([]raknet.ApplicationMessage{
		raknet.ObjectPlayerMoveMessage{
			ObjectID: sourceObjectID, GoalFlags: 0x20, GoalPosition: vector(position),
		},
		raknet.ObjectUpdateMessage{
			ObjectID: sourceObjectID, PositionX: position.X,
			PositionY: position.Y, PositionZ: position.Z, IsVisible: true,
		},
		raknet.SetAnimationStateMessage{
			ObjectID: sourceObjectID, State: util.HashID(profile.AnimationName),
			Timestamp: timestamp, Scale: 1,
		},
	}, "oozeGrowthCast")
}

func ChargeStart(
	plan zonenpc.AttackPlan, timestamp uint64,
) ([][]byte, error) {
	if plan.SourceObjectID == 0 || plan.TargetObjectID == 0 ||
		plan.Profile.AnimationName == "" {
		return nil, errors.New("npc charge start invalid")
	}
	messages := []raknet.ApplicationMessage{
		attackTurn(plan),
		raknet.SetAnimationStateMessage{
			ObjectID: plan.SourceObjectID, State: util.HashID(plan.Profile.AnimationName),
			Timestamp: timestamp, Scale: 1,
		},
	}
	if plan.Profile.TrailEffectName != "" && plan.Profile.AbilityName != "CryosBasicCharge" {
		messages = append(messages, raknet.ObjectEffectMessage{
			Asset:    util.HashID(plan.Profile.TrailEffectName),
			ObjectID: plan.SourceObjectID, AttackerID: plan.SourceObjectID,
		})
	}
	if plan.Profile.StealthType != 0 {
		messages = append(messages, raknet.AgentStealthMessage{
			ObjectID: plan.SourceObjectID,
		})
	}
	return marshalMessages(messages, "chargeStart")
}

// ChargeMovementSpeed publishes the authored additive attribute modifier;
// native locomotion multiplies its combat speed by 1 + attribute 48.
func ChargeMovementSpeed(objectID uint32, movementSpeedBuff float32) ([][]byte, error) {
	if objectID == 0 || math.IsNaN(float64(movementSpeedBuff)) ||
		math.IsInf(float64(movementSpeedBuff), 0) {
		return nil, errors.New("npc charge movement speed invalid")
	}
	return marshalMessages([]raknet.ApplicationMessage{
		raknet.AttributeDataUpdateMessage{
			ObjectID: objectID, Value: map[uint8]float32{48: movementSpeedBuff},
		},
	}, "chargeSpeed")
}

func ChargeMovementState(
	objectID uint32, movementSpeedBuff float32, stealthType game.StealthType,
	isNavCollisionDisabled bool,
) ([][]byte, error) {
	// Preserve the locomotion agent. ObjectUpdate field 17 toggles the whole
	// physics/navigation object, not the authored SetNavCollision avoidance.
	// SetNavCollision(false) writes object+644 (sub_A03CC0), the same byte
	// reflected by field 20's setter sub_A1C5D0.
	if objectID == 0 || math.IsNaN(float64(movementSpeedBuff)) ||
		math.IsInf(float64(movementSpeedBuff), 0) {
		return nil, errors.New("npc charge movement state invalid")
	}
	return marshalMessages([]raknet.ApplicationMessage{
		raknet.ObjectUpdateContractMessage{
			ObjectID: objectID,
			Object:   raknet.ObjectReflection{IsRepulsionDisabled: &isNavCollisionDisabled},
		},
		raknet.AttributeDataUpdateMessage{
			ObjectID: objectID, Value: map[uint8]float32{48: movementSpeedBuff},
		},
		raknet.AgentStealthMessage{
			ObjectID: objectID, Stealth: uint8(stealthType),
		},
	}, "chargeMovementState")
}

func ChargeRelax(
	objectID uint32, animationName string, timestamp uint64,
) ([]byte, error) {
	return AnimationState(objectID, animationName, timestamp)
}

func ChargeCleanup(
	objectID uint32, position game.Vec3, facing game.Vec3,
) ([][]byte, error) {
	if objectID == 0 || !isFiniteVec3(position) ||
		!isFiniteVec3(facing) || facing.Length() <= 0 {
		return nil, errors.New("npc charge cleanup invalid")
	}
	positionVector := vector(position)
	facingVector := vector(facing.Scale(1 / facing.Length()))
	return marshalMessages([]raknet.ApplicationMessage{
		raknet.ObjectPlayerMoveMessage{
			ObjectID: objectID, GoalFlags: 0x06,
			GoalPosition: positionVector, Facing: facingVector,
		},
	}, "chargeCleanup")
}

func AttackHit(
	plan zonenpc.AttackPlan, result zonenpc.AttackResult, hitPoint float32,
) ([][]byte, error) {
	if result.Damage <= 0 || hitPoint < 0 {
		return nil, errors.New("npc attack hit invalid")
	}
	flags := uint16(0x0001)
	if hitPoint == 0 {
		flags |= 0x0004
	}
	if result.IsCritical {
		flags |= 0x0008
	}
	packets, err := marshalMessages([]raknet.ApplicationMessage{
		raknet.DamageCombatEventMessage{
			Flags: flags, DeltaHealth: result.Damage,
			TargetID: plan.TargetObjectID, SourceID: plan.SourceObjectID,
			IntegerHPChange: -int32(result.Damage),
		},
		raknet.CombatantDataDeltaMessage{
			ObjectID: plan.TargetObjectID, HitPoints: hitPoint,
			IsHitPointChanged: true,
		},
	}, "attackHit")
	if err != nil {
		return nil, fmt.Errorf("attackHitMessages: %w", err)
	}
	return packets, nil
}

func PositionedEffect(effectName string, position game.Vec3) ([]byte, error) {
	return DirectedPositionedEffect(effectName, position, game.Vec3{})
}

func DirectedPositionedEffect(effectName string, position, facing game.Vec3) ([]byte, error) {
	if effectName == "" || !isFiniteVec3(position) || !isFiniteVec3(facing) {
		return nil, errors.New("npc positioned effect invalid")
	}
	packet, err := raknet.MarshalApplication(raknet.PositionedEffectMessage{
		Asset: util.HashID(effectName), Position: vector(position), Facing: vector(facing),
	})
	if err != nil {
		return nil, fmt.Errorf("positionedEffectMarshal: %w", err)
	}
	return packet, nil
}

func DeathDetonation(objectID uint32, effectName string) ([]byte, error) {
	if objectID == 0 || effectName == "" {
		return nil, errors.New("npc death detonation invalid")
	}
	packet, err := raknet.MarshalApplication(raknet.ObjectEffectMessage{
		Asset: util.HashID(effectName), ObjectID: objectID, AttackerID: objectID,
	})
	if err != nil {
		return nil, fmt.Errorf("deathDetonationMarshal: %w", err)
	}
	return packet, nil
}

func ModifierCreate(
	plan zonenpc.AttackPlan, instanceID uint32, timestamp uint64,
) ([]byte, error) {
	if plan.SourceObjectID == 0 || plan.TargetObjectID == 0 || instanceID == 0 ||
		plan.Profile.ModifierName == "" || plan.Profile.ModifierDuration <= 0 {
		return nil, errors.New("npc modifier create invalid")
	}
	packet, err := effectraknet.ModifierCreate(effectraknet.ModifierCreateRequest{
		SourceObjectID: plan.SourceObjectID,
		TargetObjectID: plan.TargetObjectID,
		ModifierID:     plan.Profile.ModifierGUID(),
		InstanceID:     instanceID,
		Duration:       plan.Profile.ModifierDuration,
		Timestamp:      timestamp,
	})
	if err != nil {
		return nil, fmt.Errorf("modifierCreate: %w", err)
	}
	return packet, nil
}

func marshalMessages(
	messages []raknet.ApplicationMessage, operation string,
) ([][]byte, error) {
	packets := make([][]byte, 0, len(messages))
	for index, message := range messages {
		move, isMove := message.(raknet.ObjectPlayerMoveMessage)
		isPartialGoalNeeded := isMove && (move.GoalFlags&0x01 != 0 ||
			move.GoalFlags == 0x42 || move.GoalFlags == 0x102 || move.GoalFlags == 0x06)
		if isPartialGoalNeeded {
			// Remote movement in native 103 consumes component+340, while
			// 5393D0 (0x91) updates only the ultimate goal at component+328.
			// Initialize the partial goal before movement or a turn starts.
			// Reflection preserves the ultimate goal, unlike goal-only 0x95.
			goalPacket, err := raknet.MarshalApplication(raknet.LocomotionUpdateContractMessage{
				ObjectID:   move.ObjectID,
				Locomotion: raknet.LocomotionReflection{PartialGoalPosition: &move.GoalPosition},
			})
			if err != nil {
				return nil, fmt.Errorf("%sPartialGoal[%d]: %w", operation, index, err)
			}
			packets = append(packets, goalPacket)
		}
		packet, err := raknet.MarshalApplication(message)
		if err != nil {
			return nil, fmt.Errorf("%sMarshal[%d]: %w", operation, index, err)
		}
		packets = append(packets, packet)
	}
	return packets, nil
}

func vector(position game.Vec3) raknet.Vector3 {
	return raknet.Vector3{X: position.X, Y: position.Y, Z: position.Z}
}

func direction(start raknet.Vector3, end raknet.Vector3) raknet.Vector3 {
	x := end.X - start.X
	y := end.Y - start.Y
	z := end.Z - start.Z
	length := float32(math.Sqrt(float64(x*x + y*y + z*z)))
	if length == 0 {
		return raknet.Vector3{X: 1}
	}
	return raknet.Vector3{X: x / length, Y: y / length, Z: z / length}
}

func isFiniteVec3(position game.Vec3) bool {
	return !math.IsNaN(float64(position.X)) && !math.IsInf(float64(position.X), 0) &&
		!math.IsNaN(float64(position.Y)) && !math.IsInf(float64(position.Y), 0) &&
		!math.IsNaN(float64(position.Z)) && !math.IsInf(float64(position.Z), 0)
}
