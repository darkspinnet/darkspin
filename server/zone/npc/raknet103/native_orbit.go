package raknet103

import (
	"errors"
	"fmt"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

func actionVisibility(objectID uint32, source raknet.Vector3, isVisible, isNativeOrbit bool) raknet.ApplicationMessage {
	if isNativeOrbit {
		// Build 103 A2F2F0 initializes its radial vector from the actor pose.
		// A height-adjusted server forecast written before that first update
		// is normalized again and adds OrbitDef.Height a second time.
		return raknet.ObjectUpdateContractMessage{ObjectID: objectID,
			Object: raknet.ObjectReflection{IsVisible: &isVisible}}
	}
	return raknet.ObjectUpdateMessage{ObjectID: objectID,
		PositionX: source.X, PositionY: source.Y, PositionZ: source.Z, IsVisible: isVisible}
}

// ActionMovementStop preserves the existing stop presentation while leaving
// native-owned orbit poses to their installed movement backend.
func ActionMovementStop(objectID uint32, position game.Vec3, profile zonenpc.ActionProfile) ([][]byte, error) {
	if !profile.IsNativeOrbitControlled {
		packets, err := MovementStop(objectID, position)
		if err != nil {
			return nil, fmt.Errorf("actionStop: %w", err)
		}
		return packets, nil
	}
	if objectID == 0 || !isFiniteVec3(position) {
		return nil, errors.New("native orbit stop invalid")
	}
	source := vector(position)
	packets, err := marshalMessages([]raknet.ApplicationMessage{
		actionVisibility(objectID, source, true, true),
		raknet.ObjectPlayerMoveMessage{ObjectID: objectID, GoalFlags: 0x20, GoalPosition: source},
	}, "nativeOrbitStop")
	if err != nil {
		return nil, fmt.Errorf("orbitStop: %w", err)
	}
	return packets, nil
}
