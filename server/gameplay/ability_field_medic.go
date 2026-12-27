package gameplay

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonecontent "github.com/darkspinnet/darkspin/server/zone/content"
	zoneeffect "github.com/darkspinnet/darkspin/server/zone/effect"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

type fieldMedicActiveSchedule struct {
	runtime            campaignAbilityCommandRuntime
	packet             raknet.Packet
	sessionKey         string
	generation         uint64
	sourceObjectID     uint32
	arenaCastCenter    game.Vec3
	creatureIndex      uint32
	definition         sim.AbilityDefinition
	payment            manualAbilityPayment
	releaseReservation zoneaction.ReleaseReservation
	releasePacket      []byte
	isPaid             bool
}

type fieldMedicTransferExpiry struct {
	runtime        campaignAbilityCommandRuntime
	sessionKey     string
	generation     uint64
	targetObjectID uint32
	expiresAt      time.Time
	run            *campaignNPCModifierRun
}

type fieldMedicDebuffCapture struct {
	winners   []zoneeffect.Modifier
	originals []zoneeffect.Modifier
}

func (e fieldMedicTransferExpiry) produce() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation &&
		peerSession.zone != nil &&
		peerSession.campaignNPCModifiers[e.run.instanceID] == e.run
	var attributePacket []byte
	var attributeErr error
	if isCurrent {
		clearFieldMedicNPCStatus(
			peerSession.zone.NPCs(), e.targetObjectID,
			e.run.instanceID, e.run.record.GUID, e.expiresAt,
		)
		peerSession.zone.Effect().Remove(e.run.instanceID)
		peerSession.untrackCampaignNPCModifier(e.run)
		e.runtime.registry.sessions[e.sessionKey] = peerSession
		attributePacket, attributeErr = fieldMedicSlowAttributes(peerSession, e.run.record, e.runtime.now())
	}
	e.runtime.registry.mutex.Unlock()
	if !isCurrent {
		return nil, nil
	}
	_, err := e.run.release(e.runtime.modifierPool)
	if err != nil {
		return nil, fmt.Errorf("fieldMedicTransferRelease: %w", err)
	}
	if attributeErr != nil {
		return nil, fmt.Errorf("fieldMedicExpiryAttributes: %w", attributeErr)
	}
	packet, err := effectraknet.ModifierDelete(
		e.targetObjectID, e.run.instanceID,
	)
	if err != nil {
		return nil, fmt.Errorf("fieldMedicTransferDelete: %w", err)
	}
	packets := [][]byte{packet}
	if attributePacket != nil {
		packets = append(packets, attributePacket)
	}
	return packets, nil
}

func (e fieldMedicActiveSchedule) isCurrent(
	peerSession gameplayPeerSession, isFound bool,
) bool {
	return isFound && peerSession.generation == e.generation &&
		((peerSession.zone != nil && peerSession.zone.Effect() != nil) ||
			peerSession.binding.Mode == game.ModeArena && peerSession.isArenaCombatActive) &&
		peerSession.deployedObjectID == e.sourceObjectID && peerSession.deployedCreatureIndex == e.creatureIndex
}

func (e *fieldMedicActiveSchedule) hit() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	now := e.runtime.now()
	if !e.isCurrent(peerSession, isFound) || e.isPaid || peerSession.deployedHitPoint() <= 0 ||
		peerSession.isZoneTerminal() || !peerSession.abilityReleaseSession().IsCurrent(e.releaseReservation) ||
		peerSession.isEnemyStunActive(now) || peerSession.isEnemySleepActive(now) || peerSession.isEnemyFearActive(now) {
		return nil, nil
	}
	if peerSession.binding.Mode == game.ModeArena {
		match := e.runtime.registry.arenaMatches[peerSession.binding.GameID]
		if match == nil || !match.isCombatActive {
			return nil, nil
		}
	}
	packets, err := e.payment.pay(&peerSession, now)
	if err != nil {
		return nil, fmt.Errorf("fieldMedicPayment: %w", err)
	}
	e.isPaid = true
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	if peerSession.binding.Mode == game.ModeArena {
		transferErr := e.transferArenaDebuffsLocked(peerSession, now)
		if transferErr != nil && e.runtime.logger != nil {
			e.runtime.logger.Printf("Arena Field Medic Active transfer failed for %s: %v", e.sessionKey, transferErr)
		}
		return packets, nil
	}
	effects, err := e.applyHitLocked(peerSession)
	if err != nil && e.runtime.logger != nil {
		e.runtime.logger.Printf("Field Medic Active modifier transfer failed for %s: %v", e.sessionKey, err)
	}
	return append(packets, effects...), nil
}

