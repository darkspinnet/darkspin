package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
)

// The independent cooldown starts at payment. The global cooldown always
// counts from activation. Callers validate the actor and target under the
// registry lock before paying.
type manualAbilityPayment struct {
	abilityID     uint32
	key           zoneability.CooldownKey
	manaCost      float32
	duration      time.Duration
	activation    time.Time
	sourceStart   uint64
	isManaClamped bool
}

func (e manualAbilityPayment) pay(member *gameplayPeerSession, at time.Time) ([][]byte, error) {
	previousMana := member.deployedManaPoint()
	if member.deployedCreatureIndex >= uint32(len(member.globalCooldowns)) || (!e.isManaClamped && previousMana < e.manaCost) {
		return nil, errors.New("ability payment unavailable")
	}
	remainingMana := max(0, previousMana-e.manaCost)
	timestamp := advanceHeroArrivalTimestamp(e.sourceStart, e.activation, at)
	global := member.nextGlobalCooldown(e.activation, at, e.sourceStart)
	packets := make([][]byte, 0, 2)
	for _, message := range []raknet.ApplicationMessage{
		raknet.CooldownUpdateMessage{ObjectID: member.deployedObjectID, AbilityKey: uint64(e.abilityID),
			DurationMilliseconds: e.duration.Milliseconds(), SourceStartMilliseconds: int64(timestamp),
			GlobalCooldownMilliseconds: int64(global.sourceEnd)},
		raknet.CombatantDataDeltaMessage{ObjectID: member.deployedObjectID, ManaPoints: remainingMana, IsManaPointChanged: true},
	} {
		packet, err := raknet.MarshalApplication(message)
		if err != nil {
			return nil, fmt.Errorf("paymentPacket: %w", err)
		}
		packets = append(packets, packet)
	}
	reservation, isReserved := member.abilityCooldownSession().Reserve(e.key, at, e.duration)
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
	member.globalCooldowns[member.deployedCreatureIndex] = global
	return packets, nil
}
