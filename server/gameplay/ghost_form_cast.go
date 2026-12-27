package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonecontent "github.com/darkspinnet/darkspin/server/zone/content"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

type ghostFormCast struct {
	rank               int32
	runtime            campaignAbilityCommandRuntime
	identity           gameplayProducerIdentity
	objectID           uint32
	creatureIndex      uint32
	definition         sim.AbilityDefinition
	payment            manualAbilityPayment
	releaseReservation zoneaction.ReleaseReservation
	releasePacket      []byte
	cancel             raknet.CancelSchedule
	run                *activeGhostForm
}

// The caller holds the registry lock after checking squad admission.
func (e campaignAbilityCommandRuntime) startGhostFormLocked(req campaignCharacterAbilityRequest,
	ability zonecontent.HeroAbility, key zoneability.CooldownKey, sessionKey string, member gameplayPeerSession,
) ([][]byte, error) {
	defer e.registry.mutex.Unlock()
	if member.deployedHitPoint() <= 0 || !member.abilityCooldownSession().IsReady(key, req.startTime) {
		return req.reject("Ghost Form unavailable")
	}
	definition := projectHeroAbilityRank(ability.Definition, min(req.command.Ability.Rank, 8))
	definition, err := zoneability.ProjectTiming(req.deployedCreature, definition)
	if err != nil {
		return nil, fmt.Errorf("ghostFormTiming: %w", err)
	}
	definition.Duration, err = projectRecipientModifierDuration(definition.Duration, 1<<4, req.deployedCreature, 0)
	if err != nil {
		return nil, fmt.Errorf("ghostDuration: %w", err)
	}
	// Build 103 waits for the hit, pays, then starts a separate release wait.
	definition.ReleaseDelay += definition.HitDelay
	manaCost, err := game.ResolveAbilityManaCost(definition.ManaCost, req.deployedCreature.DamageProfile.PrimaryAttribute,
		definition.ManaCoefficient, member.isOverdriveActiveAt(req.startTime))
	if err != nil {
		return nil, fmt.Errorf("ghostFormMana: %w", err)
	}
	if member.deployedManaPoint() < manaCost {
		return req.reject("power unavailable")
	}
	start, err := abilityraknet.StartAreaBasic(abilityraknet.AreaBasicStartRequest{
		SyncStamp: req.command.Common.Unknown[0], SourceID: member.deployedObjectID,
		AbilityID: ability.ID, AbilityIndex: req.command.Ability.Index,
		SourceTime: req.packet.SourceTime, AnimationName: definition.AnimationName,
		HitDelay: definition.HitDelay, ReleaseDelay: definition.ReleaseDelay, IsPaymentDeferred: true,
	})
	if err != nil {
		return nil, fmt.Errorf("ghostFormStart: %w", err)
	}
	reservation, isReserved := member.abilityReleaseSession().Reserve(req.startTime, definition.ReleaseDelay)
	if !isReserved {
		return req.reject("Ghost Form release unavailable")
	}
	cast := &ghostFormCast{
		rank:    req.command.Ability.Rank,
		runtime: e, identity: gameplayProducerIdentityFromSession(sessionKey, member, true),
		objectID: member.deployedObjectID, creatureIndex: member.deployedCreatureIndex, definition: definition,
		payment: manualAbilityPayment{abilityID: ability.ID, key: key, manaCost: manaCost,
			duration: definition.Cooldown, activation: req.startTime, sourceStart: req.packet.SourceTime,
			isManaClamped: true, isGlobalCooldownExempt: definition.GlobalCooldown.IsExempt},
		releaseReservation: reservation, releasePacket: start.Release,
	}
	producers := e.registry.producerGuard.scheduledProducersForIdentity(cast.identity, []raknet.ScheduledPacketProducer{
		{Delay: definition.HitDelay, Produce: cast.apply},
		{Delay: definition.ReleaseDelay, Produce: cast.release},
		{Delay: definition.HitDelay + definition.Duration, Produce: cast.expire},
	})
	if req.packet.ScheduleGroupResult != nil {
		cast.cancel, err = req.packet.ScheduleGroupResult(producers, cast.fail)
	} else {
		cast.cancel, err = req.packet.ScheduleGroup(producers)
	}
	if err != nil {
		member.abilityReleaseSession().Rollback(reservation)
		return nil, fmt.Errorf("ghostFormSchedule: %w", err)
	}
	err = member.stopPlayerMovement(req.startTime)
	if err != nil {
		if cast.cancel != nil {
			cast.cancel()
		}
		member.abilityReleaseSession().Rollback(reservation)
		return nil, fmt.Errorf("ghostFormMovement: %w", err)
	}
	e.registry.sessions[sessionKey] = member
	return append([][]byte{start.Acknowledge}, start.Presentation...), nil
}

