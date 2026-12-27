package raknet103

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	zonebarrier "github.com/darkspinnet/darkspin/server/zone/barrier"
)

// Create restores the settled state for a new reader of the world. Live
// Close and Open updates carry their actual animation timestamps separately.
func Create(plans []zonebarrier.Plan, state zonebarrier.State) ([][]byte, error) {
	publication, err := zonebarrier.CreatePublication(plans)
	if err != nil {
		return nil, fmt.Errorf("createPublication: %w", err)
	}
	packets := make([][]byte, 0, len(publication)*3)
	for index, object := range publication {
		isCollidable := state == zonebarrier.StateClosed || state == zonebarrier.StateInitial && object.IsCollisionEnabled
		createPacket, err := raknet.MarshalApplication(
			raknet.EnemyObjectCreateMessage{
				ObjectID: object.ObjectID, Noun: util.HashID(object.NounName), SourceMarkerID: plans[index].MarkerID(),
				Position: raknet.Vector3{
					X: object.Position.X, Y: object.Position.Y,
					Z: object.Position.Z,
				},
				Rotation: raknet.Vector3{
					X: object.Rotation.X, Y: object.Rotation.Y,
					Z: object.Rotation.Z,
				},
				Scale: object.Scale, IsCollidable: isCollidable,
			},
		)
		if err != nil {
			return nil, fmt.Errorf("createMarshal[%d]: %w", index, err)
		}
		updatePacket, err := raknet.MarshalApplication(
			raknet.ObjectUpdateMessage{
				ObjectID:  object.ObjectID,
				PositionX: object.Position.X, PositionY: object.Position.Y,
				PositionZ: object.Position.Z, IsVisible: object.IsVisible,
			},
		)
		if err != nil {
			return nil, fmt.Errorf("updateMarshal[%d]: %w", index, err)
		}
		packets = append(packets, createPacket, updatePacket)
		graphicsState := object.DefaultGraphicsState
		switch state {
		case zonebarrier.StateClosed:
			graphicsState = util.HashID("door closed")
		case zonebarrier.StateOpened:
			graphicsState = util.HashID("door opened")
		default:
			if graphicsState == 0 {
				graphicsState = util.HashID("default opened")
			}
		}
		statePacket, stateErr := raknet.MarshalApplication(raknet.SetObjectGFXStateMessage{
			ObjectID: object.ObjectID, State: graphicsState, Timestamp: 1,
		})
		if stateErr != nil {
			return nil, fmt.Errorf("stateMarshal[%d]: %w", index, stateErr)
		}
		packets = append(packets, statePacket)
	}
	return packets, nil
}

// Open mirrors build-103 OpenDoor (sub_A648D0): clear collision, then publish
// the authored "door opened" graphics state. Deleting the object skips its
// retraction animation entirely; the open placement remains until zone teardown.
func Open(plans []zonebarrier.Plan, timestamp uint64) ([][]byte, error) {
	packets, err := setClosed(plans, timestamp, false)
	if err != nil {
		return nil, fmt.Errorf("openBarrier: %w", err)
	}
	return packets, nil
}

func Close(plans []zonebarrier.Plan, timestamp uint64) ([][]byte, error) {
	packets, err := setClosed(plans, timestamp, true)
	if err != nil {
		return nil, fmt.Errorf("closeBarrier: %w", err)
	}
	return packets, nil
}

func setClosed(plans []zonebarrier.Plan, timestamp uint64, isClosed bool) ([][]byte, error) {
	objectIDs, err := zonebarrier.OpenPublication(plans)
	if err != nil {
		return nil, fmt.Errorf("barrierPublication: %w", err)
	}
	packets := make([][]byte, 0, len(objectIDs)*2)
	for index, objectID := range objectIDs {
		doorPackets, marshalErr := SetDoorState(objectID, isClosed, timestamp)
		if marshalErr != nil {
			return nil, fmt.Errorf("barrierMarshal[%d]: %w", index, marshalErr)
		}
		packets = append(packets, doorPackets...)
	}
	return packets, nil
}

func SetDoorState(objectID uint32, isClosed bool, timestamp uint64) ([][]byte, error) {
	state := "door opened"
	if isClosed {
		state = "door closed"
	}
	messages := []raknet.ApplicationMessage{
		raknet.ObjectCollisionUpdateMessage{ObjectID: objectID, IsCollisionEnabled: isClosed},
		raknet.SetObjectGFXStateMessage{
			ObjectID: objectID, State: util.HashID(state), Timestamp: timestamp,
		},
	}
	packets := make([][]byte, 0, len(messages))
	for index, message := range messages {
		packet, err := raknet.MarshalApplication(message)
		if err != nil {
			return nil, fmt.Errorf("doorMarshal[%d]: %w", index, err)
		}
		packets = append(packets, packet)
	}
	return packets, nil
}
