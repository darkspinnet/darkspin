package gameplay

import (
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/sporenet"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

type thornBarkReflection struct {
	hitEffect      string
	sessionKey     string
	generation     uint64
	binding        game.GameplayBinding
	packet         raknet.Packet
	sourceObjectID uint32
	result         zoneability.AreaResult
	transition     campaignDamageTransition
}

// Retain connection identity and schedulers, never a request payload, response
// collector or command-scoped cancellation, for reactions on another peer.
func gameplaySchedulePacket(packet raknet.Packet) raknet.Packet {
	packet = packet.Autonomous()
	var address *net.UDPAddr
	if packet.Address != nil {
		endpoint := *packet.Address
		endpoint.IP = append(net.IP(nil), packet.Address.IP...)
		address = &endpoint
	}
	return raknet.Packet{
		Address: address, TransportGeneration: packet.TransportGeneration,
		Schedule: packet.Schedule, ScheduleFunc: packet.ScheduleFunc,
		ScheduleGroup: packet.ScheduleGroup, ScheduleGroupResult: packet.ScheduleGroupResult,
	}
}

func (e campaignNPCActionRuntime) applyEnemyAttackDamage(
	peerSession *gameplayPeerSession, generation uint64,
	plan zonenpc.AttackPlan, result zonenpc.AttackResult, timestamp uint64,
) ([][]byte, sporenet.PlayerStatDelta, thornBarkReflection, bool, error) {
	previousHitPoint := float32(0)
	var hound zonecompanion.Actor
	if peerSession != nil {
		target, isFound := peerSession.campaignNPCTarget(generation, plan.TargetObjectID)
		if isFound && target.IsHero {
			previousHitPoint = target.HitPoint
		} else if isFound && plan.Profile.DescriptorMask&1 != 0 && peerSession.zone.Companion() != nil {
			pet, isPetFound := peerSession.zone.Companion().Snapshot(plan.TargetObjectID)
			if isPetFound && pet.Noun == util.HashID("PlasmaSentinelPet.Noun") && pet.HitPoint > 0 {
				hound = pet
			}
		}
	}
	packets, statDelta, isApplied, err := e.applyEnemyDamage(
		peerSession, generation, plan, result, timestamp, false, false, false,
	)
	if err != nil {
		return nil, statDelta, thornBarkReflection{}, false, fmt.Errorf("attackDamage: %w", err)
	}
	if isApplied && hound.ObjectID != 0 {
		current, isFound := peerSession.zone.Companion().Snapshot(hound.ObjectID)
		if !isFound || current.HitPoint < hound.HitPoint {
			reflection, reflectErr := e.commitHoundThornsLocked(peerSession, hound, plan.SourceObjectID)
			if reflectErr != nil {
				return packets, statDelta, thornBarkReflection{}, true, fmt.Errorf("houndReflect: %w", reflectErr)
			}
			return packets, statDelta, reflection, true, nil
		}
	}
	if !isApplied || previousHitPoint <= 0 {
		return packets, statDelta, thornBarkReflection{}, isApplied, nil
	}
	target, isFound := peerSession.campaignNPCTarget(generation, plan.TargetObjectID)
	if !isFound || target.HitPoint <= 0 {
		return packets, statDelta, thornBarkReflection{}, true, nil
	}
	// Damage reactions may have changed the session or deployed a replacement.
	// Resolve it again and never let a replacement reflect the previous hit.
	targetSession, targetSessionKey := e.heroTargetSession(peerSession, target)
	if targetSession == nil {
		return packets, statDelta, thornBarkReflection{}, true, nil
	}
	acceptedDamage := max(float32(0), previousHitPoint-target.HitPoint)
	shockRuntime := campaignAbilityCommandRuntime{registry: e.registry, npc: e, now: e.now,
		modifierPool: e.modifierPool, effectPool: e.effectPool, logger: e.logger}
	shockRuntime.queueEquipmentShockLocked(targetSession, plan.SourceObjectID, plan.Profile.DescriptorMask,
		acceptedDamage, peerSession.zone.NPCRandom(), timestamp)
	reflection, err := e.commitThornBarkReflection(targetSession, plan, acceptedDamage, e.now())
	if err != nil {
		return nil, sporenet.PlayerStatDelta{}, thornBarkReflection{}, false,
			fmt.Errorf("thornBarkCommit: %w", err)
	}
	if targetSessionKey != "" {
		reflection.sessionKey = targetSessionKey
		e.registry.sessions[targetSessionKey] = *targetSession
	}
	return packets, statDelta, reflection, true, nil
}

func (e thornBarkReflection) isEmpty() bool {
	return e.result.Damage.ObjectID == 0
}

func (e campaignNPCActionRuntime) commitThornBarkReflection(
	member *gameplayPeerSession, plan zonenpc.AttackPlan, acceptedDamage float32, at time.Time,
) (thornBarkReflection, error) {
	if member == nil || member.zone == nil || member.deployedCreatureIndex >=
		uint32(len(member.binding.Creatures)) || acceptedDamage <= 0 ||
		plan.Profile.DescriptorMask&1 == 0 || plan.TargetObjectID != member.deployedObjectID {
		return thornBarkReflection{}, nil
	}
	reflected := acceptedDamage * member.thornBarkReflectionFraction(at)
	if reflected <= 0 {
		return thornBarkReflection{}, nil
	}
	attacker, isFound := member.zone.NPCs().LiveNPC(plan.SourceObjectID)
	if !isFound || attacker.HitPoint <= 0 {
		return thornBarkReflection{}, nil
	}
	// Build 103 modifier 188 reflects Life damage with only the physical descriptor.
	definition := sim.AbilityDefinition{Name: "ThornBarkModifier", DamageType: 2, DamageSource: 0,
		DescriptorMask: 1 << 6, IsDescriptorFound: true, IsDamageTypeFound: true, IsDamageSourceFound: true}
	creature := e.registry.projectPassiveCreature(*member, member.deployedCreatureIndex, at)
	damage, err := zoneability.ProjectDamage(creature, definition, reflected, reflected)
	if err != nil {
		return thornBarkReflection{}, fmt.Errorf("thornDamage: %w", err)
	}
	if damage.Minimum <= 0 {
		return thornBarkReflection{}, nil
	}
	critical, err := sim.ResolveCriticalDamage(member.zone.NPCRandom(), damage.Minimum, member.binding.Difficulty,
		sim.CriticalProfile{Rating: creature.CriticalRating, AutoCrit: creature.AutoCrit,
			DamageIncrease: creature.CriticalDamageIncrease}, e.program.Critical)
	if err != nil {
		return thornBarkReflection{}, fmt.Errorf("thornCritical: %w", err)
	}
	position := game.Vec3(member.playerPosition)
	result, err := member.commitThorns(zonenpc.HitRequest{
		SourceObjectID: member.deployedObjectID, TargetObjectID: plan.SourceObjectID,
		Damage: critical.Damage, SourcePosition: &position, IsCritical: critical.IsCritical,
		Metadata: zoneability.NPCDamageMetadata(definition),
	}, "thorns_target_effect.ServerEventDef")
	if err != nil {
		return thornBarkReflection{}, fmt.Errorf("thornBark: %w", err)
	}
	result.result.IsCritical = critical.IsCritical
	result.result.Definition = definition
	return result, nil
}

func (e *gameplayPeerSession) commitThorns(req zonenpc.HitRequest, hitEffect string) (thornBarkReflection, error) {
	target, isFound := e.zone.NPCs().NPC(req.TargetObjectID)
	if !isFound || target.IsDefeated || target.HitPoint <= 0 {
		return thornBarkReflection{}, nil
	}
	damage, err := e.zone.NPCs().Hit(req)
	if err != nil {
		return thornBarkReflection{}, fmt.Errorf("damage: %w", err)
	}
	transition, err := e.applyCampaignDamageTransition(damage)
	if err != nil {
		return thornBarkReflection{}, fmt.Errorf("transition: %w", err)
	}
	return thornBarkReflection{
		generation: e.generation, binding: e.binding, packet: e.schedulePacket,
		sourceObjectID: req.SourceObjectID, hitEffect: hitEffect,
		result:     zoneability.AreaResult{Snapshot: target, Damage: damage},
		transition: transition,
	}, nil
}

// Build 103 PlasmaSentinelPet.AIDefinition grants chunk 95 to the pet.
// Its TookDamage handler checks the incoming melee descriptor, even on death.
func (e campaignNPCActionRuntime) commitHoundThornsLocked(member *gameplayPeerSession, pet zonecompanion.Actor, attackerID uint32) (thornBarkReflection, error) {
	for key, candidate := range e.registry.sessions {
		if candidate.zone != member.zone || !isPartyCompanionOwner(pet, candidate) {
			continue
		}
		owner := &candidate
		if isPartyCompanionOwner(pet, *member) {
			owner = member
		}
		run := owner.plasmaSentinelActive.petCast(pet.ObjectID)
		if run == nil {
			continue
		}
		index, isFound := run.petIndex(pet.ObjectID)
		if !isFound || run.pets[index].fireThornsDamage <= 0 {
			continue
		}
		position := pet.PositionAt(e.now())
		result, err := owner.commitThorns(zonenpc.HitRequest{
			SourceObjectID: pet.ObjectID, TargetObjectID: attackerID, SourcePosition: &position,
			Damage: run.pets[index].fireThornsDamage,
			Metadata: zonenpc.DamageMetadata{
				DamageSource: 1, DamageType: 3, IsDamageTypeKnown: true,
				DescriptorMask: 1<<4 | 1<<11 | 1<<15 | 1<<18,
			},
		}, "FireThornsReact.ServerEventDef")
		if err != nil {
			return thornBarkReflection{}, fmt.Errorf("houndHit: %w", err)
		}
		if owner != member {
			result.sessionKey = key
			e.registry.sessions[key] = candidate
		}
		return result, nil
	}
	return thornBarkReflection{}, nil
}

func (e *plasmaSentinelPetRun) stopFireThorns(pool *attachedEffectPool) ([][]byte, error) {
	if e.fireThornsSlot == 0 {
		return nil, nil
	}
	packet, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
		Slot: e.fireThornsSlot, IsRemovalRequested: true, IsHardStop: true, ObjectID: e.objectID,
	})
	if err != nil {
		return nil, fmt.Errorf("houndDetach: %w", err)
	}
	pool.Release(e.objectID, e.fireThornsSlot-1)
	e.fireThornsSlot = 0
	return [][]byte{packet}, nil
}