func (e *ghostFormCast) ownerLocked() (gameplayPeerSession, bool) {
	member, isFound := e.runtime.registry.sessions[e.identity.sessionKey]
	return member, isFound && gameplayProducerIdentityFromSession(e.identity.sessionKey, member, true) == e.identity &&
		member.deployedObjectID == e.objectID && member.deployedCreatureIndex == e.creatureIndex && !member.isZoneTerminal()
}

func (e *ghostFormCast) apply() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	member, isCurrent := e.ownerLocked()
	if !isCurrent || member.deployedHitPoint() <= 0 || !member.abilityReleaseSession().IsCurrent(e.releaseReservation) {
		return nil, nil
	}
	packets, err := e.payment.pay(&member, e.runtime.now())
	if err != nil {
		return nil, fmt.Errorf("ghostFormPay: %w", err)
	}
	e.runtime.registry.sessions[e.identity.sessionKey] = member
	instanceID, err := e.runtime.modifierPool.Allocate()
	if err != nil {
		e.runtime.logger.Printf("Ghost Form modifier unavailable object=%d: %v", e.objectID, err)
		return packets, nil
	}
	run, err := abilityraknet.NewGhostFormRun(e.creatureIndex, instanceID, e.objectID, e.runtime.effectPool)
	if err != nil {
		e.runtime.releaseGhostFormInstance(instanceID)
		e.runtime.logger.Printf("Ghost Form attachment unavailable object=%d: %v", e.objectID, err)
		return packets, nil
	}
	timestamp := e.payment.sourceStart + uint64(e.definition.HitDelay/time.Millisecond)
	effects, err := abilityraknet.GhostFormApplyPackets(e.objectID, instanceID, e.definition, timestamp, run.EffectSlot())
	if err != nil {
		run.ReleaseEffect()
		e.runtime.releaseGhostFormInstance(instanceID)
		e.runtime.logger.Printf("Ghost Form application unavailable object=%d: %v", e.objectID, err)
		return packets, nil
	}
	if e.rank == 5 || e.rank == 6 {
		drainEffect, drainErr := run.AttachDrainEffect()
		if drainErr != nil {
			e.runtime.logger.Printf("Ghost Form drain attachment unavailable object=%d: %v", e.objectID, drainErr)
		} else {
			effects = append(effects, drainEffect)
		}
	}
	if previous := member.ghostFormRun; previous != nil {
		previous.Cancel()
		cleanup, cleanupErr := previous.CleanupPackets()
		if cleanupErr != nil {
			e.runtime.logger.Printf("Ghost Form replacement cleanup failed object=%d: %v", e.objectID, cleanupErr)
		}
		e.runtime.releaseGhostFormInstance(previous.InstanceID())
		packets = append(packets, cleanup...)
	}
	e.run = &activeGhostForm{GhostFormRun: run, rank: e.rank}
	run.SetCancel(e.cancel)
	member.ghostFormRun = e.run
	e.runtime.registry.sessions[e.identity.sessionKey] = member
	return append(packets, effects...), nil
}

