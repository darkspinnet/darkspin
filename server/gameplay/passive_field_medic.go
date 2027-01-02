package gameplay

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
	companionraknet "github.com/darkspinnet/darkspin/server/zone/companion/raknet103"
)

func (e *gameplayPeerSession) spawnFieldMedicDrone(
	program *Programs, objectID uint32,
) ([][]byte, error) {
	if e == nil || e.zone == nil || e.zone.Companion() == nil || objectID == 0 ||
		e.deployedObjectID == 0 || e.deployedCreatureIndex >= uint32(len(e.binding.Creatures)) ||
		!e.hasActivePassive(util.HashID("FieldMedicPassive"), time.Now()) {
		return nil, errors.New("field medic drone owner unavailable")
	}
	stalePackets, err := e.stopFieldMedicDrone()
	if err != nil {
		return nil, fmt.Errorf("fieldMedicDroneStale: %w", err)
	}
	count := 1
	if e.isOverdriveActiveAt(time.Now()) {
		count = 3
	}
	packets := stalePackets
	for index := 0; index < count; index++ {
		if index > 0 {
			objectID, err = e.reserveCampaignProjectileIDs(1, 2000)
			if err != nil {
				return nil, e.rollbackFieldMedicDroneSpawn(fmt.Errorf("fieldMedicExtraID: %w", err))
			}
		}
		actorPackets, spawnErr := e.spawnFieldMedicDroneActor(program, e.zone.Companion(), objectID, index, count)
		if spawnErr != nil {
			return nil, e.rollbackFieldMedicDroneSpawn(fmt.Errorf("fieldMedicDroneActor: %w", spawnErr))
		}
		e.fieldMedicDroneObjectIDs = append(e.fieldMedicDroneObjectIDs, objectID)
		packets = append(packets, actorPackets...)
	}
	return packets, nil
}

func (e *gameplayPeerSession) rollbackFieldMedicDroneSpawn(spawnErr error) error {
	packets, cleanupErr := e.stopFieldMedicDrone()
	if cleanupErr != nil {
		return fmt.Errorf("fieldMedicSpawnCleanup: %w", errors.Join(spawnErr, cleanupErr))
	}
	if len(packets) > 0 {
		// Actor creation packets have not been returned to the transport yet.
		// Cleanup removes their server-owned companions without publication.
	}
	return fmt.Errorf("fieldMedicSpawn: %w", spawnErr)
}

func (e *gameplayPeerSession) syncFieldMedicDrones(program *Programs, now time.Time) ([][]byte, error) {
	if e == nil || e.deployedCreatureIndex >= uint32(len(e.binding.Creatures)) ||
		!e.hasActivePassive(util.HashID("FieldMedicPassive"), now) ||
		e.deployedHitPoint() <= 0 {
		return nil, nil
	}
	if len(e.fieldMedicDroneObjectIDs) > 0 {
		return nil, nil
	}
	objectID, err := e.reserveCampaignProjectileIDs(1, 2000)
	if err != nil {
		return nil, fmt.Errorf("fieldMedicSyncID: %w", err)
	}
	packets, err := e.spawnFieldMedicDrone(program, objectID)
	if err != nil {
		return nil, fmt.Errorf("fieldMedicSyncSpawn: %w", err)
	}
	return packets, nil
}