func (e *fieldMedicActiveSchedule) applyHitLocked(peerSession gameplayPeerSession) ([][]byte, error) {
	center := game.Vec3(peerSession.playerPosition)
	debuffs := fieldMedicCapturedDebuffs(peerSession, center, e.definition.Radius)
	buffs := fieldMedicCapturedBuffs(peerSession, center, e.definition.Radius)
	packets := make([][]byte, 0)
	allyEffectTarget := make(map[uint32]bool)
	for _, member := range e.runtime.registry.sessions {
		if isActivePartyRecipient(member, peerSession) &&
			fieldMedicAllyInRange(peerSession, member.deployedObjectID, center, e.definition.Radius) {
			allyEffectTarget[member.deployedObjectID] = true
		}
	}
	for _, actor := range peerSession.zone.Companion().Snapshots() {
		if fieldMedicAllyInRange(peerSession, actor.ObjectID, center, e.definition.Radius) {
			allyEffectTarget[actor.ObjectID] = true
		}
	}
	for _, modifier := range debuffs.originals {
		removed, removePackets, err := e.removeOriginalLocked(
			peerSession.zone, modifier,
		)
		if err != nil {
			return packets, fmt.Errorf("fieldMedicOriginal[%#x]: %w", modifier.GUID, err)
		}
		if !removed {
			continue
		}
		packets = append(packets, removePackets...)
		allyEffectTarget[modifier.TargetObjectID] = true
	}
	for _, modifier := range buffs.originals {
		removed, removePackets, err := e.removeEnemyBuffOriginalLocked(
			&peerSession, modifier,
		)
		if err != nil {
			return packets, fmt.Errorf("fieldMedicBuffOriginal[%#x]: %w", modifier.GUID, err)
		}
		if removed {
			packets = append(packets, removePackets...)
		}
	}
	cleansePackets, cleanseErr := e.cleanseHeroesLocked(peerSession, center, allyEffectTarget)
	packets = append(packets, cleansePackets...)
	if cleanseErr != nil {
		return packets, fmt.Errorf("fieldMedicCleanse: %w", cleanseErr)
	}
	peerSession = e.runtime.registry.sessions[e.sessionKey]
	transferredBuffs, buffTargets, err := e.transferBuffsLocked(
		&peerSession, center, buffs.winners,
	)
	// Hero transfers commit their own session updates. Merge only the pet-run
	// map before any reload or error exit, including a partially applied transfer.
	current := e.runtime.registry.sessions[e.sessionKey]
	current.fieldMedicCompanionBuffs = peerSession.fieldMedicCompanionBuffs
	e.runtime.registry.sessions[e.sessionKey] = current
	if err != nil {
		return packets, fmt.Errorf("fieldMedicBuffTransfer: %w", err)
	}
	packets = append(packets, transferredBuffs...)
	for _, targetObjectID := range buffTargets {
		allyEffectTarget[targetObjectID] = true
	}
	for _, targetObjectID := range slices.Sorted(maps.Keys(allyEffectTarget)) {
		packet, err := fieldMedicEffectPacket(
			e.definition.AllyEffectName, targetObjectID,
		)
		if err != nil {
			return packets, fmt.Errorf("fieldMedicAllyEffect: %w", err)
		}
		packets = append(packets, packet)
	}
	peerSession = e.runtime.registry.sessions[e.sessionKey]
	transferred, err := e.transferDebuffsLocked(
		&peerSession, center, debuffs.winners,
	)
	if err != nil {
		return packets, fmt.Errorf("fieldMedicDebuffTransfer: %w", err)
	}
	packets = append(packets, transferred...)
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	return packets, nil
}

