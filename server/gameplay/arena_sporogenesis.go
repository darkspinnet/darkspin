package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
)

const arenaSporogenesisHot sim.AbilityStatusKind = "sporogenesis_hot"

type arenaSporogenesisStep struct {
	schedule heroHealingTicksSchedule
	status   *arenaHitStatus
	index    uint32
}

// The campaign HoT belongs to each recipient after the 0.1-second area hit.
// Arena keeps that ownership on the recipient's status map, so a hero swap,
// defeat, or transport retirement cancels later healing and its modifier.
func (e heroHealingTicksSchedule) startArenaSporogenesis(deadline time.Duration) ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	source, isFound := e.runtime.registry.sessions[e.sessionKey]
	match := e.runtime.registry.arenaMatches[e.binding.GameID]
	if !e.isCurrent(source, isFound) || source.binding.Mode != game.ModeArena ||
		!source.isArenaCombatActive || source.deployedHitPoint() <= 0 ||
		match == nil || !match.isCombatActive || match.random == nil || e.runtime.registry.timer == nil {
		return nil, nil
	}
	source.heroHealingTicks = nil
	e.runtime.registry.sessions[e.sessionKey] = source
	timestamp := e.packet.SourceTime + uint64(deadline/time.Millisecond)
	asset := util.HashID(e.definition.HealEffectName)
	objectID := e.sourceObjectID
	cloudPacket, err := raknet.MarshalApplication(raknet.ServerEventContractMessage{
		Asset: &asset, ObjectID: &objectID,
	})
	if err != nil {
		return nil, fmt.Errorf("arenaSporoCloud: %w", err)
	}
	err = source.advancePlayerPosition(e.runtime.now(), raknet.Vector3{})
	if err != nil {
		return nil, fmt.Errorf("sporoCenter: %w", err)
	}
	e.runtime.registry.sessions[e.sessionKey] = source
	e.runtime.registry.queueArenaForcePulsePacketsLocked(source.binding.GameID, [][]byte{cloudPacket})
	center := game.Vec3(source.playerPosition)
	for key, member := range e.runtime.registry.sessions {
		if member.binding.Mode != game.ModeArena || member.binding.GameID != source.binding.GameID ||
			member.binding.Team != source.binding.Team || !member.isArenaCombatActive ||
			member.deployedHitPoint() <= 0 || member.deployedCreatureIndex >= uint32(len(member.binding.Creatures)) {
			continue
		}
		positionErr := member.advancePlayerPosition(e.runtime.now(), raknet.Vector3{})
		if positionErr != nil {
			if e.runtime.logger != nil {
				e.runtime.logger.Printf("Arena Sporogenesis position unavailable target=%d: %v", member.deployedObjectID, positionErr)
			}
			continue
		}
		e.runtime.registry.sessions[key] = member
		plan := member.arenaAuraPlan(&e.runtime.program)
		if game.Vec3(member.playerPosition).Sub(center).Length() >= e.definition.Radius+plan.SpatialRadius() {
			continue
		}
		status := &arenaHitStatus{
			targetKey: key, objectID: member.deployedObjectID, index: member.deployedCreatureIndex,
			noun:       member.binding.Creatures[member.deployedCreatureIndex].Noun,
			generation: member.generation, transportGeneration: member.transportGeneration, squad: member.squad,
		}
		applyErr := e.applyArenaSporogenesisLocked(status, timestamp)
		if applyErr != nil && e.runtime.logger != nil {
			e.runtime.logger.Printf("Arena Sporogenesis recipient failed target=%d: %v", member.deployedObjectID, applyErr)
		}
	}
	for _, actor := range e.runtime.registry.arenaFriendlyCompanionsLocked(source, e.runtime.program, center, e.definition.Radius, e.runtime.now()) {
		status := &arenaHitStatus{companionWorld: match.abilityWorld, objectID: actor.ObjectID}
		applyErr := e.applyArenaSporogenesisLocked(status, timestamp)
		if applyErr != nil && e.runtime.logger != nil {
			e.runtime.logger.Printf("Arena Sporogenesis companion failed target=%d: %v", actor.ObjectID, applyErr)
		}
	}
	return nil, nil
}

