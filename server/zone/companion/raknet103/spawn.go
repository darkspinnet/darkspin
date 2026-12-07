package raknet103

import (
	"errors"
	"fmt"
	"math"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
	zonehero "github.com/darkspinnet/darkspin/server/zone/hero"
)

type SpawnRequest struct {
	ActorTeam     uint8
	ObjectID      uint32
	OwnerObjectID uint32
	Intent        sim.CompanionSpawnIntent
	Mirror        zonecompanion.MirroredAttributes
	Position      game.Vec3
	OwnerPosition game.Vec3
}

func Spawn(req SpawnRequest) ([][]byte, error) {
	if req.ObjectID == 0 || req.OwnerObjectID == 0 || req.OwnerObjectID >= zonehero.FirstSharedObjectID() ||
		req.Intent.NounName == "" || req.Intent.SpawnEffectID == 0 ||
		req.Intent.SpawnAbilityID == 0 || req.Intent.BurrowModifierID == 0 ||
		!isFinitePosition(req.Position) || !isFinitePosition(req.OwnerPosition) {
		return nil, errors.New("companion spawn invalid")
	}
	ownerPosition := raknet.Vector3(req.OwnerPosition)
	actorTeam := req.ActorTeam
	if actorTeam == 0 {
		actorTeam = 1
	}
	createPackets, err := Create(raknet.ObjectCreateMessage{
		ObjectID: req.ObjectID, Noun: util.HashID(req.Intent.NounName),
		PositionX: req.Position.X, PositionY: req.Position.Y,
		PositionZ: req.Position.Z, Scale: 1, Team: actorTeam,
		OwnerID: req.OwnerObjectID, IsCollisionEnabled: true,
	})
	if err != nil {
		return nil, fmt.Errorf("spawnCreate: %w", err)
	}
	attributePacket, err := raknet.MarshalApplication(
		raknet.AttributeDataUpdateMessage{
			ObjectID: req.ObjectID,
			Value: AttributesWithMirror(map[uint8]float32{
				11: zonecompanion.CompatibilityMovementSpeed,
				12: zonecompanion.CompatibilityMovementSpeed,
				48: 0,
			}, req.Mirror),
		},
	)
	if err != nil {
		return nil, fmt.Errorf("spawnAttribute: %w", err)
	}
	effectPacket, err := raknet.MarshalApplication(raknet.ServerEventContractMessage{
		SimpleSwarmEffectID: &req.Intent.SpawnEffectID, Position: &ownerPosition,
	})
	if err != nil {
		return nil, fmt.Errorf("spawnEffect: %w", err)
	}
	packets := append([][]byte{effectPacket}, createPackets...)
	packets = append(packets, attributePacket)
	if req.Mirror.IsMirrored {
		healthPacket, healthErr := raknet.MarshalApplication(raknet.CombatantDataDeltaMessage{
			ObjectID: req.ObjectID, HitPoints: req.Mirror.MaximumHitPoint, IsHitPointChanged: true,
		})
		if healthErr != nil {
			return nil, fmt.Errorf("spawnHealth: %w", healthErr)
		}
		packets = append(packets, healthPacket)
	}
	return packets, nil
}

func isFinitePosition(position game.Vec3) bool {
	return !math.IsNaN(float64(position.X)) &&
		!math.IsInf(float64(position.X), 0) &&
		!math.IsNaN(float64(position.Y)) &&
		!math.IsInf(float64(position.Y), 0) &&
		!math.IsNaN(float64(position.Z)) &&
		!math.IsInf(float64(position.Z), 0)
}
