package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// The shared six-tick channel keeps its authored animation, beam attachment,
// protection, healing and release schedule. Arena supplies a live player target.
// The registry is locked on entry and unlocked on every return.
func (e heroDrainSchedule) tickArenaNecroLocked(source gameplayPeerSession, deadline time.Duration) ([][]byte, error) {
	timestamp := e.packet.SourceTime + uint64(deadline/time.Millisecond)
	targets := e.runtime.registry.abilityTargetsLocked(e.runtime, source, e.definition, timestamp).(*arenaAbilityTargets)
	target, isFound := targets.NPC(e.targetObjectID)
	_, _, isPlayerTarget := targets.member(e.targetObjectID)
	maximumDistance := e.definition.MaximumDrainDistance +
		source.deployedCampaignActorFootprintRadius() + target.Plan.ActorFootprintRadius()
	if !isFound || !isPlayerTarget || target.HitPoint <= 0 ||
		game.Vec3(source.playerPosition).Sub(target.Plan.Position).Length() > maximumDistance {
		source.heroDrain = nil
		e.run.cast.release.Rollback(e.run.cast.releaseReservation)
		e.run.clearCancel()
		e.runtime.registry.sessions[e.sessionKey] = source
		packets, err := e.endPackets(deadline)
		e.runtime.registry.mutex.Unlock()
		if err != nil {
			return nil, fmt.Errorf("arenaNecroEnd: %w", err)
		}
		return packets, nil
	}
	err := e.activateProtectionLocked(&source, deadline)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaNecroProtection: %w", err)
	}
	e.run.cast.activateLocked(e.run.cast.revision)
	tickDefinition := e.definition
	tickDefinition.MinimumDamage = e.definition.MinimumDamagePerTick
	tickDefinition.MaximumDamage = e.definition.MaximumDamagePerTick
	damage, err := zoneability.ProjectDamage(e.creature, tickDefinition,
		tickDefinition.MinimumDamage, tickDefinition.MaximumDamage)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaNecroDamage: %w", err)
	}
	match := e.runtime.registry.arenaMatches[source.binding.GameID]
	if match == nil || match.random == nil || !match.isCombatActive {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	results, err := zoneability.CommitArea(match.random, targets, zoneability.AreaPlan{
		SourceObjectID: e.sourceObjectID, AbilityID: util.HashID(e.definition.Name),
		Definition: tickDefinition, Damage: damage, Target: []zonenpc.Snapshot{target},
		Center: game.Vec3(target.Plan.Position), IsSingleTarget: true,
	}, e.creature, source.binding.Difficulty, e.runtime.program.Critical)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaNecroCommit: %w", err)
	}
	if len(results) == 0 || results[0].Damage.Damage <= 0 {
		e.runtime.registry.sessions[e.sessionKey] = source
		e.runtime.registry.mutex.Unlock()
		targets.finish()
		return nil, nil
	}
	healing, isCritical, err := e.resolveHealing(match.random, source)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		targets.finish()
		return nil, fmt.Errorf("arenaNecroHealing: %w", err)
	}
	maximum, _, err := source.deployedResourceMaximum()
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		targets.finish()
		return nil, fmt.Errorf("arenaNecroMaximum: %w", err)
	}
	previous := source.deployedHitPoint()
	health := min(maximum, previous+healing)
	healed := health - previous
	overflowPackets, err := source.commitHeroHealing(source.deployedCreatureIndex, previous, health, healing)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		targets.finish()
		return nil, fmt.Errorf("arenaNecroHeal: %w", err)
	}
	if healed > 0 {
		match.result.recordHealing(source.binding.UserID, source.binding.UserID, healed)
	}
	effectPackets, err := e.run.attachEffects(e.definition.MuzzleEffectName, e.definition.HitEffectName)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		targets.finish()
		return nil, fmt.Errorf("arenaNecroEffects: %w", err)
	}
	e.runtime.registry.sessions[e.sessionKey] = source
	e.run.queuePresentationLocked(effectPackets)
	var healingPackets [][]byte
	if healing > 0 {
		healingPackets, err = supportHealerHealingPackets(e.sourceObjectID, e.sourceObjectID, previous, health, healing, isCritical)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			targets.finish()
			return nil, fmt.Errorf("arenaNecroHealPacket: %w", err)
		}
	}
	healingPackets = append(healingPackets, overflowPackets...)
	e.runtime.registry.queueArenaAbilityResourcesLocked(source, healingPackets)
	e.runtime.registry.mutex.Unlock()
	packets, err := targets.packets(results)
	targets.finish()
	if err != nil {
		return nil, fmt.Errorf("arenaNecroPackets: %w", err)
	}
	return append(packets, healingPackets...), nil
}
