package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const equipmentShockInterval = 100 * time.Millisecond

// Shock Field applies ShockModifier at its default rank-one duration.
const equipmentShockDuration = 3 * time.Second

type equipmentShockResponse struct {
	runtime    campaignAbilityCommandRuntime
	packet     raknet.Packet
	key        string
	generation uint64
	objectID   uint32
	attackerID uint32
	timestamp  uint64
}

// queueEquipmentShockLocked retains one pending attacker per linked item
// modifier. Build-103 chunk681 overwrites the pending response on another hit.
func (e campaignAbilityCommandRuntime) queueEquipmentShockLocked(member *gameplayPeerSession,
	attackerID uint32, descriptorMask uint32, damage float32, random *sim.SimulatorRandom, timestamp uint64,
) {
	if member == nil || damage <= 0 || descriptorMask&1 == 0 || attackerID == 0 ||
		attackerID == member.deployedObjectID || member.deployedHitPoint() <= 0 ||
		!member.equipmentGrants().Has(game.EquipmentGrantShockField) || random == nil {
		return
	}
	packet := gameplaySchedulePacket(member.schedulePacket)
	if packet.Address == nil {
		return
	}
	key := packet.Address.String()
	if member.binding.Mode == game.ModeArena {
		targets := arenaAbilityTargets{runtime: e, source: *member}
		_, _, isFound := targets.member(attackerID)
		if !isFound {
			return
		}
	} else {
		if member.zone == nil || member.zone.NPCs() == nil {
			return
		}
		attacker, isFound := member.zone.NPCs().NPC(attackerID)
		if !isFound || !zoneability.IsHostileTarget(attacker) {
			return
		}
	}
	// The roll is authored, but both outcomes of the LT/JMP pair (PCs64–65)
	// lead to the same assignment. Preserve the draw and the pending target.
	random.Float64()
	now := e.now()
	if pending := member.equipmentShock; pending != nil && pending.objectID == member.deployedObjectID &&
		pending.generation == member.generation && pending.key == key {
		pending.attackerID = attackerID
		return
	}
	delay := now.Truncate(equipmentShockInterval).Add(equipmentShockInterval).Sub(now)
	response := &equipmentShockResponse{runtime: e, packet: packet, key: key, generation: member.generation,
		objectID: member.deployedObjectID, attackerID: attackerID, timestamp: timestamp + uint64(delay/time.Millisecond)}
	err := scheduleNPCProducer(e.registry, packet, delay, response.produce)
	if err != nil {
		if e.logger != nil {
			e.logger.Printf("Equipment Shock Field schedule failed for object=%d: %v", member.deployedObjectID, err)
		}
		return
	}
	member.equipmentShock = response
}

func (e *equipmentShockResponse) produce() ([][]byte, error) {
	runtime := e.runtime
	runtime.registry.mutex.Lock()
	member, isFound := runtime.registry.sessions[e.key]
	if !isFound || member.generation != e.generation || member.equipmentShock != e {
		runtime.registry.mutex.Unlock()
		return nil, nil
	}
	member.equipmentShock = nil
	runtime.registry.sessions[e.key] = member
	if member.deployedObjectID != e.objectID || member.deployedHitPoint() <= 0 ||
		!member.equipmentGrants().Has(game.EquipmentGrantShockField) {
		runtime.registry.mutex.Unlock()
		return nil, nil
	}
	modifierID := util.HashID("ShockModifier")
	attackerID := e.attackerID
	if member.binding.Mode == game.ModeArena {
		plan := zoneability.AreaPlan{SourceObjectID: e.objectID, AbilityID: util.HashID("Loot_ShockField"),
			Definition: sim.AbilityDefinition{Name: "Loot_ShockField", RootModifierID: modifierID,
				StatusKind: sim.AbilityStatusKindStun, StatusDuration: equipmentShockDuration}}
		packets, err := runtime.applyArenaTargetStatusLocked(e.key, e.generation, e.objectID, e.timestamp, plan, []uint32{attackerID})
		runtime.registry.mutex.Unlock()
		if err != nil {
			return packets, fmt.Errorf("arenaShockField: %w", err)
		}
		return packets, nil
	}
	if member.zone == nil || member.zone.NPCs() == nil {
		runtime.registry.mutex.Unlock()
		return nil, nil
	}
	attacker, isFound := member.zone.NPCs().NPC(attackerID)
	runtime.registry.mutex.Unlock()
	if !isFound || !zoneability.IsHostileTarget(attacker) {
		return nil, nil
	}
	result := zoneability.AreaResult{Snapshot: attacker, Damage: zonenpc.DamageResult{ObjectID: attackerID}}
	damageRuntime := campaignDamageRuntime{registry: runtime.registry, npc: runtime.npc, logger: runtime.logger}
	packets, err := damageRuntime.publishNPCStuns(e.packet, e.key, e.generation, e.objectID, e.timestamp,
		[]zoneability.AreaResult{result}, modifierID, equipmentShockDuration)
	if err != nil {
		return packets, fmt.Errorf("campaignShockField: %w", err)
	}
	return packets, nil
}
