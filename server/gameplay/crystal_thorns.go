package gameplay

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zonehero "github.com/darkspinnet/darkspin/server/zone/hero"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const crystalThornsDescriptor = 1 << 11 // nDescriptors.HitReactNone

type heroDamageReaction struct {
	critical       sim.CriticalProfile
	runtime        campaignNPCActionRuntime
	identity       gameplayProducerIdentity
	packet         raknet.Packet
	timestamp      uint64
	heroObjectID   uint32
	heroPosition   game.Vec3
	attackObjectID uint32
	damages        []float32
	definition     sim.AbilityDefinition
	lifeStealBonus float32
}

func (e campaignNPCActionRuntime) scheduleCrystalThornsLocked(
	member *gameplayPeerSession, plan zonenpc.AttackPlan, timestamp uint64,
) {
	if plan.Profile.DescriptorMask&1 == 0 || plan.SourceObjectID == 0 ||
		plan.TargetObjectID == 0 || plan.SourceObjectID == plan.TargetObjectID {
		return
	}
	damages := member.crystalInventory.ThornsDamages()
	if len(damages) == 0 {
		return
	}
	definition := sim.AbilityDefinition{
		DescriptorMask: crystalThornsDescriptor, IsDescriptorFound: true,
		DamageType: 2, IsDamageTypeFound: true, DamageSource: 0, IsDamageSourceFound: true,
	}
	// A lethal hit can already have deployed the next squad member.
	for index := range member.binding.Creatures {
		if zonehero.ObjectID(member.binding.Slot, uint32(index)) != plan.TargetObjectID {
			continue
		}
		creature := e.registry.projectPassiveCreature(*member, uint32(index), e.now())
		for slot, damage := range damages {
			projected, err := zoneability.ProjectDamage(creature, definition, damage, damage)
			if err != nil {
				e.logger.Printf("Thorns projection failed hero=%d: %v", plan.TargetObjectID, err)
				return
			}
			damages[slot] = projected.Minimum
		}
		e.scheduleHeroReactionLocked(member, plan, timestamp, damages, definition, 0, reactionCriticalProfile(creature))
		return
	}
}

func reactionCriticalProfile(creature game.GameplayCreature) sim.CriticalProfile {
	return sim.CriticalProfile{Rating: creature.CriticalRating, AutoCrit: creature.AutoCrit, DamageIncrease: creature.CriticalDamageIncrease}
}

func (e campaignNPCActionRuntime) scheduleHeroReactionLocked(
	member *gameplayPeerSession, plan zonenpc.AttackPlan, timestamp uint64,
	damages []float32, definition sim.AbilityDefinition, lifeStealBonus float32, critical sim.CriticalProfile,
) {
	sessionKey, isFound := e.registry.memberEndpoints[gameplaySessionMemberKey(*member)]
	if !isFound {
		return
	}
	packet := member.schedulePacket
	if packet.ScheduleGroup == nil && packet.ScheduleGroupResult == nil {
		e.logger.Printf("Hero reaction scheduler unavailable object=%d", plan.TargetObjectID)
		return
	}
	packet.SourceTime = timestamp
	identity := gameplayProducerIdentityFromSession(sessionKey, *member, true)
	reaction := heroDamageReaction{
		critical:   critical,
		definition: definition, lifeStealBonus: lifeStealBonus,
		runtime: e, identity: identity, packet: packet, timestamp: timestamp,
		heroObjectID: plan.TargetObjectID, heroPosition: plan.TargetPosition,
		attackObjectID: plan.SourceObjectID, damages: damages,
	}
	producer := e.registry.producerGuard.scheduledProducer(identity, raknet.ScheduledPacketProducer{Produce: reaction.produce})
	producers := []raknet.ScheduledPacketProducer{producer}
	var cancel raknet.CancelSchedule
	var err error
	if packet.ScheduleGroupResult != nil {
		cancel, err = packet.ScheduleGroupResult(producers, nil)
	} else {
		cancel, err = packet.ScheduleGroup(producers)
	}
	if err != nil {
		if cancel != nil {
			cancel()
		}
		e.logger.Printf("Hero reaction schedule failed object=%d: %v", plan.TargetObjectID, err)
	}
}

func (e heroDamageReaction) produce() ([][]byte, error) {
	registry := e.runtime.registry
	registry.mutex.Lock()
	member, isFound := registry.sessions[e.identity.sessionKey]
	if !isFound || member.generation != e.identity.zoneGeneration ||
		member.transportGeneration != e.identity.transportGeneration || member.zone == nil || member.zone.NPCs() == nil {
		registry.mutex.Unlock()
		return nil, nil
	}
	binding := member.binding
	results := make([]zoneability.AreaResult, 0, len(e.damages))
	transitions := make([]campaignDamageTransition, 0, len(e.damages))
	for _, damage := range e.damages {
		attacker, isAttackerFound := member.zone.NPCs().NPC(e.attackObjectID)
		if !isAttackerFound || attacker.IsDefeated || attacker.HitPoint <= 0 {
			break
		}
		critical, err := sim.ResolveCriticalDamage(member.zone.NPCRandom(), damage, binding.Difficulty, e.critical, e.runtime.program.Critical)
		if err != nil {
			e.runtime.logger.Printf("Hero reaction critical roll failed hero=%d: %v", e.heroObjectID, err)
			break
		}
		result, err := member.zone.NPCs().Hit(zonenpc.HitRequest{
			SourceObjectID: e.heroObjectID, TargetObjectID: e.attackObjectID,
			SourcePosition: &e.heroPosition, Damage: critical.Damage, IsCritical: critical.IsCritical,
			Metadata: zonenpc.DamageMetadata{
				DamageType: e.definition.DamageType, DamageSource: e.definition.DamageSource,
				IsDamageTypeKnown: e.definition.IsDamageTypeFound, DescriptorMask: e.definition.DescriptorMask,
			},
		})
		if err != nil {
			e.runtime.logger.Printf("Hero reaction damage failed attacker=%d: %v", e.attackObjectID, err)
			break
		}
		// A lethal hit can deploy a replacement before the reaction runs.
		// Credit the kill without giving the replacement its attack passives.
		isHitHeroDeployed := member.deployedObjectID == e.heroObjectID && member.deployedHitPoint() > 0
		transition, err := member.applyCampaignDamageTransitionWithLifeSteal(result, isHitHeroDeployed, e.lifeStealBonus)
		if err != nil {
			e.runtime.logger.Printf("Hero reaction transition failed attacker=%d: %v", e.attackObjectID, err)
		}
		if !isHitHeroDeployed && result.IsDefeated && !attacker.Plan.IsFixture && !attacker.Plan.IsExperienceSuppressed {
			transition.experience = attacker.Plan.Experience
		}
		results = append(results, zoneability.AreaResult{
			Snapshot: attacker, Damage: result, IsCritical: critical.IsCritical,
			Definition: e.definition,
		})
		transitions = append(transitions, transition)
	}
	registry.sessions[e.identity.sessionKey] = member
	registry.mutex.Unlock()
	if len(results) == 0 {
		return nil, nil
	}
	runtime := campaignDamageRuntime{
		registry: registry, npc: e.runtime, projection: e.runtime.projection,
		effectPool: e.runtime.effectPool, logger: e.runtime.logger,
	}
	packets, err := runtime.publishAreaResults(e.packet, e.identity.sessionKey, e.identity.zoneGeneration, e.heroObjectID,
		e.timestamp, binding, results, transitions, nil, false)
	if err != nil {
		return nil, fmt.Errorf("reactionPublish: %w", err)
	}
	return packets, nil
}
