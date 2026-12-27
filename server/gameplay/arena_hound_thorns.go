package gameplay

import (
	"errors"
	"fmt"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

func (e *arenaCombatPetRun) attachArenaFireThornsLocked(owner gameplayPeerSession) error {
	match := e.runtime.registry.arenaMatches[e.gameID]
	if match == nil || match.effectPool == nil || e.fireThorns != nil {
		return nil
	}
	effects, err := e.runtime.registry.allocateAbilityChannelEffectsLocked(owner, match.effectPool, []uint32{e.objectID})
	if errors.Is(err, errChannelAttachmentCapacity) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("arenaHoundAuraAllocate: %w", err)
	}
	slot := effects.Slots()[0].slot
	packet, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
		Slot: slot + 1, ObjectID: e.objectID, Asset: util.HashID("FireThornsStatus.ServerEventDef"), IsForceAttached: true,
	})
	if err != nil {
		effects.Retire()
		return fmt.Errorf("arenaHoundAuraCreate: %w", err)
	}
	err = e.runtime.registry.publishChannelEffectsLocked(effects, [][]byte{packet})
	if err != nil {
		effects.Retire()
		return fmt.Errorf("arenaHoundAuraPublish: %w", err)
	}
	e.fireThorns = effects
	return nil
}

type arenaHoundThornsHit struct {
	pet        *arenaCombatPetRun
	round      int
	position   game.Vec3
	attackerID uint32
	damage     float32
	timestamp  uint64
}

// Build 103 chunk 95 reacts to melee damage even when the Pain Hound dies.
func (e *arenaCombatPetRun) queueArenaHoundThornsLocked(position game.Vec3, attackerID uint32, timestamp uint64) {
	if e.plasmaOwner == nil || attackerID == 0 || e.runtime.registry.timer == nil {
		return
	}
	match := e.runtime.registry.arenaMatches[e.gameID]
	if match == nil || !match.isCombatActive {
		return
	}
	damage := e.plasmaOwner.pets[e.plasmaIndex].fireThornsDamage
	if damage <= 0 {
		return
	}
	hit := arenaHoundThornsHit{pet: e, round: match.result.roundIndex, position: position,
		attackerID: attackerID, damage: damage, timestamp: timestamp}
	cancel, err := e.runtime.registry.timer.Schedule(0, hit.apply)
	if err == nil && cancel == nil {
		err = errors.New("reaction cancellation unavailable")
	}
	if err != nil && e.runtime.logger != nil {
		e.runtime.logger.Printf("Arena Fire Thorns schedule source=%d target=%d: %v", e.objectID, attackerID, err)
	}
}

func (e arenaHoundThornsHit) apply() {
	runtime := e.pet.runtime
	registry := runtime.registry
	registry.mutex.Lock()
	owner, isFound := registry.sessions[e.pet.sessionKey]
	match := registry.arenaMatches[e.pet.gameID]
	if !isFound || owner.generation != e.pet.generation || owner.binding.GameID != e.pet.gameID ||
		match == nil || match.abilityWorld != e.pet.world || !match.isCombatActive || match.result.roundIndex != e.round {
		registry.mutex.Unlock()
		return
	}
	targets, err := e.hitLocked(owner)
	registry.mutex.Unlock()
	if targets != nil {
		targets.finish()
	}
	if err != nil && runtime.logger != nil {
		runtime.logger.Printf("Arena Fire Thorns hit source=%d target=%d: %v", e.pet.objectID, e.attackerID, err)
	}
}

func (e arenaHoundThornsHit) hitLocked(owner gameplayPeerSession) (*arenaAbilityTargets, error) {
	runtime := e.pet.runtime
	definition := sim.AbilityDefinition{Name: "PlasmaSentinelPet_FireThorns", DamageType: 3, DamageSource: 1,
		DescriptorMask: 1<<4 | 1<<11 | 1<<15 | 1<<18, IsDescriptorFound: true, IsDamageTypeFound: true, IsDamageSourceFound: true}
	targets := runtime.registry.abilityTargetsLocked(runtime, owner, definition, e.timestamp).(*arenaAbilityTargets)
	attacker, isFound := targets.NPC(e.attackerID)
	if !isFound || !zoneability.IsHostileTarget(attacker) {
		return nil, nil
	}
	damage, err := targets.Hit(zonenpc.HitRequest{SourceObjectID: e.pet.objectID, TargetObjectID: e.attackerID,
		Damage: e.damage, SourcePosition: &e.position, Metadata: zoneability.NPCDamageMetadata(definition)})
	if err != nil {
		return nil, fmt.Errorf("arenaHoundThornsHit: %w", err)
	}
	packets, err := targets.packets([]zoneability.AreaResult{{Snapshot: attacker, Damage: damage, Definition: definition}})
	if err != nil {
		return targets, fmt.Errorf("arenaHoundThornsPackets: %w", err)
	}
	effect, err := raknet.MarshalApplication(raknet.ServerEventMessage{
		Asset: util.HashID("FireThornsReact.ServerEventDef"), ObjectID: e.attackerID,
	})
	if err == nil {
		packets = append(packets, effect)
	}
	runtime.registry.queueArenaForcePulsePacketsLocked(e.pet.gameID, packets)
	if err != nil {
		return targets, fmt.Errorf("arenaHoundThornsEffect: %w", err)
	}
	return targets, nil
}
