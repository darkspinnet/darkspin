package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// Build 103 chunk 418 inherits InstantCast. One cast owns the selected
// target, its manual payment, and the existing curse/cleanse lifecycle.
type terrifyCast struct {
	heroProjectileStatusSchedule
	payment manualAbilityPayment
	isPaid  bool
}

type terrifyTargetExpiry struct {
	heroProjectileStatusSchedule
	objectID uint32
	duration time.Duration
}

// Build 103 chunk 418 applies fear separately to each recipient. Only shorter
// effects need their own cleanup before the shared cast finishes.
func (e heroProjectileStatusSchedule) scheduleShortFear(objectID uint32, duration time.Duration) error {
	if duration >= e.definition.StatusDuration {
		return nil
	}
	expiry := terrifyTargetExpiry{heroProjectileStatusSchedule: e, objectID: objectID, duration: duration}
	err := scheduleNPCProducer(e.runtime.registry, e.packet, duration, expiry.produce)
	if err != nil {
		return fmt.Errorf("fearSchedule: %w", err)
	}
	return nil
}

func (e terrifyTargetExpiry) produce() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !e.isCurrent(member, isFound) {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	deleted, err := e.run.RemoveFearTarget(e.objectID)
	e.runtime.registry.mutex.Unlock()
	if err != nil {
		return nil, fmt.Errorf("fearRemove: %w", err)
	}
	if deleted.instanceID == 0 {
		return nil, nil
	}
	packet, err := raknet.MarshalApplication(raknet.ModifierDeletedMessage{
		TargetID: e.objectID, InstanceID: deleted.instanceID,
	})
	if err != nil {
		return nil, fmt.Errorf("fearDelete: %w", err)
	}
	restart, err := e.runtime.npc.restartAfterTerrify(e.packet, e.sessionKey, e.generation,
		e.objectID, e.packet.SourceTime+uint64((e.impactDeadline+e.duration)/time.Millisecond))
	if err != nil {
		return [][]byte{packet}, fmt.Errorf("fearRestart: %w", err)
	}
	return append([][]byte{packet}, restart...), nil
}

func isTerrifyTarget(targets zoneability.TargetReader, target zonenpc.Snapshot, at time.Time) bool {
	if !zoneability.IsHostileTarget(target) || target.IsIntangibleAt(at) {
		return false
	}
	arena, isArena := targets.(*arenaAbilityTargets)
	return !isArena || !arena.isIntangible(target.Plan.ObjectID, at)
}

