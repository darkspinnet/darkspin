package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
)

// Shared by the burst's scheduled payment and launch producers under the
// gameplay registry lock. Each paid burst keeps payment after interruption.
type heroBurstPayment struct {
	manualAbilityPayment
	delay  time.Duration
	isPaid bool
}

func newHeroBurstPayment(definition sim.AbilityDefinition, abilityID uint32, key zoneability.CooldownKey,
	manaCost float32, activation time.Time, sourceStart uint64,
) *heroBurstPayment {
	delay := definition.HitDelays[0]
	switch definition.Name {
	case "PlasmaRandom_WebbedLightning":
		// The projectile template pays before Webbed Lightning's overridden
		// PlayLoopAnimationState waits for the later launch boundary.
		delay = webbedLightningCastDelay
	case "LightningTempest_Active", "MissileTempestActive", "FireRavagerSupport",
		"SoulRavagerActive", "SoulRavagerSupport":
	default:
		return nil
	}
	return &heroBurstPayment{delay: delay, manualAbilityPayment: manualAbilityPayment{
		abilityID: abilityID, key: key, manaCost: manaCost, duration: definition.Cooldown,
		activation: activation, sourceStart: sourceStart, isManaClamped: true,
		isGlobalCooldownExempt: definition.GlobalCooldown.IsExempt,
	}}
}

func (e heroBurstSchedule) canPayBurst(member *gameplayPeerSession, now time.Time) bool {
	if member.deployedObjectID != e.sourceObjectID || member.deployedCreatureIndex != e.creatureIndex ||
		member.deployedHitPoint() <= 0 || member.isZoneTerminal() ||
		!member.abilityReleaseSession().IsCurrent(e.releaseReservation) ||
		member.isEnemyStunActive(now) || member.isEnemySleepActive(now) || member.isEnemyFearActive(now) {
		return false
	}
	if member.binding.Mode != game.ModeArena {
		return member.zone != nil
	}
	match := e.runtime.registry.arenaMatches[member.binding.GameID]
	return member.isArenaCombatActive && match != nil && match.isCombatActive
}

func (e heroBurstSchedule) produceManualPayment() ([][]byte, error) {
	registry := e.runtime.registry
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	member, isFound := registry.sessions[e.sessionKey]
	if !e.isCurrent(member, isFound) || e.payment == nil || e.payment.isPaid ||
		e.channel != nil && e.channel.isInterrupted {
		return nil, nil
	}
	now := e.runtime.now()
	if !e.canPayBurst(&member, now) {
		packets, err := e.interruptManualBurstLocked(&member, now)
		if err != nil {
			return packets, fmt.Errorf("burstPaymentInterrupt: %w", err)
		}
		return packets, nil
	}
	var animation []byte
	if e.definition.Name == "PlasmaRandom_WebbedLightning" {
		var err error
		animation, err = abilityraknet.Animation(e.sourceObjectID, e.definition.SecondaryAnimationName,
			e.packet.SourceTime+uint64(e.payment.delay/time.Millisecond))
		if err != nil {
			return nil, fmt.Errorf("webbedCastAnimation: %w", err)
		}
	}
	packets, err := e.payment.pay(&member, now)
	if err != nil {
		interruptionPackets, interruptErr := e.interruptManualBurstLocked(&member, now)
		if e.runtime.logger != nil {
			e.runtime.logger.Printf("Burst payment declined ability=%s source=%d: %v", e.definition.Name, e.sourceObjectID, err)
		}
		if interruptErr != nil {
			return interruptionPackets, fmt.Errorf("burstPaymentCleanup: %w", interruptErr)
		}
		return interruptionPackets, nil
	}
	e.payment.isPaid = true
	registry.sessions[e.sessionKey] = member
	if animation != nil {
		packets = append(packets, animation)
	}
	return packets, nil
}

func (e heroBurstSchedule) interruptManualBurstLocked(member *gameplayPeerSession, now time.Time) ([][]byte, error) {
	delete(member.heroBurstAttacks, e.firstProjectileObjectID)
	timestamp := advanceHeroArrivalTimestamp(e.packet.SourceTime, e.startedAt, now)
	var channelPackets [][]byte
	if e.channel != nil && member.rocketBarrage == e.channel {
		channelPackets = e.channel.releasePresentation(member, timestamp)
		member.rocketBarrage = nil
	}
	isCurrentRelease := member.abilityReleaseSession().Complete(e.releaseReservation, now)
	member.failScenarioRide(e.scenarioCast, now, "burst interrupted before launch")
	e.runtime.registry.sessions[e.sessionKey] = *member
	e.run.Stop()
	if !isCurrentRelease || member.deployedObjectID != e.sourceObjectID || member.deployedHitPoint() <= 0 {
		return channelPackets, nil
	}
	if e.channel != nil {
		return append(channelPackets, e.releaseResponse), nil
	}
	packets, err := targetedAreaInterruptedPackets(e.sourceObjectID, timestamp, e.releaseResponse)
	if err != nil {
		return nil, fmt.Errorf("burstInterruptedPackets: %w", err)
	}
	return packets, nil
}
