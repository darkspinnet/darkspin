package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
)

type delayedHeroBuffCast struct {
	runtime                campaignAbilityCommandRuntime
	identity               gameplayProducerIdentity
	packet                 raknet.Packet
	objectID               uint32
	creatureIndex          uint32
	rank                   int32
	debuffDurationIncrease float32
	bodyScaleBase          float32
	definition             sim.AbilityDefinition
	payment                manualAbilityPayment
	releaseReservation     zoneaction.ReleaseReservation
	releasePacket          []byte
	cancel                 raknet.CancelSchedule
	run                    *heroModifierRun
}

func (e campaignAbilityCommandRuntime) startDelayedHeroBuffLocked(req campaignCharacterAbilityRequest,
	abilityID uint32, key zoneability.CooldownKey, sessionKey string, member gameplayPeerSession,
	definition sim.AbilityDefinition, manaCost float32, rank int32,
) ([][]byte, error) {
	defer e.registry.mutex.Unlock()
	if member.deployedHitPoint() <= 0 {
		return req.reject("self modifier source unavailable")
	}
	start, err := abilityraknet.StartAreaBasic(abilityraknet.AreaBasicStartRequest{
		SyncStamp: req.command.Common.Unknown[0], SourceID: member.deployedObjectID,
		AbilityID: abilityID, AbilityIndex: req.command.Ability.Index,
		SourceTime: req.packet.SourceTime, AnimationName: definition.AnimationName,
		HitDelay: definition.HitDelay, ReleaseDelay: definition.ReleaseDelay, IsPaymentDeferred: true,
	})
	if err != nil {
		return nil, fmt.Errorf("delayedBuffStart: %w", err)
	}
	reservation, isReserved := member.abilityReleaseSession().Reserve(req.startTime, definition.ReleaseDelay)
	if !isReserved {
		return req.reject("self modifier release unavailable")
	}
	cast := &delayedHeroBuffCast{
		runtime: e, identity: gameplayProducerIdentityFromSession(sessionKey, member, true),
		packet: req.packet, objectID: member.deployedObjectID, creatureIndex: member.deployedCreatureIndex,
		rank: rank, definition: definition,
		debuffDurationIncrease: member.deployedEquipmentAttribute(equipmentDebuffDurationIncrease),
		bodyScaleBase:          member.deployedEquipmentAttribute(int(game.AttributeBodyScale)),
		payment: manualAbilityPayment{abilityID: abilityID, key: key, manaCost: manaCost,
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
		return nil, fmt.Errorf("delayedBuffSchedule: %w", err)
	}
	err = member.stopPlayerMovement(req.startTime)
	if err != nil {
		if cast.cancel != nil {
			cast.cancel()
		}
		member.abilityReleaseSession().Rollback(reservation)
		return nil, fmt.Errorf("delayedBuffMovement: %w", err)
	}
	e.registry.sessions[sessionKey] = member
	return append([][]byte{start.Acknowledge}, start.Presentation...), nil
}

func (e *delayedHeroBuffCast) ownerLocked() (gameplayPeerSession, bool) {
	member, isFound := e.runtime.registry.sessions[e.identity.sessionKey]
	return member, isFound && gameplayProducerIdentityFromSession(e.identity.sessionKey, member, true) == e.identity &&
		member.deployedObjectID == e.objectID && member.deployedCreatureIndex == e.creatureIndex && !member.isZoneTerminal()
}

func (e *delayedHeroBuffCast) apply() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	member, isCurrent := e.ownerLocked()
	if !isCurrent || member.deployedHitPoint() <= 0 || !member.abilityReleaseSession().IsCurrent(e.releaseReservation) {
		return nil, nil
	}
	now := e.runtime.now()
	packets, err := e.payment.pay(&member, now)
	if err != nil {
		return nil, fmt.Errorf("delayedBuffPay: %w", err)
	}
	e.runtime.registry.sessions[e.identity.sessionKey] = member
	previous := member.heroModifier(e.definition.RootModifierID)
	if previous != nil && e.definition.Name == "CastSoulLink" {
		// Soul Link is UniqueIrreplaceable. Its request follows payment.
		return packets, nil
	}
	if previous != nil && previous.isArborealMight {
		updates, err := e.refreshArborealLocked(&member, previous)
		if err != nil {
			e.runtime.logger.Printf("Arboreal Might refresh failed object=%d: %v", e.objectID, err)
		}
		return append(packets, updates...), nil
	}
	run, modifierPackets, err := e.createModifier()
	if err != nil {
		e.runtime.logger.Printf("Hero buff modifier unavailable ability=%s object=%d: %v", e.definition.Name, e.objectID, err)
		return packets, nil
	}
	if previous != nil {
		removed, err := e.retireModifier(previous)
		if err != nil {
			e.runtime.logger.Printf("Hero buff replacement cleanup failed ability=%s object=%d: %v", e.definition.Name, e.objectID, err)
		}
		packets = append(packets, removed...)
	}
	e.run = run
	member.binding.Creatures[e.creatureIndex].DamageProfile.DamageBuff += run.damageBuff
	member.putHeroModifier(run)
	e.runtime.registry.sessions[e.identity.sessionKey] = member
	return append(packets, modifierPackets...), nil
}

