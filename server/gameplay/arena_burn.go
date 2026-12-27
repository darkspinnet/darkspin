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
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

var basicBurnDefinition = sim.AbilityDefinition{
	Name: "FireRavagerBurn", MinimumDamage: 1, MaximumDamage: 1,
	DamageCoefficient: .05, DamageType: 3, DamageSource: 1,
	IsDamageTypeFound: true, IsDamageSourceFound: true,
	IsDescriptorFound: true, DescriptorMask: 36,
}

// Build-103 FireRavagerBurn is CasterUnique and keeps the damage profile from
// its creation. The recipient owns the timer so a caster switch cannot retire it.
type arenaBasicBurnRun struct {
	status          *arenaHitStatus
	source          gameplayPeerSession
	creature        game.GameplayCreature
	damage          game.DamageRange
	definition      sim.AbilityDefinition
	interval        time.Duration
	firstTickDelay  time.Duration
	tickLimit       uint32
	timestamp       uint64
	tickCount       uint32
	isDurationOwned bool
}

func (e *arenaAbilityTargets) applyBasicBurnLocked(result zonenpc.DamageResult,
	sourceCreature game.GameplayCreature, rank uint32, timestamp uint64,
) error {
	if e.runtime.registry.timer == nil {
		return errors.New("arena burn timer unavailable")
	}
	key, target, isFound := e.member(result.ObjectID)
	if !isFound || target.isHeroDebuffImmune(result.ObjectID) {
		return nil
	}
	now := e.runtime.now()
	duration, err := projectRecipientModifierDuration(basicBurnDuration, basicBurnDefinition.DescriptorMask,
		target.projectPassiveCreature(target.deployedCreatureIndex, now), sourceCreature.PartAttribute[equipmentDebuffDurationIncrease])
	if err != nil {
		return fmt.Errorf("arenaBurnDuration: %w", err)
	}
	damage, err := zoneability.ProjectDamage(sourceCreature, basicBurnDefinition, 1, 1)
	if err != nil {
		return fmt.Errorf("arenaBurnDamage: %w", err)
	}
	status := &arenaHitStatus{
		runtime: e.runtime, targetKey: key, gameID: e.source.binding.GameID,
		objectID: result.ObjectID, index: target.deployedCreatureIndex,
		noun:       target.binding.Creatures[target.deployedCreatureIndex].Noun,
		generation: target.generation, transportGeneration: target.transportGeneration,
		squad: target.squad, sourceObjectID: e.source.deployedObjectID,
		modifierID: util.HashID("FireRavagerBurn"), kind: arenaBasicBurn,
		rank: rank, stackCount: 1, isCasterUnique: true,
		duration: duration, expiresAt: now.Add(duration), revision: 1,
	}
	status.instanceID, err = e.runtime.modifierPool.Allocate()
	if err != nil {
		return fmt.Errorf("arenaBurnAllocate: %w", err)
	}
	createPacket, err := raknet.MarshalApplication(raknet.ModifierCreatedMessage{
		TargetID: status.objectID, ModifierGUID: status.modifierID,
		InstanceID: status.instanceID, DurationMilliseconds: uint32(duration.Milliseconds()), StackCount: 1,
		StartMilliseconds: timestamp, NPCAffixAssetID: 0,
	})
	if err != nil {
		return status.discard("arenaBurnCreate", err)
	}
	run := &arenaBasicBurnRun{status: status, source: e.source, creature: sourceCreature, damage: damage,
		definition: basicBurnDefinition, interval: basicBurnInterval,
		tickLimit: uint32(duration / basicBurnInterval), timestamp: timestamp, isDurationOwned: true}
	status.periodic = run
	status.cancel, err = e.runtime.registry.timer.Schedule(run.nextDelay(now), run.tick)
	if err == nil && status.cancel == nil {
		err = errors.New("arena burn cancellation unavailable")
	}
	if err != nil {
		return status.discard("arenaBurnSchedule", err)
	}
	if target.arenaHitStatuses == nil {
		target.arenaHitStatuses = make(map[arenaHitStatusKey]*arenaHitStatus)
	}
	if previous := target.arenaHitStatuses[status.key()]; previous != nil {
		previous.retire(&target)
	}
	target.arenaHitStatuses[status.key()] = status
	status.queue(&target, [][]byte{createPacket})
	e.runtime.registry.sessions[key] = target
	return nil
}

func (e *arenaBasicBurnRun) nextDelay(at time.Time) time.Duration {
	if !e.isDurationOwned {
		return e.interval
	}
	deadline := e.status.expiresAt
	if e.tickCount < e.tickLimit {
		deadline = e.nextTickAt()
	}
	return max(time.Millisecond, deadline.Sub(at))
}

func (e *arenaBasicBurnRun) nextTickAt() time.Time {
	return e.status.expiresAt.Add(-e.status.duration + e.relativeTickTime())
}

func (e *arenaBasicBurnRun) relativeTickTime() time.Duration {
	delay := e.firstTickDelay
	if delay == 0 {
		delay = e.interval
	}
	return delay + time.Duration(e.tickCount)*e.interval
}

