package raknet103

import (
	"errors"
	"fmt"
	"math"

	"github.com/darkspinnet/darkspin/server/raknet"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
)

func Follow(plans []zonecompanion.Follow) ([][]byte, error) {
	packets := make([][]byte, 0, len(plans)*3)
	for index, current := range plans {
		if current.ObjectID == 0 || current.OwnerObjectID == 0 ||
			(!current.IsExact && current.DesiredStopDistance <= 0) {
			return nil, fmt.Errorf("follow[%d]: invalid", index)
		}
		// TravelDuration and Revision belong to scheduled server arrival.
		goalPosition := current.Goal
		if current.IsWaypointKnown {
			goalPosition = current.Waypoint
		}
		facingX := goalPosition.X - current.Position.X
		facingY := goalPosition.Y - current.Position.Y
		facingZ := goalPosition.Z - current.Position.Z
		facingLength := float32(math.Sqrt(float64(
			facingX*facingX + facingY*facingY + facingZ*facingZ,
		)))
		if facingLength <= 0 && !current.IsWaypointKnown {
			return nil, fmt.Errorf("follow[%d]: zero direction", index)
		}
		goalFlags := uint32(0x41)
		targetID := current.OwnerObjectID
		stopDistance := current.DesiredStopDistance
		if current.IsWaypointKnown {
			goalFlags = 1
			targetID = 0
			stopDistance = 0
			if facingLength <= 0 {
				goalFlags = 0x20
				facingLength = 1
			}
		}
		if current.IsExact {
			// Build 103 MoveToPointExact (A147D0) sets goal flag 1.
			goalFlags = 1
			targetID = 0
		}
		baseline, baselineErr := followGoalBaseline(current)
		if baselineErr != nil {
			return nil, fmt.Errorf("followBaseline[%d]: %w", index, baselineErr)
		}
		movePacket, err := raknet.MarshalApplication(raknet.ObjectPlayerMoveMessage{
			ObjectID: current.ObjectID, GoalFlags: goalFlags,
			GoalPosition: raknet.Vector3{
				X: goalPosition.X, Y: goalPosition.Y, Z: goalPosition.Z,
			},
			Facing: raknet.Vector3{
				X: facingX / facingLength,
				Y: facingY / facingLength,
				Z: facingZ / facingLength,
			},
			AllowedStopDistance: stopDistance,
			DesiredStopDistance: stopDistance,
			TargetPosition: raknet.Vector3{
				X: goalPosition.X, Y: goalPosition.Y, Z: goalPosition.Z,
			},
			TargetObjectID: targetID,
		})
		if err != nil {
			return nil, fmt.Errorf("followMarshal[%d]: %w", index, err)
		}
		if len(movePacket) == 0 {
			return nil, errors.New("follow packet empty")
		}
		goal := raknet.Vector3{
			X: goalPosition.X, Y: goalPosition.Y, Z: goalPosition.Z,
		}
		correctionPacket, err := raknet.MarshalApplication(
			raknet.LocomotionUnreliableMessage{
				ObjectID: current.ObjectID, GoalPosition: goal,
			},
		)
		if err != nil {
			return nil, fmt.Errorf("followCorrectionMarshal[%d]: %w", index, err)
		}
		packets = append(packets, baseline, movePacket, correctionPacket)
	}
	return packets, nil
}

func followGoalBaseline(req zonecompanion.Follow) ([]byte, error) {
	// Native 103's reflected GoalPosition callback A14700 also initializes
	// component+352. Remote locomotion subtracts its distance to partial goal
	// +340 from the stop tolerance. The fixed move and unreliable goal write
	// +328/+340 directly; leaving +352 at zero reduces a valid tolerance to
	// zero. Retain the full goal here, including when a mesh waypoint follows.
	goal := raknet.Vector3(req.Goal)
	packet, err := raknet.MarshalApplication(raknet.LocomotionUpdateContractMessage{
		ObjectID: req.ObjectID, Locomotion: raknet.LocomotionReflection{GoalPosition: &goal},
	})
	if err != nil {
		return nil, fmt.Errorf("goalBaselineMarshal: %w", err)
	}
	return packet, nil
}

// FollowArrival publishes the server forecast position before retiring the goal.
// Position reflection updates the actor field, not the native mover's pose.
func FollowArrival(plan zonecompanion.Follow) ([][]byte, error) {
	if plan.ObjectID == 0 || plan.Revision == 0 {
		return nil, errors.New("companion follow arrival invalid")
	}
	position, err := raknet.MarshalApplication(raknet.ObjectUpdateMessage{
		ObjectID: plan.ObjectID, PositionX: plan.Destination.X,
		PositionY: plan.Destination.Y, PositionZ: plan.Destination.Z,
		IsVisible: true,
	})
	if err != nil {
		return nil, fmt.Errorf("arrivalPosition: %w", err)
	}
	stop, err := raknet.MarshalApplication(raknet.ObjectPlayerMoveMessage{
		ObjectID: plan.ObjectID, GoalFlags: 0x20,
		GoalPosition: raknet.Vector3(plan.Destination),
	})
	if err != nil {
		return nil, fmt.Errorf("arrivalStop: %w", err)
	}
	return [][]byte{position, stop}, nil
}

// FollowStop retires a goal without briefly rewriting the actor position.
// Build 103's mPosition reflection has no mover callback; 9EA1A0 restores the
// mover's physical position on its next update. Stopping does not establish
// agreement between that physical position and the server arrival forecast.
func FollowStop(plan zonecompanion.Follow) ([][]byte, error) {
	if plan.ObjectID == 0 || plan.Revision == 0 {
		return nil, errors.New("companion follow stop invalid")
	}
	stop, err := raknet.MarshalApplication(raknet.ObjectPlayerMoveMessage{
		ObjectID: plan.ObjectID, GoalFlags: 0x20,
		GoalPosition: raknet.Vector3(plan.Destination),
	})
	if err != nil {
		return nil, fmt.Errorf("followStopMarshal: %w", err)
	}
	return [][]byte{stop}, nil
}