func (e *delayedHeroBuffCast) createModifier() (*heroModifierRun, [][]byte, error) {
	instanceID, err := e.runtime.modifierPool.Allocate()
	if err != nil {
		return nil, nil, fmt.Errorf("delayedBuffInstance: %w", err)
	}
	hitAt := e.payment.activation.Add(e.definition.HitDelay)
	run := &heroModifierRun{
		abilityID: e.payment.abilityID, modifierID: e.definition.RootModifierID, creatureIndex: e.creatureIndex,
		instanceID: instanceID, objectID: e.objectID, stackCount: 1,
		isQuantumState: e.definition.Name == "QuantumState", isSoulLink: e.definition.Name == "CastSoulLink",
		isArborealMight: e.definition.Name == "ArborealMight", bodyScaleBase: e.bodyScaleBase,
		expiresAt: hitAt.Add(e.definition.Duration), duration: e.definition.Duration, cancel: e.cancel,
	}
	if run.isQuantumState {
		run.quantum = quantumStateRuntime{runtime: e.runtime.damage, packet: e.packet, sessionKey: e.identity.sessionKey,
			generation: e.identity.zoneGeneration, ownerObjectID: e.objectID, creatureIndex: e.creatureIndex,
			rank: e.rank, activeAt: hitAt, debuffDurationIncrease: e.debuffDurationIncrease}
	}
	if run.isArborealMight {
		run.damageBuff = arborealMightDamagePerStack(e.rank)
	}
	messages := make([]raknet.ApplicationMessage, 0, 4)
	if run.isArborealMight {
		messages = append(messages, e.arborealActivation())
	}
	messages = append(messages, raknet.ModifierCreatedMessage{
		TargetID: e.objectID, ModifierGUID: run.modifierID, InstanceID: instanceID,
		DurationMilliseconds: uint32(run.duration.Milliseconds()), StackCount: run.stackCount,
		StartMilliseconds: e.payment.sourceStart + uint64(e.definition.HitDelay/time.Millisecond),
	})
	effectName := e.definition.ActivationEffectName
	if run.isArborealMight {
		messages = append(messages, e.arborealScale(run, run.stackCount))
		effectName = "status_enraged.ServerEventDef"
	}
	if effectName != "" && e.runtime.effectPool != nil {
		slot, isAllocated := e.runtime.effectPool.Allocate(e.objectID)
		if isAllocated {
			run.effectSlot = slot
			run.isEffectAttached = true
			messages = append(messages, raknet.AttachedEffectMessage{
				Slot: slot + 1, ObjectID: e.objectID, IsForceAttached: true,
				Asset: util.HashID(effectName),
			})
		}
	}
	packets := make([][]byte, 0, len(messages))
	for _, message := range messages {
		packet, err := raknet.MarshalApplication(message)
		if err != nil {
			run.releaseEffect(e.runtime.effectPool)
			e.releaseModifierInstance(instanceID)
			return nil, nil, fmt.Errorf("delayedBuffPresentation: %w", err)
		}
		packets = append(packets, packet)
	}
	return run, packets, nil
}

func (e *delayedHeroBuffCast) refreshArborealLocked(member *gameplayPeerSession, previous *heroModifierRun) ([][]byte, error) {
	next := *previous
	next.cancel = e.cancel
	next.expiresAt = e.payment.activation.Add(e.definition.HitDelay).Add(next.duration)
	maximumStack := arborealMightMaximumStack(e.rank)
	messages := []raknet.ApplicationMessage{e.arborealActivation()}
	if next.stackCount < maximumStack {
		next.stackCount++
		next.damageBuff = float32(next.stackCount) * arborealMightDamagePerStack(e.rank)
		messages = append(messages, e.arborealScale(&next, next.stackCount))
	}
	timestamp := e.payment.sourceStart + uint64(e.definition.HitDelay/time.Millisecond)
	messages = append(messages, raknet.ModifierUpdatedMessage{
		TargetID: next.objectID, InstanceID: next.instanceID, StartMilliseconds: int64(timestamp), StackCount: next.stackCount,
	})
	packets := make([][]byte, 0, len(messages))
	for _, message := range messages {
		packet, err := raknet.MarshalApplication(message)
		if err != nil {
			return nil, fmt.Errorf("arborealRefreshPacket: %w", err)
		}
		packets = append(packets, packet)
	}
	previous.Cancel()
	e.run = &next
	member.binding.Creatures[e.creatureIndex].DamageProfile.DamageBuff += next.damageBuff - previous.damageBuff
	member.putHeroModifier(e.run)
	e.runtime.registry.sessions[e.identity.sessionKey] = *member
	return packets, nil
}

