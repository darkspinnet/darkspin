package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
)

// A scheduled area owns one payment across all its pulse producers.
type targetedAreaPayment struct {
	manualAbilityPayment
	isPaid bool
}

func newTargetedAreaPayment(definition sim.AbilityDefinition, abilityID uint32, key zoneability.CooldownKey,
	manaCost float32, activation time.Time, sourceStart uint64,
) *targetedAreaPayment {
	if !definition.GlobalCooldown.IsManual {
		return nil
	}
	return &targetedAreaPayment{manualAbilityPayment: manualAbilityPayment{
		abilityID: abilityID, key: key, manaCost: manaCost, duration: definition.Cooldown,
		activation: activation, sourceStart: sourceStart, isManaClamped: true,
		isGlobalCooldownExempt: definition.GlobalCooldown.IsExempt,
	}}
}

func (e *gameplayPeerSession) isCampaignWindupInterrupted(objectID, creatureIndex uint32, at time.Time) bool {
	return e.deployedObjectID != objectID || e.deployedCreatureIndex != creatureIndex ||
		e.deployedHitPoint() <= 0 || e.isZoneTerminal() || e.isEnemyStunActive(at) ||
		e.isEnemySleepActive(at) || e.isEnemyFearActive(at)
}

func (e *targetedAreaPayment) payAtImpact(runtime campaignAbilityCommandRuntime, member *gameplayPeerSession,
	objectID, creatureIndex uint32,
) ([][]byte, error) {
	if e == nil || e.isPaid {
		return nil, nil
	}
	if member.deployedObjectID != objectID || member.deployedCreatureIndex != creatureIndex || member.deployedHitPoint() <= 0 {
		return nil, errors.New("targeted area caster unavailable")
	}
	if member.binding.Mode == game.ModeArena {
		match := runtime.registry.arenaMatches[member.binding.GameID]
		if !member.isArenaCombatActive || match == nil || !match.isCombatActive {
			return nil, errors.New("targeted area match unavailable")
		}
	} else if member.zone == nil || member.zone.NPCs() == nil || member.zone.Population() == nil {
		return nil, errors.New("targeted area world unavailable")
	}
	packets, err := e.pay(member, runtime.now())
	if err != nil {
		return nil, fmt.Errorf("targetedAreaPay: %w", err)
	}
	e.isPaid = true
	return packets, nil
}

func targetedAreaInterruptedPackets(objectID uint32, timestamp uint64, releasePacket []byte) ([][]byte, error) {
	reset, err := abilityraknet.AnimationReset(objectID, timestamp)
	if err != nil {
		return nil, fmt.Errorf("targetedAreaReset: %w", err)
	}
	return [][]byte{releasePacket, reset}, nil
}