func (e gameplayPeerSession) thornBarkReflectionFraction(at time.Time) float32 {
	if e.deployedCreatureIndex >= uint32(len(e.binding.Creatures)) {
		return 0
	}
	creature := e.binding.Creatures[e.deployedCreatureIndex]
	passiveID := util.HashID("ThornBarkModifier")
	if creature.PassiveAbility != passiveID {
		if e.hasBorrowedPassive(passiveID, at) {
			if e.isOverdriveActiveAt(at) {
				return 1
			}
			return 0.50
		}
		return 0
	}
	rank := game.GameplayAbilityRank(e.binding.Creatures[:], e.deployedCreatureIndex, 1)
	if e.isOverdriveActiveAt(at) {
		// Build 103 StartOverdrive replaces the deployed passive at rank 3.
		rank = 3
	}
	if rank == 1 {
		return creature.DamageReflection
	}
	return [...]float32{0.25, 1, 0.25}[min(rank, 4)-2]
}

func (e campaignNPCActionRuntime) publishThornBarkReflection(
	packet raknet.Packet, sessionKey string, generation uint64, timestamp uint64,
	binding game.GameplayBinding, reflection thornBarkReflection,
) ([][]byte, error) {
	if reflection.isEmpty() {
		return nil, nil
	}
	if e.registry == nil || e.projection.registry == nil || e.effectPool == nil {
		return nil, errors.New("thorn bark publication unavailable")
	}
	isRemote := reflection.sessionKey != ""
	if isRemote {
		sessionKey = reflection.sessionKey
		generation = reflection.generation
		binding = reflection.binding
		packet = reflection.packet
		packet.SourceTime = timestamp
	}
	runtime := campaignDamageRuntime{
		registry: e.registry, npc: e, projection: e.projection,
		effectPool: e.effectPool, logger: e.logger,
	}
	packets, err := runtime.publishAreaResults(
		packet, sessionKey, generation, reflection.sourceObjectID,
		timestamp, binding, []zoneability.AreaResult{reflection.result},
		[]campaignDamageTransition{reflection.transition}, nil, false,
	)
	if err != nil {
		return nil, fmt.Errorf("publish: %w", err)
	}
	if reflection.result.Damage.Damage > 0 {
		effect, effectErr := raknet.MarshalApplication(raknet.ServerEventMessage{
			Asset: util.HashID(reflection.hitEffect), ObjectID: reflection.result.Damage.ObjectID,
		})
		if effectErr != nil {
			if e.logger != nil {
				e.logger.Printf("Campaign thorns hit effect target=%d: %v", reflection.result.Damage.ObjectID, effectErr)
			}
		} else {
			packets = append(packets, effect)
		}
	}
	if isRemote {
		e.registry.mutex.Lock()
		targetSession, isFound := e.registry.sessions[sessionKey]
		if isFound && targetSession.generation == generation {
			// Shared reflection feedback belongs to the attacking NPC producer's
			// committed fanout, including delivery back to this remote hero.
			targetSession.queuePackets(mutationPrivateDamagePackets(packets))
			e.registry.sessions[sessionKey] = targetSession
		}
		e.registry.mutex.Unlock()
		return gameplayPeerPresentationPackets(packets), nil
	}
	return packets, nil
}
