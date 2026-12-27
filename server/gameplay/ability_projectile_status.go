package gameplay

import (
	"context"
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
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

type heroProjectileStatusRun struct {
	activationID      uint64
	arena             *arenaProjectileStatusRun
	mutex             sync.Mutex
	projectile        *abilityraknet.ProjectileRun
	npc               *zonenpc.Session
	modifierPool      *modifierPool
	targetID          uint32
	instanceID        uint32
	expiresAt         time.Time
	statusKind        sim.AbilityStatusKind
	splashTargets     []heroProjectileStatusDelete
	cancel            raknet.CancelSchedule
	isApplied         bool
	completedTick     uint32
	definition        sim.AbilityDefinition
	creature          game.GameplayCreature
	sourceObjectID    uint32
	lastScanPosition  game.Vec3
	isScanPositionSet bool
	isCleaned         bool
}

func (e *heroProjectileStatusRun) advanceScanPosition(
	position game.Vec3,
) (game.Vec3, game.Vec3) {
	if e == nil {
		return position, position
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	previous := position
	if e.isScanPositionSet {
		previous = e.lastScanPosition
	}
	e.lastScanPosition = position
	e.isScanPositionSet = true
	return previous, position
}

func (e *heroProjectileStatusRun) Stop() {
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
	if e.projectile != nil {
		e.projectile.Finish()
	}
	if e.arena != nil {
		return
	}
	e.Cleanup()
	e.CleanupSplash()
}

func (e *heroProjectileStatusRun) Apply(
	instanceID uint32, expiresAt time.Time,
) bool {
	if e == nil || instanceID == 0 || expiresAt.IsZero() {
		return false
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	if e.isCleaned || e.isApplied {
		return false
	}
	e.instanceID = instanceID
	e.expiresAt = expiresAt
	e.isApplied = true
	return true
}

func (e *heroProjectileStatusRun) IsApplied() bool {
	if e == nil {
		return false
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	return e.isApplied && !e.isCleaned
}

func (e *heroProjectileStatusRun) ApplySplash(
	targetID uint32, instanceID uint32, expiresAt time.Time,
) bool {
	if e == nil || targetID == 0 || instanceID == 0 || expiresAt.IsZero() {
		return false
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	if e.isCleaned {
		return false
	}
	for _, target := range e.splashTargets {
		if target.targetID == targetID {
			return false
		}
	}
	e.splashTargets = append(e.splashTargets, heroProjectileStatusDelete{
		targetID: targetID, instanceID: instanceID, expiresAt: expiresAt,
	})
	return true
}

func (e *heroProjectileStatusRun) HasSplash(targetID uint32) bool {
	if e == nil || targetID == 0 {
		return false
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	for _, target := range e.splashTargets {
		if target.targetID == targetID {
			return true
		}
	}
	return false
}

func (e *heroProjectileStatusRun) Splash(
	targetID uint32,
) (heroProjectileStatusDelete, bool) {
	if e == nil || targetID == 0 {
		return heroProjectileStatusDelete{}, false
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	for _, target := range e.splashTargets {
		if target.targetID == targetID {
			return target, true
		}
	}
	return heroProjectileStatusDelete{}, false
}

func (e *heroProjectileStatusRun) AdvanceSplashTick(targetID uint32) {
	if e == nil || targetID == 0 {
		return
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	for index := range e.splashTargets {
		if e.splashTargets[index].targetID == targetID {
			e.splashTargets[index].completedTick++
			return
		}
	}
}

func (e *heroProjectileStatusRun) RemoveSplash(
	targetID uint32, expiresAt time.Time,
) heroProjectileStatusDelete {
	if e == nil || targetID == 0 || expiresAt.IsZero() {
		return heroProjectileStatusDelete{}
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	for index, target := range e.splashTargets {
		if target.targetID != targetID || target.expiresAt != expiresAt {
			continue
		}
		e.clearSplashStatus(target)
		_ = e.modifierPool.Release(target.instanceID)
		e.splashTargets = append(
			e.splashTargets[:index], e.splashTargets[index+1:]...,
		)
		return target
	}
	return heroProjectileStatusDelete{}
}

// RemoveFearTarget detaches one Terrified modifier without ending the shared
// projectile run. Splash targets that remain alive keep their own duration.
func (e *heroProjectileStatusRun) RemoveFearTarget(
	targetID uint32,
) (heroProjectileStatusDelete, error) {
	if e == nil || targetID == 0 {
		return heroProjectileStatusDelete{}, nil
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	if e.statusKind != sim.AbilityStatusKindFear || e.isCleaned {
		return heroProjectileStatusDelete{}, nil
	}
	if e.targetID == targetID && e.isApplied {
		deleted := heroProjectileStatusDelete{
			targetID: e.targetID, instanceID: e.instanceID, expiresAt: e.expiresAt,
		}
		e.npc.ClearFear(e.targetID, e.expiresAt)
		releaseErr := e.modifierPool.Release(e.instanceID)
		e.instanceID = 0
		e.expiresAt = time.Time{}
		e.isApplied = false
		if releaseErr != nil {
			return deleted, fmt.Errorf("fearModifierRelease: %w", releaseErr)
		}
		return deleted, nil
	}
	for index, target := range e.splashTargets {
		if target.targetID != targetID {
			continue
		}
		e.clearSplashStatus(target)
		releaseErr := e.modifierPool.Release(target.instanceID)
		e.splashTargets = append(
			e.splashTargets[:index], e.splashTargets[index+1:]...,
		)
		if releaseErr != nil {
			return target, fmt.Errorf("fearSplashRelease: %w", releaseErr)
		}
		return target, nil
	}
	return heroProjectileStatusDelete{}, nil
}

func (e *heroProjectileStatusRun) Cleanup() heroProjectileStatusDelete {
	if e == nil {
		return heroProjectileStatusDelete{}
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	if e.isCleaned {
		return heroProjectileStatusDelete{}
	}
	e.isCleaned = true
	if e.isApplied {
		switch e.statusKind {
		case sim.AbilityStatusKindFear:
			e.npc.ClearFear(e.targetID, e.expiresAt)
		case sim.AbilityStatusKindCurse:
			e.npc.ClearAffliction(e.targetID, e.expiresAt)
		case sim.AbilityStatusKindStun:
			e.npc.ClearStunModifier(e.targetID, e.instanceID)
		case sim.AbilityStatusKindRoot:
			e.npc.ClearRootModifier(e.targetID, e.instanceID)
		}
		_ = e.modifierPool.Release(e.instanceID)
	}
	return heroProjectileStatusDelete{
		targetID: e.targetID, instanceID: e.instanceID,
	}
}

func (e *heroProjectileStatusRun) CleanupSplash() []heroProjectileStatusDelete {
	if e == nil {
		return nil
	}
	e.mutex.Lock()
	targets := e.splashTargets
	e.splashTargets = nil
	e.mutex.Unlock()
	for _, target := range targets {
		e.clearSplashStatus(target)
		_ = e.modifierPool.Release(target.instanceID)
	}
	return targets
}

func (e *heroProjectileStatusRun) clearSplashStatus(
	target heroProjectileStatusDelete,
) {
	switch e.statusKind {
	case sim.AbilityStatusKindFear:
		e.npc.ClearFear(target.targetID, target.expiresAt)
	case sim.AbilityStatusKindCurse:
		e.npc.ClearAffliction(target.targetID, target.expiresAt)
	case sim.AbilityStatusKindStun:
		e.npc.ClearStunModifier(target.targetID, target.instanceID)
	}
}

type heroProjectileStatusDelete struct {
	targetID      uint32
	instanceID    uint32
	expiresAt     time.Time
	completedTick uint32
}

type heroProjectileStatusSchedule struct {
	payment            *targetedAreaPayment
	runtime            campaignAbilityCommandRuntime
	packet             raknet.Packet
	sessionKey         string
	generation         uint64
	sourceObjectID     uint32
	targetObjectID     uint32
	projectileObjectID uint32
	creatureIndex      uint32
	impactDeadline     time.Duration
	sourcePosition     game.Vec3
	targetPosition     raknet.Vector3
	travelDistance     float32
	actorFootprint     float32
	geometry           zonenpc.ProjectileGeometry
	facing             raknet.Vector3
	creature           game.GameplayCreature
	definition         sim.AbilityDefinition
	damage             game.DamageRange
	binding            game.GameplayBinding
	run                *heroProjectileStatusRun
	releaseReservation zoneaction.ReleaseReservation
	releasePacket      []byte
}

type heroProjectileStatusStep struct {
	schedule heroProjectileStatusSchedule
	deadline time.Duration
}

func (e heroProjectileStatusStep) advance() ([][]byte, error) {
	registry := e.schedule.runtime.registry
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	peerSession, isFound := registry.sessions[e.schedule.sessionKey]
	if !e.schedule.isCurrent(peerSession, isFound) {
		return nil, nil
	}
	if peerSession.isCampaignWindupInterrupted(e.schedule.sourceObjectID, e.schedule.creatureIndex, e.schedule.runtime.now()) ||
		!peerSession.abilityReleaseSession().IsCurrent(e.schedule.releaseReservation) {
		delete(peerSession.heroProjectileRuns, e.schedule.projectileObjectID)
		registry.sessions[e.schedule.sessionKey] = peerSession
		e.schedule.run.projectile.Finish()
		return [][]byte{e.schedule.releasePacket}, nil
	}
	paymentPackets, err := e.schedule.payment.payAtImpact(e.schedule.runtime, &peerSession,
		e.schedule.sourceObjectID, e.schedule.creatureIndex)
	if err != nil {
		return nil, fmt.Errorf("projectileStatusPayment: %w", err)
	}
	registry.sessions[e.schedule.sessionKey] = peerSession
	packets, err := e.schedule.run.projectile.Advance(context.Background(), e.deadline)
	if err != nil {
		return nil, fmt.Errorf("projectileStatusAdvance: %w", err)
	}
	return append(paymentPackets, packets...), nil
}

func (e heroProjectileStatusStep) tick() ([][]byte, error) {
	return e.schedule.tick(e.deadline)
}

func (e heroProjectileStatusSchedule) isCurrent(
	peerSession gameplayPeerSession, isFound bool,
) bool {
	return isFound && peerSession.generation == e.generation &&
		peerSession.heroProjectileRuns[e.projectileObjectID] == e.run
}

// Called with the registry locked. The status owns the selected target for its lifetime.
func (e heroProjectileStatusSchedule) applyTerrifyLocked(peerSession gameplayPeerSession, target zonenpc.Snapshot, packets [][]byte) ([][]byte, error) {
	impactPosition := raknet.Vector3(target.Plan.Position)
	at := e.runtime.now()
	control, isAllowed := peerSession.planHeroHardControl(e.sourceObjectID, e.targetObjectID, at, e.definition.StatusDuration)
	if !isAllowed || target.BlocksTerrify(at) {
		e.runtime.registry.queueControlImmunityLocked(&peerSession, e.sourceObjectID, e.targetObjectID)
		e.runtime.registry.mutex.Unlock()
		return e.finishTerrifyFear(impactPosition, false, packets)
	}
	// Build 103 chunk 418 marks both primary curses as DoTs. Only the
	// non-DoT splash qualifies for attribute 93 at 0x9de36f.
	duration := control.Duration
	expiresAt := at.Add(duration)
	instanceID, err := e.runtime.modifierPool.Allocate()
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("projectileStatusModifier: %w", err)
	}
	isAdmitted := true
	if e.definition.StatusKind == sim.AbilityStatusKindRoot {
		isAdmitted, err = peerSession.zone.NPCs().AdmitTerrifyFreezeModifier(e.targetObjectID, instanceID, e.runtime.now(), expiresAt)
	} else {
		err = peerSession.zone.NPCs().ApplyFear(e.targetObjectID, expiresAt)
	}
	if err != nil {
		releaseErr := e.runtime.modifierPool.Release(instanceID)
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("projectileStatusApply: %w", errors.Join(err, releaseErr))
	}
	if !isAdmitted {
		releaseErr := e.runtime.modifierPool.Release(instanceID)
		e.runtime.registry.mutex.Unlock()
		if releaseErr != nil {
			return nil, fmt.Errorf("deniedRelease: %w", releaseErr)
		}
		return packets, nil
	}
	if !e.run.Apply(instanceID, expiresAt) {
		e.clearStatus(peerSession.zone.NPCs(), instanceID, expiresAt)
		_ = e.runtime.modifierPool.Release(instanceID)
		e.runtime.registry.mutex.Unlock()
		return packets, nil
	}
	peerSession.zone.NPCs().RecordPlayerControl(control)
	err = e.scheduleShortFear(e.targetObjectID, duration)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("terrifyExpiry: %w", err)
	}
	modifierPacket, err := raknet.MarshalApplication(raknet.ModifierCreatedMessage{
		TargetID: e.targetObjectID, ModifierGUID: e.definition.RootModifierID,
		InstanceID:           instanceID,
		DurationMilliseconds: uint32(duration.Milliseconds()),
		StackCount:           1,
		StartMilliseconds:    e.packet.SourceTime + uint64(e.impactDeadline/time.Millisecond),
		NPCAffixAssetID:      0,
	})
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("projectileStatusModifierMarshal: %w", err)
	}
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	packets = append(packets, modifierPacket)
	return e.finishTerrifyFear(impactPosition, true, packets)
}

func (e heroProjectileStatusSchedule) finishTerrifyFear(
	impactPosition raknet.Vector3, isPrimaryAffected bool, packets [][]byte,
) ([][]byte, error) {
	if e.definition.StatusKind != sim.AbilityStatusKindFear {
		return packets, nil
	}
	timestamp := e.packet.SourceTime + uint64(e.impactDeadline/time.Millisecond)
	splashPackets, splashTargetIDs, err := e.applyTerrifySplash(impactPosition, timestamp)
	if err != nil {
		return nil, fmt.Errorf("projectileStatusSplash: %w", err)
	}
	packets = append(packets, splashPackets...)
	if isPrimaryAffected {
		splashTargetIDs = append([]uint32{e.targetObjectID}, splashTargetIDs...)
	}
	for _, targetObjectID := range splashTargetIDs {
		fleePackets, err := e.runtime.startTerrifyFlee(e.packet, e.sessionKey, e.generation,
			targetObjectID, e.sourceObjectID, timestamp)
		if err != nil {
			return nil, fmt.Errorf("terrifyFlee[%d]: %w", targetObjectID, err)
		}
		packets = append(packets, fleePackets...)
	}
	return packets, nil
}

func (e heroProjectileStatusSchedule) applyTerrifySplash(
	center raknet.Vector3, timestamp uint64,
) ([][]byte, []uint32, error) {
	if e.definition.SecondaryModifierID == 0 || e.definition.Radius <= 0 {
		return nil, nil, nil
	}
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !e.isCurrent(peerSession, isFound) {
		e.runtime.registry.mutex.Unlock()
		return nil, nil, nil
	}
	type splashModifier struct {
		targetID   uint32
		instanceID uint32
		duration   time.Duration
	}
	modifiers := make([]splashModifier, 0)
	at := e.runtime.now()
	for _, candidate := range peerSession.zone.NPCs().LiveSnapshots() {
		if candidate.Plan.ObjectID == e.targetObjectID || candidate.Plan.IsFixture ||
			!candidate.IsPublished || candidate.HitPoint <= 0 || candidate.IsIntangibleAt(at) ||
			candidate.Faction != zonenpc.FactionNonPlayerAligned ||
			candidate.Plan.Position.Sub(game.Vec3(center)).Length() >= e.definition.Radius+candidate.Plan.SpatialRadius() {
			continue
		}
		control, isAllowed := peerSession.planHeroHardControl(e.sourceObjectID, candidate.Plan.ObjectID, at, e.definition.StatusDuration)
		if !isAllowed || candidate.BlocksTerrify(at) {
			e.runtime.registry.queueControlImmunityLocked(&peerSession, e.sourceObjectID, candidate.Plan.ObjectID)
			continue
		}
		duration := zonenpc.CrowdControlDuration(candidate.Plan, control.Duration)
		expiresAt := at.Add(duration)
		err := peerSession.zone.NPCs().ApplyFear(candidate.Plan.ObjectID, expiresAt)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, nil, fmt.Errorf("splashFear: %w", err)
		}
		instanceID, err := e.runtime.modifierPool.Allocate()
		if err != nil {
			peerSession.zone.NPCs().ClearFear(candidate.Plan.ObjectID, expiresAt)
			e.runtime.registry.mutex.Unlock()
			return nil, nil, fmt.Errorf("splashModifier: %w", err)
		}
		if !e.run.ApplySplash(candidate.Plan.ObjectID, instanceID, expiresAt) {
			peerSession.zone.NPCs().ClearFear(candidate.Plan.ObjectID, expiresAt)
			_ = e.runtime.modifierPool.Release(instanceID)
			continue
		}
		peerSession.zone.NPCs().RecordPlayerControl(control)
		err = e.scheduleShortFear(candidate.Plan.ObjectID, duration)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, nil, fmt.Errorf("terrifySplashExpiry: %w", err)
		}
		modifiers = append(modifiers, splashModifier{
			targetID: candidate.Plan.ObjectID, instanceID: instanceID, duration: duration,
		})
	}
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	packets := make([][]byte, 0, len(modifiers))
	targetObjectIDs := make([]uint32, 0, len(modifiers))
	for index, modifier := range modifiers {
		packet, err := raknet.MarshalApplication(raknet.ModifierCreatedMessage{
			TargetID:             modifier.targetID,
			ModifierGUID:         e.definition.SecondaryModifierID,
			InstanceID:           modifier.instanceID,
			DurationMilliseconds: uint32(modifier.duration.Milliseconds()),
			StackCount:           1, StartMilliseconds: timestamp, NPCAffixAssetID: 0,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("splashMarshal[%d]: %w", index, err)
		}
		packets = append(packets, packet)
		targetObjectIDs = append(targetObjectIDs, modifier.targetID)
	}
	return packets, targetObjectIDs, nil
}

func (e heroProjectileStatusSchedule) tick(
	deadline time.Duration,
) ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !e.isCurrent(peerSession, isFound) || !e.run.IsApplied() {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	target, isTargetFound := peerSession.zone.NPCs().NPC(e.targetObjectID)
	if !isTargetFound || target.IsDefeated || target.HitPoint <= 0 {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	definition := e.definition
	definition.MinimumDamage = definition.MinimumDamagePerTick
	definition.MaximumDamage = definition.MaximumDamagePerTick
	plan := zoneability.AreaPlan{
		SourceObjectID: e.sourceObjectID, AbilityID: util.HashID(definition.Name), IsSingleTarget: true,
		Definition: definition, Damage: e.damage,
		Center: target.Plan.Position, Target: []zonenpc.Snapshot{target},
	}
	results, err := zoneability.CommitArea(
		peerSession.zone.Population().Random(), peerSession.zone.NPCs(), plan,
		e.creature, peerSession.binding.Difficulty, e.runtime.program.Critical,
	)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("projectileStatusDamage: %w", err)
	}
	e.run.mutex.Lock()
	e.run.completedTick++
	e.run.mutex.Unlock()
	transitions := make([]campaignDamageTransition, 0, len(results))
	for index, result := range results {
		transition, transitionErr := peerSession.applyCampaignDamageTransition(result.Damage)
		if transitionErr != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("projectileStatusTransition[%d]: %w", index, transitionErr)
		}
		transitions = append(transitions, transition)
	}
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	packets, err := e.runtime.damage.publishAreaResults(
		e.packet, e.sessionKey, e.generation, e.sourceObjectID,
		e.packet.SourceTime+uint64(deadline/time.Millisecond), e.binding,
		results, transitions, nil, false,
	)
	if err != nil {
		return nil, fmt.Errorf("projectileStatusPublish: %w", err)
	}
	return packets, nil
}

func (e heroProjectileStatusSchedule) finish() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	if isCurrent {
		delete(peerSession.heroProjectileRuns, e.projectileObjectID)
		e.run.cancel = nil
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	}
	e.runtime.registry.mutex.Unlock()
	if !isCurrent {
		return nil, nil
	}
	if e.run.projectile != nil {
		e.run.projectile.Finish()
	}
	deleted := e.run.Cleanup()
	deletedTargets := e.run.CleanupSplash()
	if deleted.instanceID != 0 {
		deletedTargets = append([]heroProjectileStatusDelete{deleted}, deletedTargets...)
	}
	if len(deletedTargets) == 0 {
		return nil, nil
	}
	packets := make([][]byte, 0, len(deletedTargets))
	for index, target := range deletedTargets {
		packet, err := raknet.MarshalApplication(raknet.ModifierDeletedMessage{
			TargetID: target.targetID, InstanceID: target.instanceID,
		})
		if err != nil {
			return nil, fmt.Errorf("projectileStatusDelete[%d]: %w", index, err)
		}
		packets = append(packets, packet)
		if e.definition.StatusKind == sim.AbilityStatusKindFear {
			restartPackets, restartErr := e.runtime.npc.restartAfterTerrify(
				e.packet, e.sessionKey, e.generation, target.targetID,
				e.packet.SourceTime+uint64((e.impactDeadline+e.definition.StatusDuration)/time.Millisecond),
			)
			if restartErr != nil {
				if e.runtime.logger != nil {
					e.runtime.logger.Printf("RakNet Terrifying Curse restart failed target=%d: %v",
						target.targetID, restartErr)
				}
				continue
			}
			packets = append(packets, restartPackets...)
		}
	}
	return packets, nil
}

func (e heroProjectileStatusSchedule) release() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	packets, err := e.run.projectile.Advance(
		context.Background(), e.definition.ReleaseDelay,
	)
	if err != nil {
		return nil, fmt.Errorf("projectileStatusRelease: %w", err)
	}
	return append(packets, e.releasePacket), nil
}

func (e heroProjectileStatusSchedule) clearStatus(
	npc *zonenpc.Session, instanceID uint32, expiresAt time.Time,
) {
	switch e.definition.StatusKind {
	case sim.AbilityStatusKindFear:
		npc.ClearFear(e.targetObjectID, expiresAt)
	case sim.AbilityStatusKindCurse:
		npc.ClearAffliction(e.targetObjectID, expiresAt)
	case sim.AbilityStatusKindStun:
		npc.ClearStunModifier(e.targetObjectID, instanceID)
	case sim.AbilityStatusKindRoot:
		npc.ClearRootModifier(e.targetObjectID, instanceID)
	}
}

func (e heroProjectileStatusSchedule) fail(scheduleErr error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	if isCurrent {
		delete(peerSession.heroProjectileRuns, e.projectileObjectID)
		peerSession.abilityReleaseSession().Rollback(e.releaseReservation)
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	}
	e.runtime.registry.mutex.Unlock()
	if !isCurrent {
		return
	}
	e.run.Stop()
	e.runtime.logger.Printf(
		"RakNet hero projectile status stopped after schedule failure for %s: %v",
		e.sessionKey, scheduleErr,
	)
}

func (r campaignAbilityCommandRuntime) handleHeroProjectileStatus(
	req campaignCharacterAbilityRequest, peerSession gameplayPeerSession,
	creature game.GameplayCreature, definition sim.AbilityDefinition,
	activeAbilityID uint32, targetObjectID uint32, sessionKey string,
	abilityStartTime time.Time,
) ([][]byte, error) {
	if peerSession.binding.Mode == game.ModeArena {
		return r.handleArenaProjectileStatus(req, peerSession, creature, definition,
			activeAbilityID, targetObjectID, sessionKey, abilityStartTime)
	}
	isStatusSupported := definition.StatusKind == sim.AbilityStatusKindFear ||
		definition.StatusKind == sim.AbilityStatusKindCurse ||
		definition.StatusKind == sim.AbilityStatusKindStun || definition.StatusKind == sim.AbilityStatusKindRoot
	if activeAbilityID == 0 || definition.Name != "AfflictionBolt" || definition.Kind != sim.AbilityKindProjectileStatus ||
		!isStatusSupported || definition.Range <= 0 || definition.Speed <= 0 ||
		definition.Distance <= 0 || definition.StatusDuration <= 0 ||
		len(definition.HitDelays) == 0 || definition.MinimumDamagePerTick <= 0 ||
		definition.MaximumDamagePerTick < definition.MinimumDamagePerTick ||
		definition.ProjectileNoun == "" || definition.AnimationName == "" ||
		definition.RootModifierID == 0 {
		r.registry.mutex.Unlock()
		return req.reject("projectile status definition unavailable")
	}
	target, isTargetFound := peerSession.zone.NPCs().NPC(targetObjectID)
	isTargetless := definition.Name == "AfflictionBolt" && targetObjectID == 0
	admissionRange := heroAbilityAdmissionRange(creature, definition)
	if !isTargetless && (!isTargetFound || target.IsDefeated || target.HitPoint <= 0 ||
		target.Faction != zonenpc.FactionNonPlayerAligned ||
		(definition.Name == "AfflictionBolt" &&
			(peerSession.zone.NPCs().IsAfflicted(targetObjectID, r.now()) ||
				peerSession.zone.NPCs().IsStealthed(targetObjectID))) ||
		!isInsideZoneTrigger(
			peerSession.playerPosition, raknet.Vector3(target.Plan.Position),
			admissionRange,
		)) {
		r.registry.mutex.Unlock()
		return req.reject("projectile status target unavailable")
	}
	projected, err := zoneability.ProjectTiming(creature, definition)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("projectileStatusTiming: %w", err)
	}
	if projected.Name == "AfflictionBolt" {
		projected.StatusDuration, err = projectRecipientModifierDuration(projected.StatusDuration, 1<<5,
			game.GameplayCreature{}, creature.PartAttribute[equipmentDebuffDurationIncrease])
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("afflictionDuration: %w", err)
		}
	}
	damage, err := zoneability.ProjectDamage(
		creature, projected, projected.MinimumDamagePerTick,
		projected.MaximumDamagePerTick,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("projectileStatusDamage: %w", err)
	}
	manaCost, err := game.ResolveAbilityManaCost(
		projected.ManaCost, creature.DamageProfile.PrimaryAttribute, projected.ManaCoefficient,
		peerSession.isOverdriveActiveAt(abilityStartTime),
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("projectileStatusMana: %w", err)
	}
	if peerSession.deployedManaPoint() < manaCost {
		r.registry.mutex.Unlock()
		return req.reject("power unavailable")
	}
	projected.Speed, err = zoneability.ProjectProjectileSpeed(creature, projected)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("projectileStatusSpeed: %w", err)
	}
	if projected.Name == "AfflictionBolt" {
		projected.Distance *= 1 + creature.RangeIncrease
	}
	actorHeight, err := r.afflictionBoltCenter(creature.Noun, 1)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("afflictionLaunchCenter: %w", err)
	}
	previousProjectileObjectID := peerSession.nextProjectileObjectID
	projectileObjectID, err := peerSession.reserveCampaignProjectileIDs(1, 1000)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("projectileStatusObjectID: %w", err)
	}
	actorPosition := peerSession.playerPosition
	actorFootprint := peerSession.deployedCampaignActorFootprintRadius()
	geometry := zonenpc.ProjectileGeometry{}
	if !isTargetless {
		var isGeometryFallback bool
		geometry, isGeometryFallback, err = campaignTargetProjectileGeometry(r.program, target)
		if err != nil {
			peerSession.restoreCampaignProjectileID(previousProjectileObjectID)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("projectileStatusGeometry: %w", err)
		}
		_ = isGeometryFallback
		geometry.ProjectileVolume = r.program.ProjectileDefinition(projected.ProjectileNoun, 0).CreatureVolumeFor(false)
	}
	actorPosition.Z += actorHeight
	targetPosition := raknet.Vector3(campaignProjectileAimPosition(
		target.Plan.Position, target.Plan.NPCProfile.FootprintRadius, geometry,
	))
	if isTargetless {
		targetPosition, err = afflictionBoltLaunchAim(actorPosition, actorFootprint, req.command.Common.Orientation)
		if err != nil {
			peerSession.restoreCampaignProjectileID(previousProjectileObjectID)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("afflictionLaunchAim: %w", err)
		}
	}
	facing := zoneability.ProjectileDirection(actorPosition, targetPosition)
	launchPosition := campaignProjectileLaunchPosition(
		game.Vec3(actorPosition), game.Vec3(targetPosition), actorFootprint,
	)
	var launchPose *sim.ProjectileLaunchPose
	if isTargetless {
		launchPose, err = afflictionBoltLaunchPose(game.Vec3(actorPosition), actorFootprint,
			facing, req.command.Common.Orientation, creature.SharedAbilityOffset)
		if err != nil {
			peerSession.restoreCampaignProjectileID(previousProjectileObjectID)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("afflictionLaunchPose: %w", err)
		}
		if launchPose != nil {
			launchPosition = game.Vec3(launchPose.Position)
		}
	}
	travelDistance := zoneability.Distance(
		launchPosition, game.Vec3(targetPosition),
	)
	travelDelay := max(
		abilityraknet.ProjectileCollisionTick,
		time.Duration(float64(travelDistance)/float64(projected.Speed)*float64(time.Second)),
	)
	impactDeadline := projected.HitDelay + travelDelay
	collisionDelay := travelDelay
	launchTargetID := targetObjectID
	if projected.Name == "AfflictionBolt" {
		collisionDelay = afflictionBoltFlightDuration(projected)
	}
	if isTargetless {
		launchTargetID = req.command.Common.ObjectID
	}
	// Affliction Bolt inherits the launch payment from projectile template 38.
	projected.GlobalCooldown.IsManual = true
	payment := newTargetedAreaPayment(projected, activeAbilityID, zoneability.HeroAbilityCooldown(activeAbilityID),
		manaCost, abilityStartTime, req.packet.SourceTime)
	projectileRun, immediatePackets, err := abilityraknet.NewProjectileRun(
		abilityraknet.ProjectileInput{
			Ability: projected, ActorObjectID: req.command.Common.ObjectID, IsCooldownSuppressed: true,
			TargetObjectID: launchTargetID, ProjectileObjectID: projectileObjectID,
			ActorPosition: sim.Position(actorPosition), TargetPosition: sim.Position(targetPosition),
			ActorFacing: sim.Position(facing), ImpactPosition: sim.Position(targetPosition),
			LaunchPose:      launchPose,
			FootprintRadius: actorFootprint,
			CollisionDelay:  collisionDelay, IsDirectHit: true,
			IsCollisionExternallyDriven: true, Damage: damage.Maximum,
			TargetHitPoint: target.HitPoint, ActorTeam: 1,
			SourceTime: req.packet.SourceTime,
		},
	)
	if err != nil {
		peerSession.restoreCampaignProjectileID(previousProjectileObjectID)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("projectileStatusRun: %w", err)
	}
	ackPacket, err := abilityraknet.Acknowledge(abilityraknet.AcknowledgeRequest{
		SyncStamp: req.command.Common.Unknown[0], ResponseType: raknet.ActionResponseAccepted,
		ObjectID: activeAbilityID, AbilityIndex: req.command.Ability.Index,
		SourceStartMilliseconds:  req.packet.SourceTime,
		SourceCommitMilliseconds: req.packet.SourceTime + uint64(projected.ReleaseDelay/time.Millisecond),
		SourceEndMilliseconds:    req.packet.SourceTime,
	})
	if err != nil {
		projectileRun.Stop()
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("projectileStatusAck: %w", err)
	}
	releasePacket, err := abilityraknet.ReleaseResponse(
		req.command.Common.Unknown[0], activeAbilityID, req.command.Ability.Index,
		req.packet.SourceTime, projected.HitDelay, projected.ReleaseDelay,
	)
	if err != nil {
		projectileRun.Stop()
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("projectileStatusReleasePacket: %w", err)
	}

	releaseReservation, isReleaseReserved := peerSession.abilityReleaseSession().Reserve(
		abilityStartTime, projected.ReleaseDelay,
	)
	if !isReleaseReserved {
		projectileRun.Stop()
		r.registry.mutex.Unlock()
		return req.reject("projectile status release unavailable")
	}
	err = peerSession.stopPlayerMovement(abilityStartTime)
	if err != nil {
		peerSession.abilityReleaseSession().Rollback(releaseReservation)
		projectileRun.Stop()
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("projectileStatusCommit: %w", err)
	}
	run := &heroProjectileStatusRun{
		activationID: r.damage.activationID,
		projectile:   projectileRun, npc: peerSession.zone.NPCs(),
		modifierPool: r.modifierPool, targetID: targetObjectID,
		statusKind: projected.StatusKind,
		definition: projected, creature: creature,
		sourceObjectID: req.command.Common.ObjectID,
	}
	if peerSession.heroProjectileRuns == nil {
		peerSession.heroProjectileRuns = make(map[uint32]*heroProjectileStatusRun)
	}
	peerSession.heroProjectileRuns[projectileObjectID] = run
	generation := peerSession.generation
	creatureIndex := peerSession.deployedCreatureIndex
	binding := peerSession.binding
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()

	schedule := heroProjectileStatusSchedule{
		runtime: r, packet: req.packet, sessionKey: sessionKey,
		generation: generation, sourceObjectID: req.command.Common.ObjectID,
		targetObjectID: targetObjectID, projectileObjectID: projectileObjectID,
		creatureIndex: creatureIndex, payment: payment,
		impactDeadline: impactDeadline, sourcePosition: game.Vec3(actorPosition),
		targetPosition: targetPosition, travelDistance: travelDistance,
		actorFootprint: actorFootprint, geometry: geometry, facing: facing,
		creature: creature, definition: projected, damage: damage, binding: binding,
		run:                run,
		releaseReservation: releaseReservation, releasePacket: releasePacket,
	}
	producers := []raknet.ScheduledPacketProducer{
		{Delay: projected.HitDelay, Produce: heroProjectileStatusStep{
			schedule: schedule, deadline: projected.HitDelay,
		}.advance},
		{Delay: projected.ReleaseDelay, Produce: schedule.release},
	}
	if projected.Name == "AfflictionBolt" {
		flightDuration := afflictionBoltFlightDuration(projected)
		if flightDuration <= 0 {
			schedule.fail(errors.New("affliction flight unavailable"))
			return nil, errors.New("projectileStatusAfflictionFlight: unavailable")
		}
		flightDeadline := projected.HitDelay + flightDuration
		for deadline := projected.HitDelay; deadline <= flightDeadline; deadline += afflictionBoltScanInterval {
			step := heroAfflictionBoltStep{schedule: schedule, deadline: deadline}
			producers = append(producers, raknet.ScheduledPacketProducer{
				Delay: deadline, Produce: step.scan,
			})
		}
		producers = append(producers, raknet.ScheduledPacketProducer{
			Delay: flightDeadline, Produce: schedule.finishAfflictionFlight,
		})
	}
	sortScheduledPacketProducersByDelay(producers)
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
		return nil, fmt.Errorf("projectileStatusSchedule: %w", err)
	}
	run.mutex.Lock()
	run.cancel = cancel
	run.mutex.Unlock()
	r.logger.Printf(
		"RakNet projectile trajectory launched kind=hero-status projectile=%d source=%d target=%d ability=%q origin=(%.3f,%.3f,%.3f) launch=(%.3f,%.3f,%.3f) aim=(%.3f,%.3f,%.3f) travel=%.3f delay_ms=%d event_unix_nano=%d cast_start_unix_nano=%d",
		projectileObjectID, req.command.Common.ObjectID, targetObjectID,
		projected.Name, actorPosition.X, actorPosition.Y, actorPosition.Z,
		launchPosition.X, launchPosition.Y, launchPosition.Z,
		targetPosition.X, targetPosition.Y, targetPosition.Z,
		travelDistance, travelDelay.Milliseconds(), r.now().UnixNano(), abilityStartTime.UnixNano(),
	)
	packets := append([][]byte{ackPacket}, immediatePackets...)
	return packets, nil
}
