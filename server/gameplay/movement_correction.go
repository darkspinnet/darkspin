package gameplay

import (
	"errors"
	"fmt"
	"math"

	"github.com/darkspinnet/darkspin/server/raknet"
)

// marshalPlayerMovementCorrection reconciles rejected local prediction. Native
// 103's fixed move receiver (5393D0) can skip the controlling hero depending on
// local action state (4DFA10), so a fixed move is not a reliable owner correction.
// Reflection (539900) applies the stop to the owner; teleport (5392F0) resets
// physics and places the object, including the controlled hero's input pose.
func marshalPlayerMovementCorrection(
	objectID uint32, position raknet.Vector3, orientation raknet.Quaternion,
) ([][]byte, error) {
	if objectID == 0 || !isFiniteZonePosition(position) {
		return nil, errors.New("invalid movement correction")
	}
	if orientation.X == 0 && orientation.Y == 0 &&
		orientation.Z == 0 && orientation.W == 0 {
		orientation.W = 1
	}
	stopPacket, err := marshalReflectedPlayerStop(objectID, position)
	if err != nil {
		return nil, fmt.Errorf("correctionStop: %w", err)
	}
	placementPacket, err := raknet.MarshalApplication(raknet.ObjectTeleportMessage{
		ObjectID: objectID, Position: position, Orientation: orientation,
	})
	if err != nil {
		return nil, fmt.Errorf("correctionPlacement: %w", err)
	}
	return [][]byte{stopPacket, placementPacket}, nil
}

func marshalReflectedPlayerStop(objectID uint32, position raknet.Vector3) ([]byte, error) {
	if objectID == 0 || !isFiniteZonePosition(position) {
		return nil, errors.New("invalid player stop")
	}
	stopPacket, err := raknet.MarshalApplication(reflectedPlayerStop(objectID, position))
	if err != nil {
		return nil, fmt.Errorf("reflectedStop: %w", err)
	}
	return stopPacket, nil
}

func reflectedPlayerStop(objectID uint32, position raknet.Vector3) raknet.LocomotionUpdateContractMessage {
	goalFlags := uint32(0x20)
	targetObjectID := uint32(0)
	externalMotion := raknet.Vector3{}
	stopDistance := float32(0)
	return raknet.LocomotionUpdateContractMessage{
		ObjectID: objectID,
		Locomotion: raknet.LocomotionReflection{
			GoalFlags: &goalFlags, GoalPosition: &position,
			PartialGoalPosition: &position, TargetObjectID: &targetObjectID,
			ExternalLinearVelocity: &externalMotion, ExternalForce: &externalMotion,
			AllowedStopDistance: &stopDistance, DesiredStopDistance: &stopDistance,
		},
	}
}

// An accepted stop can retain the server pose when navigation rejects the
// reported client pose. Ordinary movement replies skip the owning hero, so
// reconcile a horizontal disagreement larger than its navigation footprint.
// Ignore the normal floor/render height difference between the two poses.
func marshalAcceptedPlayerStopCorrection(
	req raknet.ActionCommandData, position raknet.Vector3, navigationRadius float32,
) ([][]byte, error) {
	if req.Movement.GoalFlags&0x20 == 0 ||
		!isReportedZonePosition(req.Common.Position) || !isFiniteZonePosition(position) ||
		!(navigationRadius > 0) || math.IsInf(float64(navigationRadius), 0) {
		return nil, nil
	}
	deltaX := position.X - req.Common.Position.X
	deltaY := position.Y - req.Common.Position.Y
	if deltaX*deltaX+deltaY*deltaY <= navigationRadius*navigationRadius {
		return nil, nil
	}
	packets, err := marshalPlayerMovementCorrection(
		req.Common.ObjectID, position, req.Common.Orientation,
	)
	if err != nil {
		return nil, fmt.Errorf("acceptedStop: %w", err)
	}
	return packets, nil
}
