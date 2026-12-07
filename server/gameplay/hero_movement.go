package gameplay

import (
	"fmt"
	"sync/atomic"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zonehero "github.com/darkspinnet/darkspin/server/zone/hero"
)

// Movement updates and the scheduled end share the same cast lifetime.
type heroChargeMovement struct {
	objectID uint32
	increase float32
	isEnded  atomic.Bool
}

func (e *heroChargeMovement) end() {
	if e != nil {
		e.isEnded.Store(true)
	}
}

func (e *heroChargeMovement) bonus(objectID uint32) float32 {
	if e == nil || e.objectID != objectID || e.isEnded.Load() {
		return 0
	}
	return e.increase
}

func (e gameplayPeerSession) chargeTravelSpeed(registry *gameplaySessionRegistry, definition sim.AbilityDefinition) float32 {
	if definition.Name == "PhantomCharge" {
		_, combatSpeed := e.heroMovementSpeeds()
		return combatSpeed * definition.MovementSpeedMultiplier
	}
	increase := registry.passiveMovementIncrease(e) + e.enemyMovementSpeedBuff() + definition.MovementSpeedMultiplier
	return e.heroMovementSpeed() * max(float32(0.1), 1+increase)
}

func (e gameplayPeerSession) heroMovementSpeeds() (float32, float32) {
	creature := game.GameplayCreature{}
	if e.deployedCreatureIndex < uint32(len(e.binding.Creatures)) {
		creature = e.binding.Creatures[e.deployedCreatureIndex]
	}
	return creature.MovementSpeeds()
}

func (e gameplayPeerSession) heroMovementSpeed() float32 {
	nonCombatSpeed, combatSpeed := e.heroMovementSpeeds()
	if e.binding.Mode == game.ModeArena {
		return combatSpeed
	}
	// Use the same authoritative combat flag reflected to the client.
	if e.zone != nil {
		for _, state := range e.zone.HeroCombatStates() {
			if state.ObjectID == e.deployedObjectID && state.IsInCombat {
				return combatSpeed
			}
		}
	}
	return nonCombatSpeed
}

func (e gameplayPeerSession) chargeMovementPacket(registry *gameplaySessionRegistry, objectID uint32) ([]byte, error) {
	bonus := float32(0)
	if objectID == e.deployedObjectID {
		bonus = registry.passiveMovementIncrease(e) + e.enemyMovementSpeedBuff() + e.chargeMovement.bonus(objectID)
	} else {
		for index, creature := range e.binding.Creatures {
			if zonehero.ObjectID(e.binding.Slot, uint32(index)) == objectID {
				bonus = creature.PassiveMovementIncrease
				break
			}
		}
	}
	packet, err := raknet.MarshalApplication(raknet.AttributeDataUpdateMessage{
		ObjectID: objectID, Value: map[uint8]float32{48: bonus},
	})
	if err != nil {
		return nil, fmt.Errorf("chargeSpeedBuff: %w", err)
	}
	return packet, nil
}
