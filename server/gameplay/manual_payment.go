package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
)

// Build 103 starts both clocks at activation and installs their deadlines at
// payment. The wire reports the remaining ability cooldown at payment time.
type manualAbilityPayment struct {
	abilityID              uint32
	key                    zoneability.CooldownKey
	manaCost               float32
	duration               time.Duration
	activation             time.Time
	sourceStart            uint64
	isManaClamped          bool
	isGlobalCooldownExempt bool
}

func (e manualAbilityPayment) pay(member *gameplayPeerSession, at time.Time) ([][]byte, error) {
	previousMana := member.deployedManaPoint()
	if member.deployedCreatureIndex >= uint32(len(member.globalCooldowns)) || (!e.isManaClamped && previousMana < e.manaCost) {
		return nil, errors.New("ability payment unavailable")
	}
	remainingMana := max(0, previousMana-e.manaCost)
	timestamp := advanceHeroArrivalTimestamp(e.sourceStart, e.activation, at)
	elapsed := max(0, at.Sub(e.activation))
	var global heroGlobalCooldown
	if !e.isGlobalCooldownExempt {
		global = member.nextGlobalCooldown(e.activation, at, e.sourceStart)
	}
	messages := make([]raknet.ApplicationMessage, 0, 2)
	// Delayed bot payments run on the host's transport. Cooldowns are private to the caster.
	if !member.binding.IsServerBot || member.binding.Mode != game.ModeChain {
		messages = append(messages, raknet.CooldownUpdateMessage{
			ObjectID: member.deployedObjectID, AbilityKey: uint64(e.abilityID),
			DurationMilliseconds: e.duration.Milliseconds() - elapsed.Milliseconds(), SourceStartMilliseconds: int64(timestamp),
			GlobalCooldownMilliseconds: int64(global.sourceEnd),
		})
	}
	messages = append(messages, raknet.CombatantDataDeltaMessage{
		ObjectID: member.deployedObjectID, ManaPoints: remainingMana, IsManaPointChanged: true,
	})
	packets := make([][]byte, 0, len(messages))
	for _, message := range messages {
		packet, err := raknet.MarshalApplication(message)
		if err != nil {
			return nil, fmt.Errorf("paymentPacket: %w", err)
		}
		packets = append(packets, packet)
	}
	reservation, isReserved := member.abilityCooldownSession().ReserveUntil(e.key, at, e.activation.Add(e.duration))
	if !isReserved {
		return nil, errors.New("ability cooldown unavailable")
	}
	err := member.setDeployedManaPoints(remainingMana)
	if err != nil {
		member.abilityCooldownSession().Rollback(reservation)
		if member.deployedManaPoint() != previousMana {
			restoreErr := member.setDeployedManaPoints(previousMana)
			if restoreErr != nil {
				err = errors.Join(err, fmt.Errorf("paymentManaRestore: %w", restoreErr))
			}
		}
		return nil, fmt.Errorf("paymentMana: %w", err)
	}
	if !e.isGlobalCooldownExempt {
		member.globalCooldowns[member.deployedCreatureIndex] = global
	}
	return packets, nil
}
