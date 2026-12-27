package raknet103

import (
	"errors"
	"fmt"
	"math"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	zonehorde "github.com/darkspinnet/darkspin/server/zone/horde"
)

func GateRepel(objectID uint32, contact zonehorde.GateContact, orientation raknet.Quaternion) ([][]byte, error) {
	if objectID == 0 || contact.MarkerID == 0 || contact.MarkerSetName == "" ||
		!isFinitePosition(contact.ContactPosition.X, contact.ContactPosition.Y, contact.ContactPosition.Z) ||
		!isFinitePosition(contact.ReturnPosition.X, contact.ReturnPosition.Y, contact.ReturnPosition.Z) {
		return nil, errors.New("gate repel invalid")
	}
	return gateRepelPackets(objectID, raknet.Vector3(contact.ContactPosition), raknet.Vector3(contact.ReturnPosition), orientation)
}

func CompanionGateRepel(objectID uint32, source raknet.Vector3, position raknet.Vector3, orientation raknet.Quaternion) ([][]byte, error) {
	if objectID == 0 || !isFinitePosition(source.X, source.Y, source.Z) ||
		!isFinitePosition(position.X, position.Y, position.Z) {
		return nil, errors.New("companion gate repel invalid")
	}
	return gateRepelPackets(objectID, source, position, orientation)
}

func gateRepelPackets(objectID uint32, source raknet.Vector3, position raknet.Vector3, orientation raknet.Quaternion) ([][]byte, error) {
	stopPacket, err := raknet.MarshalApplication(raknet.ObjectPlayerMoveMessage{
		ObjectID: objectID, GoalFlags: 0x20, GoalPosition: position,
	})
	if err != nil {
		return nil, fmt.Errorf("gateStopMarshal: %w", err)
	}
	teleportPacket, err := raknet.MarshalApplication(
		raknet.ObjectTeleportMessage{ObjectID: objectID, Position: position, Orientation: orientation},
	)
	if err != nil {
		return nil, fmt.Errorf("gateTeleportMarshal: %w", err)
	}
	return WithGateBeams(source, position, stopPacket, teleportPacket)
}

// WithGateBeams surrounds the actor's movement packets with the gate effects.
func WithGateBeams(source, position raknet.Vector3, movements ...[]byte) ([][]byte, error) {
	beamInID := util.HashID("character_teleport_beam_in_red")
	beamIn, err := raknet.MarshalApplication(raknet.ServerEventContractMessage{
		SimpleSwarmEffectID: &beamInID, Position: &source,
	})
	if err != nil {
		return nil, fmt.Errorf("gateBeamIn: %w", err)
	}
	beamOutID := util.HashID("character_teleport_beam_out_red")
	beamOut, err := raknet.MarshalApplication(raknet.ServerEventContractMessage{
		SimpleSwarmEffectID: &beamOutID, Position: &position,
	})
	if err != nil {
		return nil, fmt.Errorf("gateBeamOut: %w", err)
	}
	packets := append([][]byte{beamIn}, movements...)
	return append(packets, beamOut), nil
}

func isFinitePosition(coordinates ...float32) bool {
	for _, current := range coordinates {
		if math.IsNaN(float64(current)) || math.IsInf(float64(current), 0) {
			return false
		}
	}
	return true
}