func (e *delayedHeroBuffCast) arborealActivation() raknet.ServerEventMessage {
	return raknet.ServerEventMessage{ObjectID: e.objectID, Asset: util.HashID(e.definition.ActivationEffectName)}
}

func (e *delayedHeroBuffCast) arborealScale(run *heroModifierRun, stackCount uint32) raknet.AttributeDataUpdateMessage {
	return raknet.AttributeDataUpdateMessage{ObjectID: e.objectID,
		Value: map[uint8]float32{uint8(game.AttributeBodyScale): run.bodyScale(float32(stackCount) * 0.06)}}
}

func (e *delayedHeroBuffCast) release() ([][]byte, error) {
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
		return nil, fmt.Errorf("delayedBuffReset: %w", err)
	}
	return [][]byte{e.releasePacket, reset}, nil
}

func (e *delayedHeroBuffCast) expire() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	member, isCurrent := e.ownerLocked()
	if !isCurrent || !member.isHeroModifierCurrent(e.run) {
		return nil, nil
	}
	if e.run.isArborealMight {
		remaining := e.run.expiresAt.Sub(e.runtime.now())
		if remaining > 0 {
			producer := e.runtime.registry.producerGuard.scheduledProducer(e.identity, raknet.ScheduledPacketProducer{
				Delay: remaining, Produce: e.expire,
			})
			cancel, err := e.packet.Autonomous().ScheduleProducers([]raknet.ScheduledPacketProducer{producer})
			if err == nil && cancel != nil {
				e.run.cancel = cancel
				return nil, nil
			}
			e.runtime.logger.Printf("Arboreal Might expiry retry failed object=%d: %v", e.objectID, err)
		}
	}
	packets, err := e.removeModifierLocked(member)
	if err != nil {
		e.runtime.logger.Printf("Hero buff expiry cleanup failed ability=%s object=%d: %v", e.definition.Name, e.objectID, err)
	}
	return packets, nil
}

func (e *delayedHeroBuffCast) fail(scheduleErr error) {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	member, isCurrent := e.ownerLocked()
	if !isCurrent {
		return
	}
	member.abilityReleaseSession().Rollback(e.releaseReservation)
	if member.isHeroModifierCurrent(e.run) {
		packets, err := e.removeModifierLocked(member)
		if err != nil {
			e.runtime.logger.Printf("Hero buff cleanup failed ability=%s object=%d: %v", e.definition.Name, e.objectID, err)
		}
		if member.binding.Mode == game.ModeArena {
			e.runtime.registry.queueFieldMedicRealmPacketsLocked(nil, member.binding.GameID, packets)
		} else {
			e.runtime.registry.queueChannelRemovalsLocked(member.zone, packets)
		}
	}
	e.runtime.logger.Printf("Hero buff schedule stopped ability=%s object=%d: %v", e.definition.Name, e.objectID, scheduleErr)
}

func (e *delayedHeroBuffCast) removeModifierLocked(member gameplayPeerSession) ([][]byte, error) {
	e.run.Remove(&member)
	member.forgetHeroModifier(e.run)
	e.runtime.registry.sessions[e.identity.sessionKey] = member
	packets, err := e.retireModifier(e.run)
	if err != nil {
		return packets, fmt.Errorf("delayedBuffRemove: %w", err)
	}
	return packets, nil
}

func (e *delayedHeroBuffCast) retireModifier(run *heroModifierRun) ([][]byte, error) {
	run.Cancel()
	packets, err := run.stopPresentation(e.runtime.effectPool)
	e.releaseModifierInstance(run.instanceID)
	if err != nil {
		run.releaseEffect(e.runtime.effectPool)
		return packets, fmt.Errorf("delayedBuffRetire: %w", err)
	}
	return packets, nil
}

func (e *delayedHeroBuffCast) releaseModifierInstance(instanceID uint32) {
	err := e.runtime.modifierPool.Release(instanceID)
	if err != nil {
		e.runtime.logger.Printf("Hero buff modifier release failed ability=%s instance=%d: %v", e.definition.Name, instanceID, err)
	}
}
