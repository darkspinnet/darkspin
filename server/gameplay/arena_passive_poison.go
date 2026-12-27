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
)

const arenaRavagerPoison sim.AbilityStatusKind = "ravager_poison"

func (e *arenaAbilityTargets) applyCompanionPoisonLocked(world *arenaAbilityWorld, sourceID, targetID uint32) {
	for _, member := range e.runtime.registry.sessions {
		if member.binding.Mode != game.ModeArena || member.binding.GameID != e.source.binding.GameID ||
			member.deployedObjectID != sourceID || !member.isArenaCombatActive || member.deployedHitPoint() <= 0 {
			continue
		}
		err := e.applyArenaRavagerPoisonLocked(member, targetID, e.runtime.now(), world)
		if err != nil && e.runtime.logger != nil {
			e.runtime.logger.Printf("Arena companion poison failed target=%d: %v", targetID, err)
		}
		return
	}
}

// Build 103 chunks 698 and 899 stack poison on direct damage and reset its
// duration without restarting the modifier's damage thread.
func (e *arenaAbilityTargets) applyArenaRavagerPoisonLocked(source gameplayPeerSession,
	objectID uint32, at time.Time, world *arenaAbilityWorld,
) error {
	if source.deployedCreatureIndex >= uint32(len(source.binding.Creatures)) || e.runtime.registry.timer == nil {
		return nil
	}
	passiveID := util.HashID(poisonRavagerPassiveName)
	if source.binding.Creatures[source.deployedCreatureIndex].PassiveAbility != passiveID && !source.hasBorrowedPassive(passiveID, at) {
		return nil
	}
	var key string
	var target gameplayPeerSession
	var recipient game.GameplayCreature
	var noun uint32
	var statuses map[arenaHitStatusKey]*arenaHitStatus
	if world != nil {
		statuses = world.companionStatuses[objectID]
	} else {
		var isFound bool
		key, target, isFound = e.member(objectID)
		if !isFound || target.isHeroDebuffImmune(objectID) {
			return nil
		}
		statuses = target.arenaHitStatuses
		recipient = target.projectPassiveCreature(target.deployedCreatureIndex, at)
		noun = target.binding.Creatures[target.deployedCreatureIndex].Noun
	}
	limit, stacks := poisonRavagerStackLimit, uint32(1)
	if source.isOverdriveActiveAt(at) {
		limit, stacks = 6, 2
	}
	statusKey := arenaHitStatusKey{modifierID: poisonRavagerModifierID}
	previous := statuses[statusKey]
	creature := e.runtime.registry.projectPassiveCreature(source, source.deployedCreatureIndex, at)
	firstDelay := time.Second
	isRefresh := previous != nil && !previous.isRetired && (world != nil || previous.matches(target)) &&
		previous.periodic != nil && at.Before(previous.expiresAt)
	if isRefresh {
		stacks = max(previous.stackCount, min(limit, previous.stackCount+stacks))
		creature = previous.periodic.creature
		source = previous.periodic.source
		firstDelay = max(time.Millisecond, previous.periodic.nextTickAt().Sub(at))
	}
	definition := poisonRavagerDefinition(stacks)
	damage, err := zoneability.ProjectDamage(creature, definition, definition.MinimumDamage, definition.MaximumDamage)
	if err != nil {
		return fmt.Errorf("arenaRavagerPoisonDamage: %w", err)
	}
	status := previous
	var packet []byte
	if isRefresh {
		packet, err = raknet.MarshalApplication(raknet.ModifierUpdatedMessage{
			TargetID: objectID, InstanceID: status.instanceID, StartMilliseconds: int64(e.timestamp), StackCount: stacks,
		})
		if err != nil {
			return fmt.Errorf("arenaRavagerPoisonUpdate: %w", err)
		}
	} else {
		duration, durationErr := projectRecipientModifierDuration(3*time.Second, definition.DescriptorMask,
			recipient, creature.PartAttribute[equipmentDebuffDurationIncrease])
		if durationErr != nil {
			return fmt.Errorf("arenaRavagerPoisonDuration: %w", durationErr)
		}
		status = &arenaHitStatus{runtime: e.runtime, targetKey: key, gameID: source.binding.GameID, companionWorld: world,
			objectID: objectID, index: target.deployedCreatureIndex,
			noun: noun, generation: target.generation,
			transportGeneration: target.transportGeneration, squad: target.squad,
			sourceObjectID: source.deployedObjectID, modifierID: poisonRavagerModifierID,
			kind: arenaRavagerPoison, duration: duration, revision: 1}
		status.instanceID, err = e.runtime.modifierPool.Allocate()
		if err != nil {
			return fmt.Errorf("arenaRavagerPoisonAllocate: %w", err)
		}
		packet, err = raknet.MarshalApplication(raknet.ModifierCreatedMessage{
			TargetID: objectID, ModifierGUID: status.modifierID, InstanceID: status.instanceID,
			StartMilliseconds: e.timestamp, StackCount: stacks, DurationMilliseconds: uint32(duration.Milliseconds()),
		})
		if err != nil {
			return status.discard("arenaRavagerPoisonCreate", err)
		}
	}
	run := &arenaBasicBurnRun{status: status, source: source, creature: creature, damage: damage,
		definition: definition, interval: time.Second, firstTickDelay: firstDelay,
		timestamp: e.timestamp, isDurationOwned: true}
	delay := status.duration
	if firstDelay <= status.duration {
		run.tickLimit = 1 + uint32((status.duration-firstDelay)/time.Second)
		delay = firstDelay
	}
	cancel, err := e.runtime.registry.timer.Schedule(max(time.Millisecond, delay), run.tick)
	if err == nil && cancel == nil {
		err = errors.New("poison timer cancellation unavailable")
	}
	if err != nil {
		if cancel != nil {
			cancel()
		}
		if isRefresh {
			return fmt.Errorf("arenaRavagerPoisonReschedule: %w", err)
		}
		return status.discard("arenaRavagerPoisonSchedule", err)
	}
	if status.cancel != nil {
		status.cancel()
	}
	status.periodic = run
	status.cancel = cancel
	status.stackCount = stacks
	status.expiresAt = at.Add(status.duration)
	if world != nil {
		status.attachCompanionLocked([][]byte{packet})
		return nil
	}
	if !isRefresh && previous != nil {
		previous.retire(&target)
	}
	if target.arenaHitStatuses == nil {
		target.arenaHitStatuses = make(map[arenaHitStatusKey]*arenaHitStatus)
	}
	target.arenaHitStatuses[statusKey] = status
	status.queue(&target, [][]byte{packet})
	e.runtime.registry.sessions[key] = target
	return nil
}