func (e heroHealingTicksSchedule) applyArenaSporogenesisLocked(status *arenaHitStatus, timestamp uint64) error {
	duration := sporogenesisDuration(e.definition)
	status.runtime, status.gameID, status.sourceObjectID = e.runtime, e.binding.GameID, e.sourceObjectID
	status.modifierID, status.kind = e.definition.RootModifierID, arenaSporogenesisHot
	status.isCasterUnique, status.rank, status.stackCount = true, 1, 1
	status.duration, status.expiresAt, status.revision = duration, e.runtime.now().Add(duration), 1
	instanceID, err := e.runtime.modifierPool.Allocate()
	if err != nil {
		return fmt.Errorf("arenaSporoAllocate: %w", err)
	}
	status.instanceID = instanceID
	createPacket, err := raknet.MarshalApplication(raknet.ModifierCreatedMessage{
		TargetID: status.objectID, ModifierGUID: status.modifierID,
		InstanceID: instanceID, NPCAffixAssetID: 0, StackCount: 1,
		StartMilliseconds: timestamp, DurationMilliseconds: uint32(duration / time.Millisecond),
	})
	if err != nil {
		return status.discard("arenaSporoCreate", err)
	}
	if e.definition.HitEffectName == "" {
		return status.discard("arenaSporoImpactMissing", errors.New("hit effect unavailable"))
	}
	impactPacket, err := raknet.MarshalApplication(raknet.ServerEventMessage{
		Asset: util.HashID(e.definition.HitEffectName), ObjectID: status.objectID,
	})
	if err != nil {
		return status.discard("arenaSporoImpact", err)
	}
	expiry := arenaHitStatusExpiry{status: status, revision: status.revision}
	status.cancel, err = e.runtime.registry.timer.Schedule(duration, expiry.expire)
	if err == nil && status.cancel == nil {
		err = errors.New("HoT expiry cancellation unavailable")
	}
	if err != nil {
		return status.discard("arenaSporoExpiry", err)
	}
	tickCancels := make([]func(), 0, e.definition.NumberOfTicks-1)
	for index := uint32(1); index < e.definition.NumberOfTicks; index++ {
		step := arenaSporogenesisStep{schedule: e, status: status, index: index}
		cancel, scheduleErr := e.runtime.registry.timer.Schedule(time.Duration(index)*e.definition.TickDuration, step.execute)
		if scheduleErr == nil && cancel == nil {
			scheduleErr = errors.New("HoT tick cancellation unavailable")
		}
		if scheduleErr != nil {
			if cancel != nil {
				cancel()
			}
			for _, pendingCancel := range tickCancels {
				pendingCancel()
			}
			status.isRetired = true
			return status.discard("arenaSporoTickSchedule", scheduleErr)
		}
		tickCancels = append(tickCancels, cancel)
	}
	if status.companionWorld != nil {
		status.attachCompanionLocked([][]byte{impactPacket, createPacket})
		return e.healArenaSporogenesisLocked(status)
	}
	key := status.targetKey
	member := e.runtime.registry.sessions[key]
	for _, old := range member.arenaHitStatuses {
		if old != nil && old.kind != arenaBasicHaste && old.kind != arenaSporogenesisHot {
			old.retire(&member)
		}
	}
	if member.arenaHitStatuses == nil {
		member.arenaHitStatuses = make(map[arenaHitStatusKey]*arenaHitStatus)
	}
	if previous := member.arenaHitStatuses[status.key()]; previous != nil {
		previous.retire(&member)
	}
	member.arenaHitStatuses[status.key()] = status
	e.runtime.registry.sessions[key] = member
	e.runtime.registry.queueArenaForcePulsePacketsLocked(member.binding.GameID, [][]byte{impactPacket, createPacket})
	return e.healArenaSporogenesisLocked(status)
}