func (r campaignAbilityCommandRuntime) handleTerrify(req campaignCharacterAbilityRequest, member gameplayPeerSession,
	creature game.GameplayCreature, definition sim.AbilityDefinition, abilityID, targetID uint32,
	key string, at time.Time,
) ([][]byte, error) {
	if member.binding.Mode != game.ModeArena && (member.zone == nil || member.zone.NPCs() == nil || member.zone.Population() == nil) {
		r.registry.mutex.Unlock()
		return req.reject("curse target unavailable")
	}
	targets := r.registry.abilityTargetsLocked(r, member, definition, req.packet.SourceTime)
	target, isFound := targets.NPC(targetID)
	if !isFound || !isTerrifyTarget(targets, target, at) ||
		!isInsideZoneTrigger(member.playerPosition, raknet.Vector3(target.Plan.Position), heroAbilityAdmissionRange(creature, definition)) {
		r.registry.mutex.Unlock()
		return req.reject("curse target unavailable")
	}
	definition, err := zoneability.ProjectTiming(creature, definition)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("curseTiming: %w", err)
	}
	if member.binding.Mode == game.ModeChain {
		definition.StatusDuration, err = projectRecipientModifierDuration(definition.StatusDuration, 1<<5,
			game.GameplayCreature{}, creature.PartAttribute[equipmentDebuffDurationIncrease])
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("curseDuration: %w", err)
		}
	}
	if definition.SecondaryModifierID != 0 && definition.Radius > 0 {
		definition.Radius, err = zoneability.ProjectAreaRadius(creature, definition.Radius)
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("curseRadius: %w", err)
		}
	}
	damage, err := zoneability.ProjectDamage(creature, definition, definition.MinimumDamagePerTick, definition.MaximumDamagePerTick)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("curseDamage: %w", err)
	}
	manaCost, err := game.ResolveAbilityManaCost(definition.ManaCost, creature.DamageProfile.PrimaryAttribute,
		definition.ManaCoefficient, member.isOverdriveActiveAt(at))
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("curseMana: %w", err)
	}
	cooldown := zoneability.HeroAbilityCooldown(abilityID)
	if !member.abilityCooldownSession().IsReady(cooldown, at) || member.deployedManaPoint() < manaCost {
		r.registry.mutex.Unlock()
		return req.reject("curse unavailable")
	}
	timestamp := req.packet.SourceTime
	end := timestamp + uint64(definition.ReleaseDelay/time.Millisecond)
	ack, err := abilityraknet.Acknowledge(abilityraknet.AcknowledgeRequest{
		SyncStamp: req.command.Common.Unknown[0], ResponseType: raknet.ActionResponseAccepted,
		ObjectID: abilityID, AbilityIndex: req.command.Ability.Index, SourceStartMilliseconds: timestamp,
		SourceCommitMilliseconds: end, SourceEndMilliseconds: end,
	})
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("curseAck: %w", err)
	}
	animation, err := abilityraknet.Animation(member.deployedObjectID, definition.AnimationName, timestamp)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("curseAnimation: %w", err)
	}
	releasePacket, err := abilityraknet.ReleaseResponse(req.command.Common.Unknown[0], abilityID,
		req.command.Ability.Index, timestamp, definition.HitDelay, definition.ReleaseDelay)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("curseRelease: %w", err)
	}
	release, isReserved := member.abilityReleaseSession().Reserve(at, definition.ReleaseDelay)
	if !isReserved {
		r.registry.mutex.Unlock()
		return req.reject("ability release unavailable")
	}
	castID, err := member.reserveCampaignProjectileIDs(1, 1000)
	if err != nil {
		member.abilityReleaseSession().Rollback(release)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("curseCastID: %w", err)
	}
	err = member.stopPlayerMovement(at)
	if err != nil {
		member.abilityReleaseSession().Rollback(release)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("curseMovement: %w", err)
	}
	run := &heroProjectileStatusRun{activationID: r.damage.activationID, modifierPool: r.modifierPool,
		targetID: targetID, statusKind: definition.StatusKind, definition: definition, creature: creature, sourceObjectID: member.deployedObjectID}
	if member.binding.Mode != game.ModeArena {
		run.npc = member.zone.NPCs()
	}
	if member.heroProjectileRuns == nil {
		member.heroProjectileRuns = make(map[uint32]*heroProjectileStatusRun)
	}
	member.heroProjectileRuns[castID] = run
	r.registry.sessions[key] = member
	r.registry.mutex.Unlock()
	cast := &terrifyCast{
		heroProjectileStatusSchedule: heroProjectileStatusSchedule{runtime: r, packet: req.packet, sessionKey: key,
			generation: member.generation, sourceObjectID: member.deployedObjectID, targetObjectID: targetID,
			projectileObjectID: castID, creatureIndex: member.deployedCreatureIndex, impactDeadline: definition.HitDelay,
			creature: creature, definition: definition, damage: damage, binding: member.binding,
			run: run, releaseReservation: release, releasePacket: releasePacket},
		payment: manualAbilityPayment{abilityID: abilityID, key: cooldown, manaCost: manaCost, duration: definition.Cooldown,
			activation: at, sourceStart: timestamp, isManaClamped: true,
			isGlobalCooldownExempt: definition.GlobalCooldown.IsExempt},
	}
	producers := []raknet.ScheduledPacketProducer{{Delay: definition.HitDelay, Produce: cast.hit}, {Delay: definition.ReleaseDelay, Produce: cast.releaseCast}}
	if member.binding.Mode != game.ModeArena {
		for _, delay := range definition.HitDelays {
			step := heroProjectileStatusStep{schedule: cast.heroProjectileStatusSchedule, deadline: definition.HitDelay + delay}
			producers = append(producers, raknet.ScheduledPacketProducer{Delay: step.deadline, Produce: step.tick})
		}
	}
	producers = append(producers, raknet.ScheduledPacketProducer{Delay: max(definition.HitDelay+definition.StatusDuration, definition.ReleaseDelay), Produce: cast.finish})
	sortScheduledPacketProducersByDelay(producers)
	producers = r.registry.producerGuard.scheduledProducers(key, producers)
	var cancel raknet.CancelSchedule
	switch {
	case req.packet.ScheduleGroupResult != nil:
		cancel, err = req.packet.ScheduleGroupResult(producers, cast.failCast)
	case req.packet.ScheduleGroup != nil:
		cancel, err = req.packet.ScheduleGroup(producers)
	default:
		err = errors.New("curse scheduler unavailable")
	}
	if err != nil {
		cast.failCast(err)
		return nil, fmt.Errorf("curseSchedule: %w", err)
	}
	run.mutex.Lock()
	run.cancel = cancel
	run.mutex.Unlock()
	return [][]byte{ack, animation}, nil
}

