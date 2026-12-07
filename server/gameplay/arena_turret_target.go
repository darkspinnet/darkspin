package gameplay

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

func (e arenaAbilityTargets) damageableTrap(objectID uint32) (*arenaClaymoreRun, bool) {
	match := e.runtime.registry.arenaMatches[e.source.binding.GameID]
	if match == nil || !match.isCombatActive || match.abilityWorld == nil {
		return nil, false
	}
	run := match.abilityWorld.claymores[objectID]
	if run == nil || (run.definition.Name != "TurretTrap" && run.definition.Name != "PipeBomb") ||
		!run.isPublished || run.hitPoint <= 0 ||
		run.world != match.abilityWorld || run.gameID != e.source.binding.GameID ||
		run.objectID != objectID || run.footprint <= 0 {
		return nil, false
	}
	owner, isCurrent := run.isCurrentLocked()
	if !isCurrent || owner.binding.Team == e.source.binding.Team ||
		owner.deployedObjectID != run.ownerObjectID || owner.deployedHitPoint() <= 0 {
		return nil, false
	}
	return run, true
}

func (e arenaAbilityTargets) damageableTrapSnapshot(objectID uint32) (zonenpc.Snapshot, bool) {
	run, isFound := e.damageableTrap(objectID)
	if !isFound {
		return zonenpc.Snapshot{}, false
	}
	return zonenpc.Snapshot{
		Plan: zonenpc.SpawnPlan{
			ObjectID: objectID, Position: game.Vec3(run.position), NounName: run.definition.SpawnNoun,
			NPCProfile: game.CampaignNPCProfile{FootprintRadius: run.footprint, IsTargetable: true},
		},
		HitPoint: run.hitPoint, Faction: zonenpc.FactionNonPlayerAligned, IsPublished: true,
	}, true
}

func (e *arenaAbilityTargets) hitTrapLocked(run *arenaClaymoreRun, req zonenpc.HitRequest) (zonenpc.DamageResult, error) {
	previousHealth := run.hitPoint
	damage := max(float32(0), min(req.Damage, previousHealth))
	remainingHealth := previousHealth - damage
	healthPacket, err := raknet.MarshalApplication(raknet.CombatantDataDeltaMessage{
		ObjectID: run.objectID, HitPoints: remainingHealth, IsHitPointChanged: true,
	})
	if err != nil {
		return zonenpc.DamageResult{}, fmt.Errorf("arenaTrapHealth: %w", err)
	}
	packets := [][]byte{healthPacket}
	if remainingHealth <= 0 {
		brokenPackets, brokenErr := run.brokenPackets()
		if brokenErr != nil {
			return zonenpc.DamageResult{}, fmt.Errorf("arenaTrapBroken: %w", brokenErr)
		}
		packets = append(packets, brokenPackets...)
		packets = append(packets, run.deletePacket)
	}
	run.hitPoint = remainingHealth
	if remainingHealth <= 0 {
		run.removeLocked()
	}
	e.hits[run.objectID] = arenaAbilityHit{sourceObjectID: req.SourceObjectID, packets: packets}
	return zonenpc.DamageResult{
		ObjectID: run.objectID, PreviousHealth: previousHealth, HitPoint: remainingHealth,
		Damage: damage, ResolvedDamage: damage, IsDefeated: remainingHealth <= 0,
	}, nil
}

func (e *arenaClaymoreRun) brokenPackets() ([][]byte, error) {
	if e.definition.Name != "PipeBomb" {
		packet, err := abilityraknet.TrapObjectEffect(e.definition.HitEffectName, e.objectID, e.ownerObjectID)
		if err != nil {
			return nil, fmt.Errorf("turretBroken: %w", err)
		}
		return [][]byte{packet}, nil
	}
	removePacket, err := abilityraknet.TrapRemoveEffect(e.objectID)
	if err != nil {
		return nil, fmt.Errorf("pipeBombBrokenRemove: %w", err)
	}
	// Build-103 TookDamage publishes the broken event at the bomb pose.
	brokenPacket, err := effectraknet.Positioned(effectraknet.PositionedRequest{
		AssetID:  util.HashID("cyber_trapper_trapBroken.ServerEventDef"),
		Position: game.Vec3(e.position), Facing: game.Vec3(e.facing),
	})
	if err != nil {
		return nil, fmt.Errorf("pipeBombBrokenEffect: %w", err)
	}
	return [][]byte{removePacket, brokenPacket}, nil
}