func (e fieldMedicActiveSchedule) removeOriginalLocked(
	activeZone interface{ Effect() *zoneeffect.Inventory },
	modifier zoneeffect.Modifier,
) (bool, [][]byte, error) {
	for sessionKey, candidate := range e.runtime.registry.sessions {
		if candidate.zone == nil || candidate.zone.Effect() != activeZone.Effect() {
			continue
		}
		run := candidate.campaignNPCModifiers[modifier.InstanceID]
		if run == nil {
			continue
		}
		if run.cancel != nil {
			run.cancel()
			run.cancel = nil
		}
		clearFieldMedicHeroStatus(&candidate, modifier)
		candidate.zone.Effect().Remove(modifier.InstanceID)
		candidate.untrackCampaignNPCModifier(run)
		e.runtime.registry.sessions[sessionKey] = candidate
		_, err := run.release(e.runtime.modifierPool)
		if err != nil {
			return false, nil, fmt.Errorf("fieldMedicOriginalRelease: %w", err)
		}
		packet, err := effectraknet.ModifierDelete(
			modifier.TargetObjectID, modifier.InstanceID,
		)
		if err != nil {
			return false, nil, fmt.Errorf("fieldMedicOriginalDelete: %w", err)
		}
		packets := [][]byte{packet}
		if modifier.GUID == util.HashID("SilenceModifier") || modifier.GUID == util.HashID(nativeSilenceChild) {
			packets, err = e.runtime.registry.appendSilenceAttributeLocked(packets, candidate.zone, modifier.TargetObjectID)
			if err != nil {
				return false, packets, fmt.Errorf("fieldMedicSilence: %w", err)
			}
		}
		if modifier.AttackSpeed < 0 || modifier.MovementSpeedBuff < 0 {
			attributePacket, attributeErr := candidate.marshalHeroSlowAttributes(
				modifier.TargetObjectID, candidate.enemyAttackSpeed(), candidate.enemyMovementSpeedBuff(),
			)
			if attributeErr != nil {
				return false, packets, fmt.Errorf("fieldMedicOriginalAttributes: %w", attributeErr)
			}
			packets = append(packets, attributePacket)
		}
		return true, packets, nil
	}
	return false, nil, nil
}

func isFieldMedicEnemyInRange(target zonenpc.Snapshot, center game.Vec3, radius float32) bool {
	return zoneability.IsHostileTarget(target) && !target.Plan.IsFixture && target.Plan.NPCProfile.IsTargetable &&
		zonegeometry.Distance(center, target.Plan.Position) < radius+target.Plan.SpatialRadius()
}

func (e fieldMedicActiveSchedule) transferDebuffsLocked(
	peerSession *gameplayPeerSession, center game.Vec3,
	captured []zoneeffect.Modifier,
) ([][]byte, error) {
	if peerSession == nil || peerSession.zone == nil ||
		peerSession.zone.NPCs() == nil {
		return nil, nil
	}
	packets := make([][]byte, 0)
	for _, target := range peerSession.zone.NPCs().LiveSnapshots() {
		if !isFieldMedicEnemyInRange(target, center, e.definition.Radius) {
			continue
		}
		for _, modifier := range captured {
			transferPackets, isTransferred, err := e.transferDebuffLocked(
				peerSession, target.Plan.ObjectID, modifier,
			)
			if err != nil {
				return nil, fmt.Errorf(
					"fieldMedicTransfer[%d/%#x]: %w",
					target.Plan.ObjectID, modifier.GUID, err,
				)
			}
			if isTransferred {
				packets = append(packets, transferPackets...)
			}
		}
		packet, err := fieldMedicEffectPacket(
			e.definition.EnemyEffectName, target.Plan.ObjectID,
		)
		if err != nil {
			return nil, fmt.Errorf("fieldMedicEnemyEffect: %w", err)
		}
		packets = append(packets, packet)
	}
	return packets, nil
}