func (e *arenaBasicBurnRun) tick() {
	status := e.status
	status.runtime.registry.mutex.Lock()
	member, isFound := status.runtime.registry.sessions[status.targetKey]
	match := status.runtime.registry.arenaMatches[status.gameID]
	if status.periodic != nil && status.periodic != e {
		status.runtime.registry.mutex.Unlock()
		return
	}
	isExpired := e.isDurationOwned && (e.tickCount >= e.tickLimit ||
		(!status.runtime.now().Before(status.expiresAt) && e.nextTickAt().Before(status.expiresAt)))
	isActive := isFound && status.matches(member) && member.deployedHitPoint() > 0
	if status.companionWorld != nil {
		isActive = status.isCurrentCompanionLocked(match)
	}
	if !isActive || match == nil || match.random == nil || !match.isCombatActive || isExpired {
		status.cancel = nil
		status.retire(&member)
		if isFound && status.companionWorld == nil {
			status.runtime.registry.sessions[status.targetKey] = member
		}
		status.runtime.registry.mutex.Unlock()
		return
	}
	selected, err := sim.SelectRankDamage(match.random, sim.DamageRange{
		Minimum: e.damage.Minimum, Maximum: e.damage.Maximum,
	})
	if err != nil {
		e.retireFailedLocked(&member, "arenaBurnSelect", err)
		return
	}
	critical, err := resolveArenaPeriodicCritical(status.runtime, match, e.source, e.creature, selected)
	if err != nil {
		e.retireFailedLocked(&member, "arenaBurnCritical", err)
		return
	}
	tickAt := e.nextTickAt()
	timestamp := e.timestamp + uint64(e.relativeTickTime()/time.Millisecond)
	targets := arenaAbilityTargets{
		runtime: status.runtime, source: e.source, definition: e.definition,
		timestamp: timestamp, hits: make(map[uint32]arenaAbilityHit),
	}
	result, err := targets.Hit(zonenpc.HitRequest{
		SourceObjectID: status.sourceObjectID, TargetObjectID: status.objectID,
		Damage: critical.Damage, IsCritical: critical.IsCritical, IsPeriodic: true,
		Metadata: zoneability.NPCDamageMetadata(e.definition),
	})
	if err != nil {
		e.retireFailedLocked(&member, "arenaBurnHit", err)
		return
	}
	packets, err := targets.packets([]zoneability.AreaResult{{Damage: result, IsCritical: critical.IsCritical,
		Definition: e.definition}})
	if err != nil {
		member = status.runtime.registry.sessions[status.targetKey]
		e.retireFailedLocked(&member, "arenaBurnPackets", err)
		targets.finish()
		return
	}
	e.queueHitLocked(packets)
	e.tickCount++
	member = status.runtime.registry.sessions[status.targetKey]
	isFinalTick := e.tickCount >= e.tickLimit && (!e.isDurationOwned || !tickAt.Before(status.expiresAt))
	if isFinalTick || result.IsDefeated {
		status.cancel = nil
		status.retire(&member)
		if status.companionWorld == nil {
			status.runtime.registry.sessions[status.targetKey] = member
		}
		status.runtime.registry.mutex.Unlock()
		targets.finish()
		return
	}
	status.cancel, err = status.runtime.registry.timer.Schedule(e.nextDelay(status.runtime.now()), e.tick)
	if err == nil && status.cancel == nil {
		err = errors.New("arena burn cancellation unavailable")
	}
	if err != nil {
		status.cancel = nil
		status.retire(&member)
		if status.companionWorld == nil {
			status.runtime.registry.sessions[status.targetKey] = member
		}
		if status.runtime.logger != nil {
			status.runtime.logger.Printf("Arena burn next tick failed target=%d: %v", status.objectID, err)
		}
	}
	status.runtime.registry.mutex.Unlock()
	targets.finish()
}

func resolveArenaPeriodicCritical(runtime campaignAbilityCommandRuntime, match *arenaMatchState,
	source gameplayPeerSession, creature game.GameplayCreature, damage float32,
) (sim.CriticalDamageResult, error) {
	critical, err := sim.ResolveCriticalDamage(match.random, damage, source.binding.Difficulty, sim.CriticalProfile{
		Rating: creature.CriticalRating, AutoCrit: creature.AutoCrit, DamageIncrease: creature.CriticalDamageIncrease,
	}, runtime.program.Critical)
	if err != nil {
		return sim.CriticalDamageResult{}, fmt.Errorf("arenaPeriodicRoll: %w", err)
	}
	return critical, nil
}

func (e *arenaBasicBurnRun) queueHitLocked(packets [][]byte) {
	status := e.status
	presentations := gameplayPeerPresentationPackets(packets)
	for key, member := range status.runtime.registry.sessions {
		if member.binding.Mode != game.ModeArena || member.binding.GameID != status.gameID ||
			member.isRejoinPending || !member.stage.IsDungeon() {
			continue
		}
		if member.binding.UserID == e.source.binding.UserID {
			member.queuePackets(packets)
		} else {
			member.queuePackets(presentations)
		}
		status.runtime.registry.sessions[key] = member
	}
}

func (e *arenaBasicBurnRun) retireFailedLocked(member *gameplayPeerSession, step string, cause error) {
	status := e.status
	if status.runtime.logger != nil {
		status.runtime.logger.Printf("Arena burn callback failed target=%d: %s: %v", status.objectID, step, cause)
	}
	status.cancel = nil
	status.retire(member)
	if status.companionWorld == nil {
		status.runtime.registry.sessions[status.targetKey] = *member
	}
	status.runtime.registry.mutex.Unlock()
}
