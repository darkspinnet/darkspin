package gameplay

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

type heroStatusAreaTarget struct {
	objectID   uint32
	instanceID uint32
	expiresAt  time.Time
	kind       sim.AbilityStatusKind
}

type heroStatusAreaKey struct {
	abilityID uint32
	targetID  uint32
}

type heroStatusAreaRun struct {
	mutex        sync.Mutex
	npc          *zonenpc.Session
	modifierPool *modifierPool
	targets      []heroStatusAreaTarget
	cancel       raknet.CancelSchedule
	isCleaned    bool
}

func (e *heroStatusAreaRun) Add(target heroStatusAreaTarget) bool {
	if e == nil || target.objectID == 0 || target.instanceID == 0 ||
		target.expiresAt.IsZero() {
		return false
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	if e.isCleaned {
		return false
	}
	e.targets = append(e.targets, target)
	return true
}

func (e *heroStatusAreaRun) Cleanup() []heroStatusAreaTarget {
	if e == nil {
		return nil
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	if e.isCleaned {
		return nil
	}
	e.isCleaned = true
	targets := e.targets
	e.targets = nil
	for _, target := range targets {
		switch target.kind {
		case sim.AbilityStatusKindBanish:
			e.npc.ClearBanishModifier(target.objectID, target.instanceID)
		case sim.AbilityStatusKindCurse:
			e.npc.ClearCurse(target.objectID, target.expiresAt)
		case sim.AbilityStatusKindSlow:
			e.npc.ClearSlowModifier(target.objectID, target.instanceID)
		case sim.AbilityStatusKindStun:
			e.npc.ClearStunModifier(target.objectID, target.instanceID)
		case sim.AbilityStatusKindSilence:
			e.npc.ClearSilenceModifier(target.objectID, target.instanceID)
		case sim.AbilityStatusKindPhysicalVulnerability:
			e.npc.ClearPhysicalDamageVulnerability(
				target.objectID, target.expiresAt,
			)
		}
		_ = e.modifierPool.Release(target.instanceID)
	}
	return targets
}

func (e campaignAreaHitStep) meteorStunsLocked(definition sim.AbilityDefinition, results []zoneability.AreaResult) ([][]byte, error) {
	if definition.StatusKind != sim.AbilityStatusKindStun || definition.StatusDuration <= 0 ||
		definition.RootModifierID != util.HashID("PlasmaRandomModifier") {
		return nil, nil
	}
	packets := make([][]byte, 0, len(results))
	for _, result := range results {
		// Build 103 chunk 904 requests the modifier only when TakeDamage succeeds.
		if result.Damage.IsDefeated || result.Damage.IsDamageImmune || result.Damage.Damage <= 0 {
			continue
		}
		creation, err := e.runtime.damage.admitNPCStunLocked(e.packet, e.sessionKey, e.generation,
			e.command.Common.ObjectID, e.hitTimestamp, result.Damage.ObjectID, definition.RootModifierID, definition.StatusDuration)
		if err != nil {
			return packets, fmt.Errorf("meteorStun[%d]: %w", result.Damage.ObjectID, err)
		}
		if len(creation) != 0 {
			packets = append(packets, creation)
		}
	}
	return packets, nil
}

func (r campaignAbilityCommandRuntime) applyAcceptedHitStatus(
	packet raknet.Packet, sessionKey string, generation uint64,
	sourceObjectID uint32, hitTimestamp uint64, plan zoneability.AreaPlan,
	results []zoneability.AreaResult,
) ([][]byte, error) {
	targetObjectIDs := make([]uint32, 0, len(results))
	for _, result := range results {
		if result.Damage.IsDefeated || (plan.Definition.Name != "MissileTempestSupport" &&
			(result.Damage.IsDamageImmune || result.Damage.Damage <= 0)) {
			continue
		}
		targetObjectIDs = append(targetObjectIDs, result.Damage.ObjectID)
	}
	if plan.Definition.Name == "MissileTempestSupport" {
		// Build 103 chunk 693 requests RocketSlow separately on each hit creature.
		var packets [][]byte
		for _, targetID := range targetObjectIDs {
			added, err := r.applyTargetStatus(packet, sessionKey, generation, sourceObjectID, hitTimestamp, plan, []uint32{targetID})
			if err != nil {
				return packets, fmt.Errorf("flakSlow: %w", err)
			}
			packets = append(packets, added...)
		}
		return packets, nil
	}
	return r.applyTargetStatus(
		packet, sessionKey, generation, sourceObjectID, hitTimestamp,
		plan, targetObjectIDs,
	)
}

func (r campaignAbilityCommandRuntime) applyTargetStatus(
	packet raknet.Packet, sessionKey string, generation uint64,
	sourceObjectID uint32, hitTimestamp uint64, plan zoneability.AreaPlan,
	targetObjectIDs []uint32,
) ([][]byte, error) {
	definition := plan.Definition
	isSupported := definition.StatusKind == sim.AbilityStatusKindSlow ||
		definition.StatusKind == sim.AbilityStatusKindStun ||
		definition.StatusKind == sim.AbilityStatusKindSilence ||
		definition.StatusKind == sim.AbilityStatusKindPhysicalVulnerability
	if !isSupported || definition.StatusDuration <= 0 ||
		definition.RootModifierID == 0 {
		return nil, nil
	}
	run := &heroStatusAreaRun{modifierPool: r.modifierPool}
	messages := make([]raknet.ApplicationMessage, 0, len(targetObjectIDs))
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	if isFound && peerSession.generation == generation && peerSession.binding.Mode == game.ModeArena {
		r.registry.mutex.Unlock()
		return r.applyArenaTargetStatus(sessionKey, generation, sourceObjectID, hitTimestamp, plan, targetObjectIDs)
	}
	if !isFound || peerSession.generation != generation || peerSession.zone == nil {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	run.npc = peerSession.zone.NPCs()
	for index, targetObjectID := range targetObjectIDs {
		target, isTargetFound := run.npc.NPC(targetObjectID)
		if !isTargetFound {
			continue
		}
		if definition.StatusKind == sim.AbilityStatusKindSlow && target.BlocksControlModifier("slow", r.now()) {
			continue
		}
		duration := zonenpc.CrowdControlDuration(target.Plan, definition.StatusDuration)
		expiresAt := r.now().Add(duration)
		instanceID, err := r.modifierPool.Allocate()
		if err != nil {
			r.registry.mutex.Unlock()
			run.Stop()
			return nil, fmt.Errorf("hitStatusModifier[%d]: %w", index, err)
		}
		reaction := laserModifierReaction{}
		isAdmitted := true
		isLaserControl := definition.StatusKind == sim.AbilityStatusKindStun || definition.StatusKind == sim.AbilityStatusKindSilence
		if isLaserControl {
			reaction, isAdmitted, err = r.registry.admitLaserControlModifierLocked(&peerSession,
				sourceObjectID, targetObjectID, instanceID, definition.StatusKind, r.now(), expiresAt)
		} else {
			err = applyAcceptedHitNPCStatus(run.npc, targetObjectID, instanceID, expiresAt, definition)
		}
		if err != nil {
			releaseErr := r.modifierPool.Release(instanceID)
			r.registry.mutex.Unlock()
			run.Stop()
			return nil, fmt.Errorf("hitStatusApply[%d]: %w", index, errors.Join(err, releaseErr))
		}
		if !isAdmitted {
			releaseErr := r.modifierPool.Release(instanceID)
			if releaseErr != nil {
				r.registry.mutex.Unlock()
				run.Stop()
				return nil, fmt.Errorf("hitStatusRejectedRelease: %w", releaseErr)
			}
			continue
		}
		statusTarget := heroStatusAreaTarget{
			objectID: targetObjectID, instanceID: instanceID,
			expiresAt: expiresAt, kind: definition.StatusKind,
		}
		if !run.Add(statusTarget) {
			clearAcceptedHitNPCStatus(
				run.npc, targetObjectID, instanceID, expiresAt, definition.StatusKind,
			)
			releaseErr := r.modifierPool.Release(instanceID)
			if releaseErr != nil {
				r.registry.mutex.Unlock()
				run.Stop()
				return nil, fmt.Errorf("stoppedRelease: %w", releaseErr)
			}
			continue
		}
		messages = append(messages, raknet.ModifierCreatedMessage{
			TargetID: targetObjectID, ModifierGUID: definition.RootModifierID,
			InstanceID:           instanceID,
			DurationMilliseconds: uint32(duration.Milliseconds()),
			StackCount:           1, StartMilliseconds: hitTimestamp, NPCAffixAssetID: 0,
			IsBound: definition.StatusKind == sim.AbilityStatusKindStun,
		})
		if isLaserControl {
			r.registry.queueLaserControlReactionLocked(sessionKey, &peerSession, reaction)
		}
	}
	if len(messages) == 0 {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	if peerSession.heroStatusAreas == nil {
		peerSession.heroStatusAreas = make(map[heroStatusAreaKey]*heroStatusAreaRun)
	}
	key := heroStatusAreaKey{abilityID: plan.AbilityID}
	if definition.Name == "MissileTempestSupport" {
		key.targetID = targetObjectIDs[0]
	}
	previous := peerSession.heroStatusAreas[key]
	peerSession.heroStatusAreas[key] = run
	var removed []heroStatusAreaTarget
	if previous != nil && key.targetID != 0 {
		removed = previous.Cleanup()
	}
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()
	if previous != nil {
		previous.Stop()
	}

	schedule := heroStatusAreaSchedule{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, sourceObjectID: sourceObjectID,
		heroStatusAreaKey: key, definition: definition, run: run,
	}
	producers := []raknet.ScheduledPacketProducer{{
		Delay: definition.StatusDuration, Produce: schedule.expire,
	}}
	producers = r.registry.producerGuard.scheduledProducers(sessionKey, producers)
	cancel, err := packet.ScheduleProducers(producers)
	if err == nil && cancel == nil {
		err = errors.New("nil cancellation")
	}
	if err != nil {
		r.stopAcceptedHitStatus(sessionKey, generation, key, run)
		return nil, fmt.Errorf("hitStatusSchedule: %w", err)
	}
	run.mutex.Lock()
	run.cancel = cancel
	run.mutex.Unlock()

	packets := make([][]byte, 0, len(messages)+len(removed))
	for _, target := range removed {
		deleted, err := raknet.MarshalApplication(raknet.ModifierDeletedMessage{
			TargetID: target.objectID, InstanceID: target.instanceID,
		})
		if err != nil {
			r.stopAcceptedHitStatus(sessionKey, generation, key, run)
			return nil, fmt.Errorf("statusReplace: %w", err)
		}
		packets = append(packets, deleted)
	}
	for index, message := range messages {
		modifierPacket, err := raknet.MarshalApplication(message)
		if err != nil {
			r.stopAcceptedHitStatus(sessionKey, generation, key, run)
			return nil, fmt.Errorf("hitStatusMarshal[%d]: %w", index, err)
		}
		packets = append(packets, modifierPacket)
	}
	return packets, nil
}

func shadowStingBonus(definition sim.AbilityDefinition, creature game.GameplayCreature, damage float32) float32 {
	return min(10+creature.Dexterity*0.25, damage*definition.StatusPhysicalIncrease)
}

func applyAcceptedHitNPCStatus(
	npc *zonenpc.Session, objectID, instanceID uint32, expiresAt time.Time,
	definition sim.AbilityDefinition,
) error {
	switch definition.StatusKind {
	case sim.AbilityStatusKindSlow:
		return npc.ApplySlowModifier(
			objectID, instanceID, expiresAt,
			definition.StatusMovementScale, definition.StatusAttackScale,
		)
	case sim.AbilityStatusKindPhysicalVulnerability:
		return npc.ApplyPhysicalDamageVulnerability(
			objectID, definition.StatusPhysicalFlat, expiresAt,
		)
	default:
		return errors.New("unsupported accepted-hit status")
	}
}

func clearAcceptedHitNPCStatus(
	npc *zonenpc.Session, objectID, instanceID uint32, expiresAt time.Time,
	statusKind sim.AbilityStatusKind,
) {
	switch statusKind {
	case sim.AbilityStatusKindSlow:
		npc.ClearSlowModifier(objectID, instanceID)
	case sim.AbilityStatusKindStun:
		npc.ClearStunModifier(objectID, instanceID)
	case sim.AbilityStatusKindSilence:
		npc.ClearSilenceModifier(objectID, instanceID)
	case sim.AbilityStatusKindPhysicalVulnerability:
		npc.ClearPhysicalDamageVulnerability(objectID, expiresAt)
	}
}

func (r campaignAbilityCommandRuntime) stopAcceptedHitStatus(
	sessionKey string, generation uint64, key heroStatusAreaKey,
	run *heroStatusAreaRun,
) {
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		peerSession.heroStatusAreas[key] == run
	if isCurrent {
		delete(peerSession.heroStatusAreas, key)
		r.registry.sessions[sessionKey] = peerSession
	}
	r.registry.mutex.Unlock()
	if isCurrent {
		run.Stop()
	}
}

func (e *heroStatusAreaRun) Stop() {
	if e == nil {
		return
	}
	e.mutex.Lock()
	cancel := e.cancel
	e.cancel = nil
	e.mutex.Unlock()
	if cancel != nil {
		cancel()
	}
	e.Cleanup()
}

type heroStatusAreaSchedule struct {
	tick           uint32
	isPaymentOnly  bool
	runtime        campaignAbilityCommandRuntime
	packet         raknet.Packet
	sessionKey     string
	generation     uint64
	sourceObjectID uint32
	heroStatusAreaKey
	creatureIndex       uint32
	statusRank          uint32
	durationIncrease    float32
	previousManaPoint   float32
	center              raknet.Vector3
	definition          sim.AbilityDefinition
	run                 *heroStatusAreaRun
	payment             *targetedAreaPayment
	cooldownReservation zoneability.CooldownReservation
	releaseReservation  zoneaction.ReleaseReservation
	releasePacket       []byte
}

func (e heroStatusAreaSchedule) isCurrent(
	peerSession gameplayPeerSession, isFound bool,
) bool {
	return isFound && peerSession.generation == e.generation &&
		peerSession.heroStatusAreas[e.heroStatusAreaKey] == e.run
}

func (e heroStatusAreaSchedule) apply() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !e.isCurrent(peerSession, isFound) {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	var paymentPackets [][]byte
	if e.payment != nil && !e.payment.isPaid && e.tick == 0 {
		var payErr error
		paymentPackets, payErr = e.payment.payAtImpact(e.runtime, &peerSession, e.sourceObjectID, e.creatureIndex)
		if payErr != nil {
			delete(peerSession.heroStatusAreas, e.heroStatusAreaKey)
			peerSession.abilityReleaseSession().Rollback(e.releaseReservation)
			e.runtime.registry.sessions[e.sessionKey] = peerSession
			e.runtime.registry.mutex.Unlock()
			e.run.Stop()
			e.runtime.logger.Printf("RakNet %s impact payment stopped: %v", e.definition.Name, payErr)
			return targetedAreaInterruptedPackets(e.sourceObjectID,
				e.packet.SourceTime+uint64(e.definition.HitDelay/time.Millisecond), e.releasePacket)
		}
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	}
	if e.isPaymentOnly {
		e.runtime.registry.mutex.Unlock()
		return paymentPackets, nil
	}
	if e.tick == 0 && isDeferredStatusMuzzle(e.definition.Name) && e.definition.MuzzleEffectName != "" {
		muzzle, err := raknet.MarshalApplication(raknet.ObjectPresentationMessage{
			Asset: util.HashID(e.definition.MuzzleEffectName), ObjectID: e.sourceObjectID,
		})
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("statusAreaMuzzle: %w", err)
		}
		paymentPackets = append(paymentPackets, muzzle)
		if peerSession.binding.Mode == game.ModeArena {
			e.runtime.registry.queueFieldMedicRealmPacketsLocked(nil, peerSession.binding.GameID,
				[][]byte{muzzle}, peerSession.binding.UserID)
		}
	}
	if peerSession.binding.Mode == game.ModeArena && e.definition.Name == "VoodooTempestSupport" {
		packets, err := e.applyArenaVoodooLocked(peerSession)
		if err != nil && len(paymentPackets) != 0 {
			// Power and cooldown are already committed. A later status
			// failure must not prevent their presentation to the caster.
			if e.runtime.logger != nil {
				e.runtime.logger.Printf("Arena Curse of Weakness failed after payment: %v", err)
			}
			return paymentPackets, nil
		}
		return append(paymentPackets, packets...), err
	}
	if peerSession.binding.Mode == game.ModeArena && e.definition.Name == "SpacetimeRandom" {
		packets, err := e.applyArenaBanishLocked(peerSession)
		return append(paymentPackets, packets...), err
	}
	targets := make([]zonenpc.Snapshot, 0)
	for _, target := range peerSession.zone.NPCs().LiveSnapshots() {
		if target.Faction != zonenpc.FactionNonPlayerAligned ||
			zonegeometry.Distance(game.Vec3(e.center), target.Plan.Position) >=
				e.definition.Radius+target.Plan.SpatialRadius() {
			continue
		}
		if e.definition.StatusKind == sim.AbilityStatusKindBanish {
			at := e.runtime.now()
			if peerSession.zone.NPCs().BanishRemaining(target.Plan.ObjectID, at) > 0 ||
				peerSession.zone.NPCs().IntangibleRemaining(target.Plan.ObjectID, at) > 0 {
				continue
			}
		}
		targets = append(targets, target)
	}
	messages := make([]raknet.ApplicationMessage, 0, len(targets)+1)
	if e.tick == 0 || !e.definition.IsTargetedAreaTemplate {
		messages = append(messages, raknet.DropPresentationMessage{
			Asset: util.HashID(e.definition.ActivationEffectName), Position: e.center,
		})
	}
	for index, target := range targets {
		at := e.runtime.now()
		duration := zonenpc.CrowdControlDuration(target.Plan, e.definition.Duration)
		var control zonenpc.PlayerControlAdmission
		if e.definition.StatusKind == sim.AbilityStatusKindBanish {
			if e.definition.Name == "SpacetimeRandom" && e.definition.RootModifierID == util.HashID("BanishedModifier") {
				var isAdmitted bool
				control, isAdmitted = peerSession.zone.NPCs().PlanPlayerControl(target.Plan.ObjectID,
					zonenpc.HardControlCategory, at, duration)
				if !isAdmitted {
					continue
				}
				duration = control.Duration
			}
		}
		expiresAt := at.Add(duration)
		instanceID, err := e.runtime.modifierPool.Allocate()
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("statusAreaModifier[%d]: %w", index, err)
		}
		reaction := laserModifierReaction{}
		switch e.definition.StatusKind {
		case sim.AbilityStatusKindBanish:
			var isAdmitted bool
			reaction, isAdmitted, err = e.runtime.registry.admitLaserControlModifierLocked(
				&peerSession, e.sourceObjectID, target.Plan.ObjectID, instanceID, sim.AbilityStatusKindBanish, at, expiresAt,
			)
			if err == nil && !isAdmitted {
				releaseErr := e.runtime.modifierPool.Release(instanceID)
				if releaseErr != nil {
					e.runtime.registry.mutex.Unlock()
					return nil, fmt.Errorf("deniedRelease: %w", releaseErr)
				}
				continue
			}
		case sim.AbilityStatusKindCurse:
			err = peerSession.zone.NPCs().ApplyCurseProfile(
				target.Plan.ObjectID, expiresAt, zonenpc.CurseDamageProfile{
					DamageBuff:       e.definition.StatusDamageBuff,
					PhysicalIncrease: e.definition.StatusPhysicalIncrease,
					EnergyIncrease:   e.definition.StatusEnergyIncrease,
				},
			)
		default:
			err = errors.New("unsupported status kind")
		}
		if err != nil {
			releaseErr := e.runtime.modifierPool.Release(instanceID)
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("statusAreaBanish[%d]: %w", index, errors.Join(err, releaseErr))
		}
		remaining := time.Duration(0)
		switch e.definition.StatusKind {
		case sim.AbilityStatusKindBanish:
			remaining = peerSession.zone.NPCs().BanishRemaining(
				target.Plan.ObjectID, e.runtime.now(),
			)
		case sim.AbilityStatusKindCurse:
			remaining = peerSession.zone.NPCs().CurseRemaining(
				target.Plan.ObjectID, e.runtime.now(),
			)
		}
		if remaining == 0 {
			releaseErr := e.runtime.modifierPool.Release(instanceID)
			if releaseErr != nil {
				e.runtime.registry.mutex.Unlock()
				return nil, fmt.Errorf("inactiveRelease: %w", releaseErr)
			}
			continue
		}
		tracked := heroStatusAreaTarget{
			objectID: target.Plan.ObjectID, instanceID: instanceID,
			expiresAt: expiresAt, kind: e.definition.StatusKind,
		}
		if !e.run.Add(tracked) {
			switch e.definition.StatusKind {
			case sim.AbilityStatusKindBanish:
				peerSession.zone.NPCs().ClearBanishModifier(target.Plan.ObjectID, instanceID)
			case sim.AbilityStatusKindCurse:
				peerSession.zone.NPCs().ClearCurse(target.Plan.ObjectID, expiresAt)
			}
			releaseErr := e.runtime.modifierPool.Release(instanceID)
			if releaseErr != nil {
				e.runtime.registry.mutex.Unlock()
				return nil, fmt.Errorf("stoppedRelease: %w", releaseErr)
			}
			continue
		}
		messages = append(messages, raknet.ModifierCreatedMessage{
			TargetID:             target.Plan.ObjectID,
			ModifierGUID:         e.definition.RootModifierID,
			InstanceID:           instanceID,
			DurationMilliseconds: uint32(duration.Milliseconds()),
			StackCount:           1, StartMilliseconds: e.packet.SourceTime +
				uint64(e.definition.HitDelay/time.Millisecond),
			NPCAffixAssetID: 0,
		})
		if e.definition.StatusKind == sim.AbilityStatusKindBanish {
			peerSession.zone.NPCs().RecordPlayerControl(control)
			e.runtime.registry.queueLaserControlReactionLocked(e.sessionKey, &peerSession, reaction)
		}
	}
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	packets := paymentPackets
	for index, message := range messages {
		packet, err := raknet.MarshalApplication(message)
		if err != nil {
			return nil, fmt.Errorf("statusAreaApplyMarshal[%d]: %w", index, err)
		}
		packets = append(packets, packet)
	}
	return packets, nil
}

func isDeferredStatusMuzzle(name string) bool {
	return name == "VoodooTempestSupport" || name == "SpacetimeRandom"
}

func (e heroStatusAreaSchedule) release() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	return [][]byte{e.releasePacket}, nil
}

func (e heroStatusAreaSchedule) expire() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	if isCurrent {
		delete(peerSession.heroStatusAreas, e.heroStatusAreaKey)
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	}
	e.runtime.registry.mutex.Unlock()
	targets := e.run.Cleanup()
	if !isCurrent || len(targets) == 0 {
		return nil, nil
	}
	packets := make([][]byte, 0, len(targets))
	for index, target := range targets {
		packet, err := raknet.MarshalApplication(raknet.ModifierDeletedMessage{
			TargetID: target.objectID, InstanceID: target.instanceID,
		})
		if err != nil {
			return nil, fmt.Errorf("statusAreaDelete[%d]: %w", index, err)
		}
		packets = append(packets, packet)
	}
	return packets, nil
}

