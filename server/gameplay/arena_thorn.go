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

type arenaThornReaction struct {
	runtime       campaignAbilityCommandRuntime
	match         *arenaMatchState
	round         int
	ownerKey      string
	generation    uint64
	ownerObjectID uint32
	attackerID    uint32
	timestamp     uint64
	damage        float32
	creature      game.GameplayCreature
}

func (e campaignAbilityCommandRuntime) queueArenaThornLocked(ownerKey string, owner gameplayPeerSession,
	attackerID uint32, descriptors uint32, damage float32, at time.Time, timestamp uint64) {
	if descriptors&1 == 0 || damage <= 0 || attackerID == 0 || attackerID == owner.deployedObjectID ||
		owner.deployedHitPoint() <= 0 || e.registry.timer == nil {
		return
	}
	fraction := owner.thornBarkReflectionFraction(at)
	match := e.registry.arenaMatches[owner.binding.GameID]
	if fraction <= 0 || match == nil || !match.isCombatActive {
		return
	}
	step := arenaThornReaction{runtime: e, match: match, round: match.result.roundIndex,
		ownerKey: ownerKey, generation: owner.generation, ownerObjectID: owner.deployedObjectID,
		attackerID: attackerID, timestamp: timestamp, damage: damage * fraction,
		creature: owner.projectPassiveCreature(owner.deployedCreatureIndex, at)}
	// Commit after the triggering attack saves its own source and victim copies.
	cancel, err := e.registry.timer.Schedule(0, step.apply)
	if err == nil && cancel == nil {
		err = errors.New("missing reaction timer")
	}
	if err != nil && e.logger != nil {
		e.logger.Printf("Arena Thorn Bark schedule owner=%d target=%d: %v", step.ownerObjectID, attackerID, err)
	}
}

func (e arenaThornReaction) apply() {
	registry := e.runtime.registry
	registry.mutex.Lock()
	owner, isFound := registry.sessions[e.ownerKey]
	match := registry.arenaMatches[owner.binding.GameID]
	if !isFound || owner.binding.Mode != game.ModeArena || owner.generation != e.generation ||
		owner.deployedObjectID != e.ownerObjectID || owner.deployedHitPoint() <= 0 || !owner.isArenaCombatActive ||
		match != e.match || !match.isCombatActive || match.result.roundIndex != e.round {
		registry.mutex.Unlock()
		return
	}
	targets, err := e.hitLocked(owner)
	registry.mutex.Unlock()
	if targets != nil {
		targets.finish()
	}
	if err != nil && e.runtime.logger != nil {
		e.runtime.logger.Printf("Arena Thorn Bark owner=%d target=%d: %v", e.ownerObjectID, e.attackerID, err)
	}
}

func (e arenaThornReaction) hitLocked(owner gameplayPeerSession) (*arenaAbilityTargets, error) {
	// Build 103 chunk 188 reflects Life/Physical damage with zero coefficient
	// and only IsPhysicalDamage, so the returned hit cannot trigger Thorn Bark.
	definition := sim.AbilityDefinition{Name: "ThornBarkModifier", DamageType: 2, DamageSource: 0,
		DescriptorMask: 1 << 6, IsDescriptorFound: true, IsDamageTypeFound: true, IsDamageSourceFound: true}
	targets := e.runtime.registry.abilityTargetsLocked(e.runtime, owner, definition, e.timestamp).(*arenaAbilityTargets)
	attacker, isFound := targets.NPC(e.attackerID)
	if !isFound || attacker.IsDefeated || attacker.HitPoint <= 0 {
		return nil, nil
	}
	damage, err := zoneability.ProjectDamage(e.creature, definition, e.damage, e.damage)
	if err != nil {
		return nil, fmt.Errorf("thornDamage: %w", err)
	}
	if damage.Minimum <= 0 {
		return nil, nil
	}
	critical, err := sim.ResolveCriticalDamage(e.match.random, damage.Minimum, owner.binding.Difficulty,
		sim.CriticalProfile{Rating: e.creature.CriticalRating, AutoCrit: e.creature.AutoCrit,
			DamageIncrease: e.creature.CriticalDamageIncrease}, e.runtime.program.Critical)
	if err != nil {
		return nil, fmt.Errorf("thornCritical: %w", err)
	}
	position := game.Vec3(owner.playerPosition)
	result, err := targets.Hit(zonenpc.HitRequest{SourceObjectID: e.ownerObjectID,
		TargetObjectID: e.attackerID, Damage: critical.Damage, SourcePosition: &position,
		Metadata: zoneability.NPCDamageMetadata(definition), IsCritical: critical.IsCritical})
	if err != nil {
		return nil, fmt.Errorf("thornHit: %w", err)
	}
	packets, err := targets.packets([]zoneability.AreaResult{{Snapshot: attacker, Damage: result,
		IsCritical: critical.IsCritical, Definition: definition}})
	if err != nil {
		return targets, fmt.Errorf("thornPackets: %w", err)
	}
	if result.Damage > 0 {
		packet, effectErr := raknet.MarshalApplication(raknet.ServerEventMessage{
			Asset: util.HashID("thorns_target_effect.ServerEventDef"), ObjectID: e.attackerID,
		})
		if effectErr == nil {
			packets = append(packets, packet)
		} else if e.runtime.logger != nil {
			e.runtime.logger.Printf("Arena Thorn Bark hit effect target=%d: %v", e.attackerID, effectErr)
		}
	}
	e.runtime.registry.queueFieldMedicRealmPacketsLocked(nil, owner.binding.GameID, packets)
	return targets, nil
}
