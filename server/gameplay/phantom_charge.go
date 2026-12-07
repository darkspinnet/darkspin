package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const phantomChargeHitGap = float32(2)
const phantomChargeTriggerMultiplier = float32(4)

// The slide and the inherited hit callback have separate target checks. The
// callback keeps Phantom Charge's AoE descriptor and damage, without the
// pass-through callback's effect or silence.
func phantomChargeEndpointPlan(plan zoneability.AreaPlan, target zonenpc.Snapshot,
	sourceRadius, targetRadius float32,
) (zoneability.AreaPlan, bool) {
	surfaceDistance := max(float32(0), plan.Center.Sub(target.Plan.Position).Length()-sourceRadius-targetRadius)
	if surfaceDistance >= phantomChargeHitGap {
		return zoneability.AreaPlan{}, false
	}
	plan.Target = []zonenpc.Snapshot{target}
	plan.Definition.HitEffectName = ""
	return plan, true
}

func phantomChargePassedTarget(start, destination game.Vec3, target zonenpc.Snapshot, sourceRadius, targetRadius float32) bool {
	return chargeSegmentDistance(start, destination, target.Plan.Position) <= phantomChargeTriggerMultiplier*sourceRadius+targetRadius
}

func phantomChargeCampaignTarget(npc *zonenpc.Session, target zonenpc.Snapshot, at time.Time) bool {
	return zoneability.IsHostileTarget(target) && npc.IntangibleRemaining(target.Plan.ObjectID, at) == 0 &&
		npc.BanishRemaining(target.Plan.ObjectID, at) == 0
}

func (e heroChargeSchedule) phantomChargeEndpointLocked(member *gameplayPeerSession, plan zoneability.AreaPlan,
	sourceRadius float32, at time.Time,
) ([]zoneability.AreaResult, []campaignDamageTransition) {
	npc := member.zone.NPCs()
	target, isFound := npc.NPC(e.targetObjectID)
	if !isFound || !phantomChargeCampaignTarget(npc, target, at) {
		return nil, nil
	}
	endpoint, isEligible := phantomChargeEndpointPlan(plan, target, sourceRadius, target.Plan.ActorFootprintRadius())
	if !isEligible {
		return nil, nil
	}
	results, err := zoneability.CommitArea(member.zone.Population().Random(), npc, endpoint,
		e.creature, member.binding.Difficulty, e.runtime.program.Critical)
	if err != nil {
		if e.runtime.logger != nil {
			e.runtime.logger.Printf("Phantom Charge arrival damage failed target=%d: %v", e.targetObjectID, err)
		}
		return nil, nil
	}
	transitions := make([]campaignDamageTransition, 0, len(results))
	for _, result := range results {
		transition, transitionErr := member.applyCampaignDamageTransition(result.Damage)
		if transitionErr != nil {
			if e.runtime.logger != nil {
				e.runtime.logger.Printf("Phantom Charge arrival damage transition failed target=%d: %v", result.Damage.ObjectID, transitionErr)
			}
			continue
		}
		transitions = append(transitions, transition)
	}
	return results, transitions
}

func phantomChargeFootprint(program Programs, noun uint32, fallback float32) float32 {
	footprint, isFound := program.NavigationFootprintsByNoun[noun]
	if !isFound {
		return fallback
	}
	radius, err := footprint.ActorRadius(1)
	if err != nil || radius <= 0 {
		return fallback
	}
	return radius
}

func (e arenaAbilityTargets) phantomChargeTargetRadius(target zonenpc.Snapshot, at time.Time) (float32, bool) {
	if !zoneability.IsHostileTarget(target) {
		return 0, false
	}
	objectID := target.Plan.ObjectID
	if _, member, isFound := e.member(objectID); isFound {
		if member.deployedCreatureIndex >= uint32(len(member.binding.Creatures)) {
			return 0, false
		}
		creature := member.binding.Creatures[member.deployedCreatureIndex]
		return phantomChargeFootprint(e.runtime.program, creature.Noun, target.Plan.ActorFootprintRadius()),
			!member.isHeroIntangible(at)
	}
	if _, actor, isFound := e.combatPet(objectID); isFound {
		return actor.ActorFootprintRadius(), !actor.IsIntangible
	}
	if _, actor, isFound := e.sprite(objectID); isFound {
		return actor.ActorFootprintRadius(), !actor.IsIntangible
	}
	return target.Plan.ActorFootprintRadius(), true
}

func (e *arenaHeroChargeRun) phantomChargeEndpointLocked(plan zoneability.AreaPlan,
	sourceRadius float32, timestamp uint64,
) (*arenaAbilityTargets, [][]byte, error) {
	source, isCurrent := e.currentLocked()
	if !isCurrent {
		return nil, nil, nil
	}
	// Each Arena commit owns its own hit packets and immediate damage results.
	// An endpoint hit on the same object must leave the pass-through hit intact.
	targets := e.runtime.registry.abilityTargetsLocked(e.runtime, source, e.definition, timestamp).(*arenaAbilityTargets)
	target, isFound := targets.NPC(e.targetObjectID)
	if !isFound {
		return nil, nil, nil
	}
	targetRadius, isEligible := targets.phantomChargeTargetRadius(target, e.runtime.now())
	if !isEligible {
		return nil, nil, nil
	}
	endpoint, isInRange := phantomChargeEndpointPlan(plan, target, sourceRadius, targetRadius)
	if !isInRange {
		return nil, nil, nil
	}
	match := e.runtime.registry.arenaMatches[e.gameID]
	results, err := zoneability.CommitArea(match.random, targets, endpoint, e.creature, source.binding.Difficulty, e.runtime.program.Critical)
	if err != nil {
		return targets, nil, fmt.Errorf("phantomEndpointDamage: %w", err)
	}
	packets, err := targets.packets(results)
	if err != nil {
		return targets, nil, fmt.Errorf("phantomEndpointPackets: %w", err)
	}
	return targets, packets, nil
}

func phantomChargeSlideEffect(result zoneability.AreaResult) ([]byte, error) {
	if result.Definition.HitEffectName == "" {
		return nil, nil
	}
	packet, err := raknet.MarshalApplication(raknet.ServerEventMessage{
		Asset: util.HashID(result.Definition.HitEffectName), ObjectID: result.Damage.ObjectID,
	})
	if err != nil {
		return nil, fmt.Errorf("phantomSlideEffect: %w", err)
	}
	return packet, nil
}