func (e fieldMedicActiveSchedule) transferDebuffLocked(
	peerSession *gameplayPeerSession, targetObjectID uint32,
	modifier zoneeffect.Modifier,
) ([][]byte, bool, error) {
	duration := modifier.Duration
	switch modifier.GUID {
	case util.HashID("VerdanthMeleeSlow"):
		// Chunk 536 requests one new stack at the captured rank.
		rank := min(max(modifier.Rank, 1), 3)
		duration = time.Duration(rank+2) * time.Second
		modifier.StackCount = 1
		modifier.MovementSpeedBuff = [...]float32{-0.05, -0.075, -0.1}[rank-1]
		modifier.AttackSpeed = modifier.MovementSpeedBuff
	case util.HashID("CryosBossShock"):
		duration = 2500 * time.Millisecond
	}
	if isFieldMedicSpeedTemplateStatus(modifier.GUID) {
		// Syndrome Shift requests a fresh modifier at the captured rank.
		// Chilled and Slow Nova both author five seconds before recipient scaling.
		duration = 5 * time.Second
	}
	duration = min(duration, e.definition.TimeToDestroyBuffs)
	if duration <= 0 || !isFieldMedicStatusSupported(modifier.GUID) {
		return nil, false, nil
	}
	if e.runtime.registry.isNativeIrreplaceableModifierBlocked(peerSession, targetObjectID, modifier.GUID) {
		return nil, false, nil
	}
	target, isTargetFound := peerSession.zone.NPCs().NPC(targetObjectID)
	if !isTargetFound {
		return nil, false, nil
	}
	duration = zonenpc.CrowdControlDuration(target.Plan, duration)
	expiresAt := e.runtime.now().Add(duration)
	run, err := newCampaignNPCModifierRun(e.runtime.modifierPool)
	if err != nil {
		return nil, false, fmt.Errorf("fieldMedicRun: %w", err)
	}
	run.transferredControl = &transferredControl{npc: peerSession.zone.NPCs(),
		objectID: targetObjectID, instanceID: run.instanceID, modifierID: modifier.GUID}
	reaction := laserModifierReaction{}
	isAdmitted := true
	switch modifier.GUID {
	case util.HashID("StalkerShock"), util.HashID("CryosBossShock"), util.HashID("CitadelSpecialTwo_StunModifier"):
		reaction, isAdmitted, err = e.runtime.registry.admitLaserControlModifierLocked(
			peerSession, e.sourceObjectID, targetObjectID, run.instanceID, sim.AbilityStatusKindStun, e.runtime.now(), expiresAt)
	case util.HashID("SilenceModifier"), util.HashID("CitadelSpecialTwo_SilenceModifier"):
		reaction, isAdmitted, err = e.runtime.registry.admitLaserControlModifierLocked(
			peerSession, e.sourceObjectID, targetObjectID, run.instanceID, sim.AbilityStatusKindSilence, e.runtime.now(), expiresAt)
	default:
		isAdmitted, err = applyFieldMedicNPCStatus(
			peerSession.zone.NPCs(), targetObjectID, run.instanceID, modifier, e.runtime.now(), expiresAt,
		)
		if err == nil && !isAdmitted && target.HitPoint > 0 {
			kind := "root"
			if modifier.GUID == util.HashID("SleepModifier") {
				kind = "sleep"
			}
			if target.BlocksControlModifier(kind, e.runtime.now()) {
				e.runtime.registry.queueControlImmunityLocked(peerSession, e.sourceObjectID, targetObjectID)
			}
		}
	}
	if err != nil {
		isCreated, releaseErr := run.release(e.runtime.modifierPool)
		if isCreated {
			return nil, false, fmt.Errorf("fieldMedicStatusApply: %w",
				errors.Join(err, releaseErr, errors.New("unpublished transfer was already created")))
		}
		return nil, false, fmt.Errorf("fieldMedicStatusApply: %w", errors.Join(err, releaseErr))
	}
	if !isAdmitted {
		isCreated, releaseErr := run.release(e.runtime.modifierPool)
		if isCreated {
			return nil, false, errors.New("rejected transfer was already created")
		}
		if releaseErr != nil {
			return nil, false, fmt.Errorf("fieldMedicRejectedRelease: %w", releaseErr)
		}
		return nil, false, nil
	}
	run.record = zoneeffect.Modifier{
		InstanceID: run.instanceID, GUID: modifier.GUID,
		SourceObjectID: e.sourceObjectID, TargetObjectID: targetObjectID,
		Rank: modifier.Rank, Duration: duration, ExpiresAt: expiresAt,
		Kind:            zoneeffect.ModifierKindDebuff,
		InitiatorObject: modifier.InitiatorObject,
		StackCount:      modifier.StackCount, AttackSpeed: modifier.AttackSpeed,
		MovementSpeedBuff: modifier.MovementSpeedBuff,
	}
	err = peerSession.trackCampaignNPCModifier(run)
	if err == nil {
		err = peerSession.zone.Effect().Put(run.record)
	}
	if err != nil {
		peerSession.untrackCampaignNPCModifier(run)
		clearFieldMedicNPCStatus(
			peerSession.zone.NPCs(), targetObjectID, run.instanceID, modifier.GUID, expiresAt,
		)
		_, _ = run.release(e.runtime.modifierPool)
		return nil, false, fmt.Errorf("fieldMedicTrack: %w", err)
	}
	packet, err := effectraknet.ModifierCreate(effectraknet.ModifierCreateRequest{
		SourceObjectID: e.sourceObjectID, TargetObjectID: targetObjectID,
		ModifierID: modifier.GUID, InstanceID: run.instanceID, Rank: modifier.Rank,
		Duration: duration, Timestamp: e.packet.SourceTime +
			uint64(e.definition.HitDelay/time.Millisecond),
	})
	if err != nil {
		peerSession.zone.Effect().Remove(run.instanceID)
		peerSession.untrackCampaignNPCModifier(run)
		clearFieldMedicNPCStatus(
			peerSession.zone.NPCs(), targetObjectID, run.instanceID, modifier.GUID, expiresAt,
		)
		_, _ = run.release(e.runtime.modifierPool)
		return nil, false, fmt.Errorf("fieldMedicCreate: %w", err)
	}
	expiry := fieldMedicTransferExpiry{
		runtime: e.runtime, sessionKey: e.sessionKey, generation: e.generation,
		targetObjectID: targetObjectID, expiresAt: expiresAt, run: run,
	}
	cancel, err := e.packet.ScheduleProducers([]raknet.ScheduledPacketProducer{{
		Delay: duration, Produce: expiry.produce,
	}})
	if err == nil && cancel == nil {
		err = errors.New("transferred modifier expiry cancellation unavailable")
	}
	if err != nil {
		peerSession.zone.Effect().Remove(run.instanceID)
		peerSession.untrackCampaignNPCModifier(run)
		clearFieldMedicNPCStatus(
			peerSession.zone.NPCs(), targetObjectID, run.instanceID, modifier.GUID, expiresAt,
		)
		_, _ = run.release(e.runtime.modifierPool)
		return nil, false, fmt.Errorf("fieldMedicSchedule: %w", err)
	}
	run.cancel = cancel
	var replacements []nativeUniqueReplacement
	if isVerifiedNativeReplacingModifier(modifier.GUID) {
		replacements, err = e.runtime.prepareNativeUniqueReplacementsLocked(peerSession, run)
		if err != nil {
			cancel()
			peerSession.zone.Effect().Remove(run.instanceID)
			peerSession.untrackCampaignNPCModifier(run)
			isCreated, releaseErr := run.release(e.runtime.modifierPool)
			if isCreated {
				return nil, false, errors.New("unpublished transfer already created")
			}
			return nil, false, fmt.Errorf("fieldMedicUnique: %w", errors.Join(err, releaseErr))
		}
	}
	if !run.create() {
		cancel()
		peerSession.zone.Effect().Remove(run.instanceID)
		peerSession.untrackCampaignNPCModifier(run)
		clearFieldMedicNPCStatus(
			peerSession.zone.NPCs(), targetObjectID, run.instanceID, modifier.GUID, expiresAt,
		)
		_, _ = run.release(e.runtime.modifierPool)
		return nil, false, errors.New("fieldMedicCreateRun: modifier unavailable")
	}
	deletes := e.runtime.commitNativeUniqueReplacementsLocked(e.sessionKey, peerSession, replacements)
	reaction.commit()
	packets := append(deletes, reaction.packets...)
	packets = append(packets, packet)
	attributePacket, attributeErr := fieldMedicSlowAttributes(*peerSession, run.record, e.runtime.now())
	if attributeErr != nil {
		return packets, true, fmt.Errorf("fieldMedicTransferAttributes: %w", attributeErr)
	}
	if attributePacket != nil {
		packets = append(packets, attributePacket)
	}
	return packets, true, nil
}