func (e *gameplayPeerSession) spawnFieldMedicDroneActor(
	program *Programs, companions *zonecompanion.Session, objectID uint32, index, count int,
) ([][]byte, error) {
	if e == nil || companions == nil ||
		objectID == 0 || e.deployedObjectID == 0 ||
		e.deployedCreatureIndex >= uint32(len(e.binding.Creatures)) {
		return nil, errors.New("field medic drone spawn unavailable")
	}
	hitPoint := program.NonPlayerHitPoint[util.HashID("SentryDrone")]
	if hitPoint <= 0 {
		hitPoint = 1
	}
	mirror := e.mirroredCompanionAttributes(program, util.HashID("SentryDrone.Noun"), hitPoint)
	hitPoint = mirror.MaximumHitPoint
	footprintRadius, err := program.FootprintRadius("SentryDrone.Noun")
	if err != nil || footprintRadius <= 0 {
		footprintRadius = 0.5
	}
	ownerPosition := game.Vec3(e.playerPosition)
	angle := 2 * math.Pi * float64(index) / float64(count)
	// Build 103 noun resource 6741 supplies the fallback for older content stores.
	orbit := zonecompanion.Orbit{Height: 3, Radius: 2, Speed: 3.5, UpdatedAt: time.Now(),
		Direction: game.Vec3{X: float32(math.Cos(angle)), Y: float32(math.Sin(angle))}}
	if definition, isFound := program.NounOrbitDefinition("SentryDrone.Noun"); isFound && definition.Radius > 0 {
		orbit.Height, orbit.Radius, orbit.Speed = definition.Height, definition.Radius, definition.Speed
	}
	position := ownerPosition.Add(orbit.Direction.Scale(orbit.Radius))
	position.Z += orbit.Height
	err = companions.Put(zonecompanion.Actor{
		UserID: e.binding.UserID, PeerGeneration: e.generation,
		ObjectID: objectID, OwnerObjectID: e.deployedObjectID,
		Noun:     util.HashID("SentryDrone.Noun"),
		Position: position, FootprintRadius: footprintRadius,
		HitPoint: hitPoint, MaximumHitPoint: hitPoint,
		MirroredAttributes: mirror,
		MovementSpeedBuff:  mirror.MovementSpeedBuff,
		Orbit:              orbit, IsFollowManaged: true,
		IsTargetable: false, IsCombatant: true, IsAbilityCooldown: true,
	})
	if err != nil {
		return nil, fmt.Errorf("fieldMedicDronePut: %w", err)
	}
	createPackets, err := companionraknet.CreateOrbit(raknet.ObjectCreateMessage{
		ObjectID: objectID, Noun: util.HashID("SentryDrone.Noun"),
		PositionX: position.X, PositionY: position.Y, PositionZ: position.Z,
		Scale: 1, Team: abilityActorTeam(*e), OwnerID: e.deployedObjectID,
		IsCollisionEnabled: true,
	}, orbit.Direction)
	if err != nil {
		companions.Remove(objectID)
		return nil, fmt.Errorf("fieldMedicDroneCreate: %w", err)
	}
	attributePacket, err := raknet.MarshalApplication(raknet.AttributeDataUpdateMessage{
		ObjectID: objectID,
		Value: companionraknet.AttributesWithMirror(map[uint8]float32{
			11: zonecompanion.CompatibilityMovementSpeed,
			12: zonecompanion.CompatibilityMovementSpeed,
			48: 0,
		}, mirror),
	})
	if err != nil {
		companions.Remove(objectID)
		return nil, fmt.Errorf("fieldMedicDroneAttribute: %w", err)
	}
	packets := createPackets
	packets = append(packets, attributePacket)
	return packets, nil
}

func (e gameplayPeerSession) fieldMedicOwnerPosition(at time.Time) (game.Vec3, error) {
	if e.playerMotion == nil {
		return game.Vec3(e.playerPosition), nil
	}
	position, err := e.playerMotion.SamplePosition(at)
	if err != nil {
		return game.Vec3{}, fmt.Errorf("orbitOwner: %w", err)
	}
	return game.Vec3(position), nil
}

func (e *gameplayPeerSession) retireOverdriveDrones(now time.Time) ([][]byte, error) {
	if len(e.fieldMedicDroneObjectIDs) <= 1 || e.isOverdriveActiveAt(now) ||
		e.deployedCreatureIndex >= uint32(len(e.binding.Creatures)) ||
		e.binding.Creatures[e.deployedCreatureIndex].PassiveAbility != util.HashID("FieldMedicPassive") ||
		e.zone == nil || e.zone.Companion() == nil {
		return nil, nil
	}
	// Keep the original orbit and let lasers already in flight finish normally.
	extraIDs := e.fieldMedicDroneObjectIDs[1:]
	packet, err := raknet.MarshalApplication(raknet.ObjectDeleteMessage{ObjectID: extraIDs})
	if err != nil {
		return nil, fmt.Errorf("overdriveDroneDelete: %w", err)
	}
	for _, id := range extraIDs {
		e.zone.Companion().Remove(id)
	}
	e.fieldMedicDroneObjectIDs = e.fieldMedicDroneObjectIDs[:1]
	return [][]byte{packet}, nil
}

func (e *gameplayPeerSession) stopFieldMedicDrone() ([][]byte, error) {
	if e == nil {
		return nil, nil
	}
	for _, attack := range e.fieldMedicDroneAttacks {
		attack.Stop()
	}
	e.fieldMedicDroneAttacks = nil
	objectIDs := append([]uint32(nil), e.fieldMedicDroneObjectIDs...)
	e.fieldMedicDroneObjectIDs = nil
	if e.zone != nil && e.zone.Companion() != nil {
		for _, companion := range e.zone.Companion().Snapshots() {
			if companion.UserID != e.binding.UserID ||
				companion.Noun != util.HashID("SentryDrone.Noun") {
				continue
			}
			isTracked := false
			for _, objectID := range objectIDs {
				isTracked = isTracked || objectID == companion.ObjectID
			}
			if !isTracked {
				objectIDs = append(objectIDs, companion.ObjectID)
			}
		}
		for _, objectID := range objectIDs {
			e.zone.Companion().Remove(objectID)
		}
	}
	if len(objectIDs) == 0 {
		return nil, nil
	}
	packet, err := raknet.MarshalApplication(raknet.ObjectDeleteMessage{
		ObjectID: objectIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("fieldMedicDroneDelete: %w", err)
	}
	return [][]byte{packet}, nil
}