func (e arenaSporogenesisStep) execute() {
	e.schedule.runtime.registry.mutex.Lock()
	defer e.schedule.runtime.registry.mutex.Unlock()
	if e.status.isRetired {
		return
	}
	err := e.schedule.healArenaSporogenesisLocked(e.status)
	if err != nil && e.schedule.runtime.logger != nil {
		e.schedule.runtime.logger.Printf("Arena Sporogenesis tick failed target=%d tick=%d: %v", e.status.objectID, e.index, err)
	}
}

func (e heroHealingTicksSchedule) healArenaSporogenesisLocked(status *arenaHitStatus) error {
	member, isFound := e.runtime.registry.sessions[status.targetKey]
	match := e.runtime.registry.arenaMatches[status.gameID]
	if match == nil || !match.isCombatActive || match.random == nil {
		return nil
	}
	if status.companionWorld != nil {
		if !status.isCurrentCompanionLocked(match) {
			return nil
		}
	} else if !isFound || !status.matches(member) ||
		member.arenaHitStatuses[status.key()] != status || member.deployedHitPoint() <= 0 {
		return nil
	}
	roll := heroHealingRoll{random: match.random, creature: e.creature, definition: e.definition,
		tuning: e.runtime.program.Critical, difficulty: e.binding.Difficulty,
		minimum: e.definition.MinimumHealingPerTick, maximum: e.definition.MaximumHealingPerTick}
	critical, err := roll.resolve()
	if err != nil {
		return fmt.Errorf("arenaSporoRoll: %w", err)
	}
	if world := status.companionWorld; world != nil {
		actor, isPresent := world.companion.Snapshot(status.objectID)
		if !isPresent || actor.HitPoint <= 0 || actor.HitPoint >= actor.MaximumHitPoint {
			return nil
		}
		before, after, commitErr := world.companion.SetHitPoint(status.objectID, min(actor.MaximumHitPoint, actor.HitPoint+critical.Damage))
		if commitErr != nil {
			return fmt.Errorf("sporoCompanion: %w", commitErr)
		}
		heal := arenaCompanionHealing{zoneSquadHealing: zoneSquadHealing{
			objectID: status.objectID, hitPoint: after.HitPoint, amount: after.HitPoint - before.HitPoint,
			requestedAmount: critical.Damage, isCompanion: true, isCritical: critical.IsCritical,
		}, previousHitPoint: before.HitPoint}
		packets, packetErr := arenaCompanionHealingPackets(e.sourceObjectID, []arenaCompanionHealing{heal})
		if packetErr != nil {
			return fmt.Errorf("sporoPackets: %w", packetErr)
		}
		e.runtime.registry.queueArenaForcePulsePacketsLocked(status.gameID, packets)
		return nil
	}
	healing, err := game.ApplyTargetHealingReduction(critical.Damage, member.healingTargetProfile(status.index))
	if err != nil {
		return fmt.Errorf("arenaSporoReduction: %w", err)
	}
	before := member.deployedHitPoint()
	maximum, maximumMana := member.characterResourceMaximum(status.index)
	if maximum <= 0 || maximumMana < 0 {
		return errors.New("Arena Sporogenesis hero maximum unavailable")
	}
	hitPoint := min(maximum, before+healing)
	amount := hitPoint - before
	packets, err := supportHealerHealingPackets(e.sourceObjectID, status.objectID, before, hitPoint, healing, critical.IsCritical)
	if err != nil {
		return fmt.Errorf("arenaSporoFeedback: %w", err)
	}
	resourcePacket, err := member.marshalCampaignCharacterResourceAt(status.index, hitPoint)
	if err != nil {
		return fmt.Errorf("arenaSporoResource: %w", err)
	}
	overflowPackets, err := member.commitHeroHealing(status.index, before, hitPoint, healing)
	if err != nil {
		return fmt.Errorf("arenaSporoCommit: %w", err)
	}
	if amount > 0 {
		match.result.recordHealing(e.binding.UserID, member.binding.UserID, amount)
	}
	e.runtime.registry.sessions[status.targetKey] = member
	packets = append(packets, resourcePacket)
	packets = append(packets, overflowPackets...)
	e.runtime.registry.queueArenaForcePulsePacketsLocked(status.gameID, packets)
	return nil
}