func (e *terrifyCast) hit() ([][]byte, error) {
	registry := e.runtime.registry
	registry.mutex.Lock()
	member, isFound := registry.sessions[e.sessionKey]
	if !e.isCurrent(member, isFound) || e.isPaid || member.deployedObjectID != e.sourceObjectID ||
		member.deployedCreatureIndex != e.creatureIndex || member.deployedHitPoint() <= 0 {
		registry.mutex.Unlock()
		return nil, nil
	}
	if member.binding.Mode == game.ModeArena {
		match := registry.arenaMatches[member.binding.GameID]
		if match == nil || !match.isCombatActive || !member.isArenaCombatActive {
			registry.mutex.Unlock()
			return nil, nil
		}
	}
	at := e.runtime.now()
	packets, err := e.payment.pay(&member, at)
	if err != nil {
		registry.mutex.Unlock()
		return nil, fmt.Errorf("cursePayment: %w", err)
	}
	e.isPaid = true
	registry.sessions[e.sessionKey] = member
	targets := registry.abilityTargetsLocked(e.runtime, member, e.definition, e.packet.SourceTime+uint64(e.impactDeadline/time.Millisecond))
	target, isFound := targets.NPC(e.targetObjectID)
	if !isFound || !isTerrifyTarget(targets, target, at) {
		registry.mutex.Unlock()
		return packets, nil
	}
	effects := make([][]byte, 0, 2)
	for _, event := range []raknet.ServerEventMessage{
		{Asset: util.HashID(e.definition.MuzzleEffectName), ObjectID: e.sourceObjectID},
		{Asset: util.HashID(e.definition.ImpactEffectName), ObjectID: e.targetObjectID},
	} {
		effect, err := raknet.MarshalApplication(event)
		if err != nil {
			registry.mutex.Unlock()
			return nil, fmt.Errorf("curseEffect: %w", err)
		}
		effects = append(effects, effect)
	}
	packets = append(packets, effects...)
	if arenaTargets, isArena := targets.(*arenaAbilityTargets); isArena {
		registry.queueFieldMedicRealmPacketsLocked(nil, member.binding.GameID, effects, member.binding.UserID)
		return e.applyArenaTerrifyLocked(member, arenaTargets, target, packets)
	}
	return e.applyTerrifyLocked(member, target, packets)
}

func (e *terrifyCast) releaseCast() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(member, isFound) && member.deployedObjectID == e.sourceObjectID
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	reset, err := abilityraknet.AnimationReset(e.sourceObjectID, e.packet.SourceTime+uint64(e.definition.ReleaseDelay/time.Millisecond))
	if err != nil {
		return nil, fmt.Errorf("curseReleaseReset: %w", err)
	}
	return [][]byte{e.releasePacket, reset}, nil
}

func (e *terrifyCast) failCast(cause error) {
	e.runtime.registry.mutex.Lock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	if e.isCurrent(member, isFound) {
		member.abilityReleaseSession().Rollback(e.releaseReservation)
		delete(member.heroProjectileRuns, e.projectileObjectID)
		e.runtime.registry.sessions[e.sessionKey] = member
	}
	e.runtime.registry.mutex.Unlock()
	e.run.Stop()
	if e.runtime.logger != nil {
		e.runtime.logger.Printf("Terrifying Curse stopped: %v", cause)
	}
}