func (e heroStatusAreaSchedule) fail(scheduleErr error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	if isCurrent {
		delete(peerSession.heroStatusAreas, e.heroStatusAreaKey)
		if e.payment == nil {
			_ = peerSession.setCampaignCharacterManaPoints(e.creatureIndex, e.previousManaPoint)
			peerSession.abilityCooldownSession().Rollback(e.cooldownReservation)
		}
		if e.payment == nil || !e.payment.isPaid {
			peerSession.abilityReleaseSession().Rollback(e.releaseReservation)
		}
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	}
	e.runtime.registry.mutex.Unlock()
	if !isCurrent {
		return
	}
	e.run.Stop()
	e.runtime.logger.Printf(
		"RakNet hero status area stopped after schedule failure for %s: %v",
		e.sessionKey, scheduleErr,
	)
}

func (r campaignAbilityCommandRuntime) handleHeroStatusArea(
	req campaignCharacterAbilityRequest, peerSession gameplayPeerSession,
	creature game.GameplayCreature, definition sim.AbilityDefinition,
	activeAbilityID uint32, sessionKey string, abilityStartTime time.Time,
) ([][]byte, error) {
	isStatusSupported := definition.StatusKind == sim.AbilityStatusKindBanish ||
		definition.StatusKind == sim.AbilityStatusKindCurse
	if activeAbilityID == 0 || definition.Kind != sim.AbilityKindStatusArea ||
		!isStatusSupported ||
		definition.Range <= 0 || definition.Radius <= 0 ||
		definition.Duration <= 0 || definition.RootModifierID == 0 ||
		definition.AnimationName == "" || definition.ActivationEffectName == "" {
		r.registry.mutex.Unlock()
		return req.reject("status area definition unavailable")
	}
	center := req.command.Ability.TargetPosition
	if !isReportedZonePosition(center) {
		center = req.command.Ability.CursorPosition
	}
	admissionRange := heroAbilityAdmissionRange(creature, definition)
	if !isReportedZonePosition(center) || !isFiniteZonePosition(center) ||
		!isInsideZoneTrigger(peerSession.playerPosition, center, admissionRange) {
		r.registry.mutex.Unlock()
		return req.reject("status area position unavailable")
	}
	if peerSession.heroStatusAreas[heroStatusAreaKey{abilityID: activeAbilityID}] != nil {
		r.registry.mutex.Unlock()
		return req.reject("status area already active")
	}
	projected, err := zoneability.ProjectTiming(creature, definition)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("statusAreaTiming: %w", err)
	}
	if peerSession.binding.Mode == game.ModeChain {
		projected.Duration, err = projectRecipientModifierDuration(projected.Duration, 1<<5,
			game.GameplayCreature{}, creature.PartAttribute[equipmentDebuffDurationIncrease])
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("statusDebuffDuration: %w", err)
		}
	}
	if projected.IsTargetedAreaTemplate {
		projected.NumberOfTicks, err = game.ResolveTargetedAreaTickCount(
			projected.NumberOfTicks, creature.AreaDurationIncrease,
		)
	} else if projected.IsAreaDurationScaled {
		projected.NumberOfTicks, err = game.ResolveAreaDurationCount(
			projected.NumberOfTicks, creature.AreaDurationIncrease,
		)
	}
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("statusAreaDuration: %w", err)
	}
	manaCost, err := game.ResolveAbilityManaCost(
		projected.ManaCost, creature.DamageProfile.PrimaryAttribute,
		projected.ManaCoefficient, peerSession.isOverdriveActiveAt(abilityStartTime),
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("statusAreaMana: %w", err)
	}
	if peerSession.deployedManaPoint() < manaCost {
		r.registry.mutex.Unlock()
		return req.reject("power unavailable")
	}
	remainingManaPoint := peerSession.deployedManaPoint() - manaCost
	previousManaPoint := peerSession.deployedManaPoint()
	cooldownKey := zoneability.HeroAbilityCooldown(activeAbilityID)
	payment := newTargetedAreaPayment(projected, activeAbilityID, cooldownKey, manaCost, abilityStartTime, req.packet.SourceTime)
	if payment != nil && !peerSession.abilityCooldownSession().IsReady(cooldownKey, abilityStartTime) {
		r.registry.mutex.Unlock()
		return req.reject("status area cooldown unavailable")
	}
	muzzleEffectName := projected.MuzzleEffectName
	if isDeferredStatusMuzzle(projected.Name) {
		muzzleEffectName = ""
	}
	start, err := abilityraknet.StartAreaBasic(abilityraknet.AreaBasicStartRequest{
		SyncStamp: req.command.Common.Unknown[0], SourceID: req.command.Common.ObjectID,
		AbilityID: activeAbilityID, AbilityIndex: req.command.Ability.Index,
		SourceTime: req.packet.SourceTime, AnimationName: projected.AnimationName,
		MuzzleEffectName: muzzleEffectName,
		HitDelay:         projected.HitDelay, ReleaseDelay: projected.ReleaseDelay,
		Cooldown: projected.Cooldown, IsPaymentDeferred: payment != nil,
	})
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("statusAreaStart: %w", err)
	}
	var manaPacket []byte
	var cooldownReservation zoneability.CooldownReservation
	if payment == nil {
		manaPacket, err = abilityraknet.Mana(req.command.Common.ObjectID, remainingManaPoint)
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("statusAreaManaPacket: %w", err)
		}
		var isCooldownReserved bool
		cooldownReservation, isCooldownReserved = peerSession.abilityCooldownSession().Reserve(cooldownKey,
			abilityStartTime, projected.Cooldown)
		if !isCooldownReserved {
			r.registry.mutex.Unlock()
			return req.reject("status area cooldown unavailable")
		}
	}
	releaseReservation, isReleaseReserved :=
		peerSession.abilityReleaseSession().Reserve(
			abilityStartTime, projected.ReleaseDelay,
		)
	if !isReleaseReserved {
		peerSession.abilityCooldownSession().Rollback(cooldownReservation)
		r.registry.mutex.Unlock()
		return req.reject("status area release unavailable")
	}
	err = peerSession.stopPlayerMovement(abilityStartTime)
	if err == nil && payment == nil {
		err = peerSession.setDeployedManaPoints(remainingManaPoint)
	}
	if err != nil {
		peerSession.abilityCooldownSession().Rollback(cooldownReservation)
		peerSession.abilityReleaseSession().Rollback(releaseReservation)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("statusAreaCommit: %w", err)
	}
	run := &heroStatusAreaRun{modifierPool: r.modifierPool}
	if peerSession.zone != nil {
		run.npc = peerSession.zone.NPCs()
	}
	if peerSession.heroStatusAreas == nil {
		peerSession.heroStatusAreas = make(map[heroStatusAreaKey]*heroStatusAreaRun)
	}
	peerSession.heroStatusAreas[heroStatusAreaKey{abilityID: activeAbilityID}] = run
	generation := peerSession.generation
	creatureIndex := peerSession.deployedCreatureIndex
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()

	schedule := heroStatusAreaSchedule{
		runtime: r, packet: req.packet, sessionKey: sessionKey,
		generation: generation, sourceObjectID: req.command.Common.ObjectID,
		heroStatusAreaKey: heroStatusAreaKey{abilityID: activeAbilityID}, creatureIndex: creatureIndex,
		statusRank:        uint32(max(int32(1), req.command.Ability.Rank)),
		durationIncrease:  creature.PartAttribute[equipmentDebuffDurationIncrease],
		previousManaPoint: previousManaPoint, center: center,
		definition: projected, run: run,
		payment:             payment,
		cooldownReservation: cooldownReservation,
		releaseReservation:  releaseReservation, releasePacket: start.Release,
	}
	tickCount := max(uint32(1), projected.NumberOfTicks)
	if projected.IsTargetedAreaTemplate {
		tickCount = projected.NumberOfTicks
	}
	producers := make([]raknet.ScheduledPacketProducer, 0, tickCount+2)
	if tickCount == 0 && payment != nil {
		paymentStep := schedule
		paymentStep.isPaymentOnly = true
		producers = append(producers, raknet.ScheduledPacketProducer{Delay: projected.HitDelay, Produce: paymentStep.apply})
	}
	for tick := uint32(0); tick < tickCount; tick++ {
		pulse := schedule
		pulse.tick = tick
		producers = append(producers, raknet.ScheduledPacketProducer{
			Delay:   projected.HitDelay + time.Duration(tick)*projected.TickDuration,
			Produce: pulse.apply,
		})
	}
	producers = append(producers,
		raknet.ScheduledPacketProducer{
			Delay: projected.ReleaseDelay, Produce: schedule.release,
		},
		raknet.ScheduledPacketProducer{
			Delay: projected.HitDelay + max(0, time.Duration(tickCount)-1)*
				projected.TickDuration + projected.Duration,
			Produce: schedule.expire,
		},
	)
	producers = r.registry.producerGuard.scheduledProducers(sessionKey, producers)
	var cancel raknet.CancelSchedule
	if req.packet.ScheduleGroupResult != nil {
		cancel, err = req.packet.ScheduleGroupResult(producers, schedule.fail)
	} else if req.packet.ScheduleGroup != nil {
		cancel, err = req.packet.ScheduleGroup(producers)
	} else {
		err = errors.New("schedule unavailable")
	}
	if err != nil {
		schedule.fail(err)
		return nil, fmt.Errorf("statusAreaSchedule: %w", err)
	}
	run.mutex.Lock()
	run.cancel = cancel
	run.mutex.Unlock()
	r.logger.Printf(
		"RakNet hero status area accepted ability=%s source=%d center=(%g,%g,%g)",
		projected.Name, req.command.Common.ObjectID, center.X, center.Y, center.Z,
	)
	packets := [][]byte{start.Acknowledge}
	if manaPacket != nil {
		packets = append(packets, manaPacket)
	}
	packets = append(packets, start.Presentation...)
	return packets, nil
}
