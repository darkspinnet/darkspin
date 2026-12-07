package raknet103

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/raknet"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
)

func AttributesWithMirror(attributes map[uint8]float32, mirror zonecompanion.MirroredAttributes) map[uint8]float32 {
	combatSpeed, isCombatSpeedSet := attributes[12]
	nonCombatSpeed, isNonCombatSpeedSet := attributes[11]
	// Burrowed summons intentionally publish zero speed until spawn release.
	isSpawnHeld := isCombatSpeedSet && isNonCombatSpeedSet && combatSpeed == 0 && nonCombatSpeed == 0
	if !isSpawnHeld {
		if mirror.NonCombatSpeed > 0 {
			attributes[11] = mirror.NonCombatSpeed
		}
		if mirror.CombatSpeed > 0 {
			attributes[12] = mirror.CombatSpeed
		}
	}
	if mirror.IsMirrored {
		attributes[0] = mirror.Strength
		attributes[1] = mirror.Dexterity
		attributes[2] = mirror.Mind
		attributes[4] = mirror.MaximumHitPoint
		attributes[7] = mirror.PhysicalDefense
		attributes[9] = mirror.EnergyDefense
		attributes[10] = mirror.CriticalRating
		attributes[48] = mirror.MovementSpeedBuff
	}
	return attributes
}

func MovementSpeed(actor zonecompanion.Actor) ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.AttributeDataUpdateMessage{
		ObjectID: actor.ObjectID,
		Value: map[uint8]float32{
			11: actor.NonCombatSpeed(zonecompanion.CompatibilityMovementSpeed),
			12: actor.CombatSpeed(zonecompanion.CompatibilityMovementSpeed),
		},
	})
	if err != nil {
		return nil, fmt.Errorf("companionSpeed: %w", err)
	}
	return packet, nil
}

func MirroredSpawnPackets(objectID uint32, hitPoint float32, mirror zonecompanion.MirroredAttributes) ([][]byte, error) {
	if !mirror.IsMirrored {
		return nil, nil
	}
	attributePacket, err := raknet.MarshalApplication(raknet.AttributeDataUpdateMessage{
		ObjectID: objectID, Value: AttributesWithMirror(make(map[uint8]float32), mirror),
	})
	if err != nil {
		return nil, fmt.Errorf("mirrorAttributes: %w", err)
	}
	healthPacket, err := raknet.MarshalApplication(raknet.CombatantDataDeltaMessage{
		ObjectID: objectID, HitPoints: hitPoint, IsHitPointChanged: true,
	})
	if err != nil {
		return nil, fmt.Errorf("mirrorHealth: %w", err)
	}
	return [][]byte{attributePacket, healthPacket}, nil
}
