package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

func (e heroDrainSchedule) produceManualPayment() ([][]byte, error) {
	registry := e.runtime.registry
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	member, isFound := registry.sessions[e.sessionKey]
	if !e.isCurrent(member, isFound) || e.payment == nil || e.run.cast.isActivated {
		return nil, nil
	}
	now := e.runtime.now()
	if e.canPayDrainLocked(member, now) {
		packets, err := e.payment.pay(&member, now)
		if err == nil {
			e.run.cast.activateLocked(e.run.cast.revision)
			registry.sessions[e.sessionKey] = member
			return packets, nil
		}
		if e.runtime.logger != nil {
			e.runtime.logger.Printf("Channel payment declined ability=%s source=%d: %v", e.definition.Name, e.sourceObjectID, err)
		}
	}
	packets, err := e.interruptBeforePaymentLocked(member, now)
	if err != nil {
		return packets, fmt.Errorf("drainPaymentInterrupt: %w", err)
	}
	return packets, nil
}

func (e heroDrainSchedule) canPayDrainLocked(member gameplayPeerSession, now time.Time) bool {
	cast := e.run.cast
	if cast.isResolved || member.deployedCreatureIndex != cast.creatureIndex ||
		member.deployedHitPoint() <= 0 || member.isHeroSelectionPending || member.isZoneTerminal() ||
		!cast.release.IsCurrent(cast.releaseReservation) ||
		member.isEnemyStunActive(now) || member.isEnemySleepActive(now) || member.isEnemyFearActive(now) {
		return false
	}
	if member.binding.Mode == game.ModeArena {
		match := e.runtime.registry.arenaMatches[member.binding.GameID]
		if match == nil || match.random == nil || !match.isCombatActive || !member.isArenaCombatActive {
			return false
		}
		if e.run.areaDrain != nil {
			return true
		}
		targets := e.runtime.registry.abilityTargetsLocked(e.runtime, member, e.definition, e.packet.SourceTime).(*arenaAbilityTargets)
		_, _, isPlayerTarget := targets.member(e.targetObjectID)
		return isPlayerTarget
	}
	if member.zone == nil || member.zone.NPCs() == nil {
		return false
	}
	if e.run.areaDrain != nil {
		return true
	}
	target, isFound := member.zone.NPCs().NPC(e.targetObjectID)
	return isFound && !target.IsDefeated && target.HitPoint > 0 && target.Faction == zonenpc.FactionNonPlayerAligned
}

func (e heroDrainSchedule) interruptBeforePaymentLocked(member gameplayPeerSession, now time.Time) ([][]byte, error) {
	member.heroDrain = nil
	cast := e.run.cast
	cast.isResolved = true
	isCurrentRelease := cast.release.Complete(cast.releaseReservation, now)
	e.runtime.registry.sessions[e.sessionKey] = member
	if !isCurrentRelease || member.deployedHitPoint() <= 0 {
		err := e.run.retireLocked()
		if err != nil {
			return nil, fmt.Errorf("drainPaymentRetire: %w", err)
		}
		return nil, nil
	}
	packets, err := e.endPackets(max(0, now.Sub(e.payment.activation)))
	if err != nil {
		return nil, fmt.Errorf("drainPaymentEnd: %w", err)
	}
	return packets, nil
}

func newManualDrainPayment(abilityID uint32, definition sim.AbilityDefinition, manaCost float32,
	activation time.Time, sourceStart uint64,
) *manualAbilityPayment {
	return &manualAbilityPayment{
		abilityID: abilityID, key: zoneability.HeroAbilityCooldown(abilityID),
		manaCost: manaCost, duration: definition.Cooldown, activation: activation,
		sourceStart: sourceStart, isManaClamped: true, isGlobalCooldownExempt: definition.GlobalCooldown.IsExempt,
	}
}

func (e heroDrainSchedule) appendPaymentProducer(producers []raknet.ScheduledPacketProducer) []raknet.ScheduledPacketProducer {
	if e.payment == nil {
		return producers
	}
	return append(producers, raknet.ScheduledPacketProducer{
		Delay: e.definition.HitDelay, Produce: e.produceManualPayment,
	})
}