func (e *ghostFormCast) release() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	member, isCurrent := e.ownerLocked()
	isCurrent = isCurrent && member.deployedHitPoint() > 0 && member.abilityReleaseSession().IsCurrent(e.releaseReservation)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	timestamp := e.payment.sourceStart + uint64(e.definition.ReleaseDelay/time.Millisecond)
	reset, err := abilityraknet.AnimationReset(e.objectID, timestamp)
	if err != nil {
		return nil, fmt.Errorf("ghostFormReset: %w", err)
	}
	return [][]byte{e.releasePacket, reset}, nil
}

func (e *ghostFormCast) expire() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	member, isCurrent := e.ownerLocked()
	if !isCurrent || e.run == nil || member.ghostFormRun != e.run {
		return nil, nil
	}
	member.ghostFormRun = nil
	e.runtime.registry.sessions[e.identity.sessionKey] = member
	e.runtime.releaseGhostFormInstance(e.run.InstanceID())
	packets, err := e.run.CleanupPackets()
	if err != nil {
		return nil, fmt.Errorf("ghostFormExpire: %w", err)
	}
	return packets, nil
}

func (e *ghostFormCast) fail(scheduleErr error) {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	member, isCurrent := e.ownerLocked()
	if !isCurrent {
		return
	}
	member.abilityReleaseSession().Rollback(e.releaseReservation)
	if e.run != nil && member.ghostFormRun == e.run {
		member.retireGhostForm(e.runtime.modifierPool)
		e.runtime.registry.sessions[e.identity.sessionKey] = member
	}
	if !errors.Is(scheduleErr, raknet.ErrScheduledPeerStale) {
		e.runtime.logger.Printf("Ghost Form schedule stopped object=%d: %v", e.objectID, scheduleErr)
	}
}

func (e campaignAbilityCommandRuntime) releaseGhostFormInstance(instanceID uint32) {
	err := e.modifierPool.Release(instanceID)
	if err != nil {
		e.logger.Printf("Ghost Form modifier release failed instance=%d: %v", instanceID, err)
	}
}

type activeGhostForm struct {
	rank int32
	*abilityraknet.GhostFormRun
}

// Build 103 chunk 29 adds one LifeSteal only to the rank 5–6 Dodged snapshot.
func ghostFormDrainDefinition() sim.AbilityDefinition {
	return sim.AbilityDefinition{
		DamageCoefficient: .05, DescriptorMask: 1 << 7, IsDescriptorFound: true,
		DamageType: 4, IsDamageTypeFound: true, DamageSource: 1, IsDamageSourceFound: true,
	}
}

func (e campaignNPCActionRuntime) scheduleGhostFormDrainLocked(member *gameplayPeerSession, plan zonenpc.AttackPlan, timestamp uint64) {
	if !member.isGhostFormActive() || (member.ghostFormRun.rank != 5 && member.ghostFormRun.rank != 6) ||
		member.deployedObjectID != plan.TargetObjectID || plan.SourceObjectID == 0 {
		return
	}
	attacker, isFound := member.zone.NPCs().NPC(plan.SourceObjectID)
	if !isFound || attacker.Faction != zonenpc.FactionNonPlayerAligned || attacker.Plan.IsFixture ||
		attacker.IsDefeated || attacker.HitPoint <= 0 {
		return
	}
	creature := e.registry.projectPassiveCreature(*member, member.deployedCreatureIndex, e.now())
	definition := ghostFormDrainDefinition()
	drain, err := zoneability.ProjectDamage(creature, definition, 3, 6)
	if err != nil {
		e.logger.Printf("Ghost Form drain projection failed object=%d: %v", plan.TargetObjectID, err)
		return
	}
	damage, err := drain.Select(member.zone.NPCRandom(), 1)
	if err != nil {
		e.logger.Printf("Ghost Form drain failed object=%d: %v", plan.TargetObjectID, err)
		return
	}
	e.scheduleHeroReactionLocked(member, plan, timestamp, []float32{damage}, definition, 1, reactionCriticalProfile(creature))
}
