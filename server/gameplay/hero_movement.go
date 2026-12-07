package gameplay

import (
	"fmt"
	"sync/atomic"
	"time"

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
	nonCombatSpeed, combatSpeed := creature.MovementSpeeds()
	haste := timeRavagerMovementBonus(e.passiveAuraRecipients[passiveAuraRecipient{
		objectID: e.deployedObjectID, aura: timeRavagerHasteRecipient,
	}])
	return nonCombatSpeed + haste, combatSpeed + haste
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

func timeRavagerMovementBonus(status passiveAuraStatus) float32 {
	if status.sourceObjectID == 0 {
		return 0
	}
	if status.rank >= 3 {
		return 0.12
	}
	return 0.06
}

func (e gameplayPeerSession) retimePassiveAuraMovement(at time.Time) error {
	if e.playerMotion == nil || e.heroCharge != nil || e.heroQuantumBlink != nil || e.isKnockbackActive(at) ||
		e.isEnemyFearActive(at) || e.isEnemyRootActive(at) || e.isEnemyStunActive(at) ||
		e.isEnemySleepActive(at) || e.isSleepingCloudActive(at) {
		return nil
	}
	motion := e.playerMotion.Snapshot().Movement()
	if !motion.IsMoving {
		return nil
	}
	increase := max(float32(-0.9), e.passiveMovementIncrease()+e.enemyMovementSpeedBuff())
	speed := e.heroMovementSpeed() * (1 + increase)
	if speed == motion.Speed {
		return nil
	}
	err := e.playerMotion.SetSpeed(at, speed)
	if err != nil {
		return fmt.Errorf("auraSpeed: %w", err)
	}
	return nil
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