func (e *fieldMedicActiveSchedule) release() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound) && peerSession.abilityReleaseSession().IsCurrent(e.releaseReservation)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	animationPacket, err := abilityraknet.AnimationReset(
		e.sourceObjectID,
		e.packet.SourceTime+uint64(e.definition.ReleaseDelay/time.Millisecond),
	)
	if err != nil {
		return nil, fmt.Errorf("fieldMedicAnimationReset: %w", err)
	}
	return [][]byte{e.releasePacket, animationPacket}, nil
}

func (e *fieldMedicActiveSchedule) fail(scheduleErr error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	if isCurrent {
		peerSession.abilityReleaseSession().Rollback(e.releaseReservation)
	}
	e.runtime.registry.mutex.Unlock()
	if isCurrent && e.runtime.logger != nil {
		e.runtime.logger.Printf(
			"RakNet Field Medic Active stopped after schedule failure for %s: %v",
			e.sessionKey, scheduleErr,
		)
	}
}

func (r campaignAbilityCommandRuntime) handleFieldMedicActive(
	req campaignCharacterAbilityRequest, peerSession gameplayPeerSession,
	creature game.GameplayCreature, ability zonecontent.HeroAbility,
	sessionKey string, abilityStartTime time.Time,
) ([][]byte, error) {
	definition := ability.Definition
	if ability.ID == 0 || definition.Name != "FieldMedicActive" ||
		definition.Kind != sim.AbilityKindModifierArea || definition.Radius <= 0 ||
		definition.TimeToDestroyBuffs <= 0 || definition.AnimationName == "" {
		r.registry.mutex.Unlock()
		return req.reject("Field Medic Active definition unavailable")
	}
	projected, err := zoneability.ProjectTiming(creature, definition)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("fieldMedicTiming: %w", err)
	}
	manaCost, err := game.ResolveAbilityManaCost(
		projected.ManaCost, creature.DamageProfile.PrimaryAttribute, projected.ManaCoefficient,
		peerSession.isOverdriveActiveAt(abilityStartTime),
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("fieldMedicMana: %w", err)
	}
	if peerSession.deployedManaPoint() < manaCost {
		r.registry.mutex.Unlock()
		return req.reject("power unavailable")
	}
	cooldownKey := zoneability.HeroAbilityCooldown(ability.ID)
	if !peerSession.abilityCooldownSession().IsReady(cooldownKey, abilityStartTime) {
		r.registry.mutex.Unlock()
		return req.reject("Field Medic Active cooldown unavailable")
	}
	cooldown := projected.Cooldown
	start, err := abilityraknet.StartAreaBasic(abilityraknet.AreaBasicStartRequest{
		SyncStamp: req.command.Common.Unknown[0], SourceID: req.command.Common.ObjectID,
		AbilityID: ability.ID, AbilityIndex: req.command.Ability.Index,
		SourceTime: req.packet.SourceTime, AnimationName: projected.AnimationName,
		HitDelay: projected.HitDelay, ReleaseDelay: projected.ReleaseDelay, IsPaymentDeferred: true,
	})
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("fieldMedicStart: %w", err)
	}
	releaseReservation, isReleaseReserved :=
		peerSession.abilityReleaseSession().Reserve(
			abilityStartTime, projected.ReleaseDelay,
		)
	if !isReleaseReserved {
		r.registry.mutex.Unlock()
		return req.reject("Field Medic Active release unavailable")
	}
	err = peerSession.stopPlayerMovement(abilityStartTime)
	if err != nil {
		peerSession.abilityReleaseSession().Rollback(releaseReservation)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("fieldMedicCommit: %w", err)
	}
	schedule := &fieldMedicActiveSchedule{
		runtime: r, packet: req.packet, sessionKey: sessionKey,
		generation: peerSession.generation, sourceObjectID: req.command.Common.ObjectID,
		arenaCastCenter: game.Vec3(peerSession.playerPosition),
		creatureIndex:   peerSession.deployedCreatureIndex, definition: projected,
		payment: manualAbilityPayment{abilityID: ability.ID, key: cooldownKey, manaCost: manaCost,
			duration: cooldown, activation: abilityStartTime, sourceStart: req.packet.SourceTime,
			isManaClamped: true, isGlobalCooldownExempt: projected.GlobalCooldown.IsExempt},
		releaseReservation: releaseReservation, releasePacket: start.Release,
	}
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()
	producers := r.registry.producerGuard.scheduledProducers(
		sessionKey, []raknet.ScheduledPacketProducer{
			{Delay: projected.HitDelay, Produce: schedule.hit},
			{Delay: projected.ReleaseDelay, Produce: schedule.release},
		},
	)
	if req.packet.ScheduleGroupResult != nil {
		_, err = req.packet.ScheduleGroupResult(producers, schedule.fail)
	} else if req.packet.ScheduleGroup != nil {
		_, err = req.packet.ScheduleGroup(producers)
	} else {
		err = errors.New("schedule unavailable")
	}
	if err != nil {
		schedule.fail(err)
		return nil, fmt.Errorf("fieldMedicSchedule: %w", err)
	}
	return append([][]byte{start.Acknowledge}, start.Presentation...), nil
}
