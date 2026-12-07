package gameplay

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
)

func fieldMedicArenaDebuffSource(modifierID uint32) string {
	switch modifierID {
	case util.HashID("TCShieldedSentinel_Support_Snare"):
		return "TCShieldedSentinelSupport"
	case 0x95917802:
		return "MissileTempestSupport"
	case util.HashID("VoodooTempestWeaken"):
		return "VoodooTempestSupport"
	default:
		return ""
	}
}

func (e *fieldMedicActiveSchedule) transferArenaDebuffsLocked(source gameplayPeerSession, now time.Time) error {
	registry := e.runtime.registry
	timestamp := e.packet.SourceTime + uint64(e.definition.HitDelay/time.Millisecond)
	var allies []arenaFieldMedicHero
	var opponents []arenaFieldMedicHero
	var transferErr error
	for key, member := range registry.sessions {
		if member.binding.Mode != game.ModeArena || member.binding.GameID != source.binding.GameID ||
			!member.isArenaCombatActive || member.isRejoinPending || !member.stage.IsDungeon() ||
			member.deployedObjectID == 0 || member.deployedHitPoint() <= 0 || member.isHeroIntangible(now) {
			continue
		}
		err := member.advancePlayerPosition(now, raknet.Vector3{})
		if err != nil {
			transferErr = errors.Join(transferErr, fmt.Errorf("arenaTransferPosition[%d]: %w", member.deployedObjectID, err))
			continue
		}
		registry.sessions[key] = member
		if zonegeometry.Distance(e.arenaCastCenter, game.Vec3(member.playerPosition)) > e.definition.Radius {
			continue
		}
		hero := arenaFieldMedicHero{key: key, objectID: member.deployedObjectID}
		if member.binding.Team == source.binding.Team {
			allies = append(allies, hero)
		} else {
			opponents = append(opponents, hero)
		}
	}
	slices.SortFunc(allies, compareArenaFieldMedicHeroes)
	slices.SortFunc(opponents, compareArenaFieldMedicHeroes)
	chosen := make(map[uint32]*arenaHitStatus)
	for _, hero := range allies {
		member := registry.sessions[hero.key]
		var originals []*arenaHitStatus
		for _, status := range member.arenaHitStatuses {
			if status != nil && status.baseDuration > 0 && status.rank > 0 &&
				fieldMedicArenaDebuffSource(status.modifierID) != "" &&
				status.matches(member) && now.Before(status.expiresAt) {
				originals = append(originals, status)
			}
		}
		if len(originals) == 0 {
			continue
		}
		slices.SortFunc(originals, compareArenaFieldMedicStatuses)
		for _, status := range originals {
			winner := chosen[status.modifierID]
			if winner == nil || status.rank > winner.rank {
				chosen[status.modifierID] = status
			}
			status.retire(&member)
		}
		registry.sessions[hero.key] = member
		transferErr = errors.Join(transferErr, e.queueArenaTransferEffect(source.binding.GameID, hero.objectID, e.definition.AllyEffectName))
	}
	var captured []*arenaHitStatus
	for _, status := range chosen {
		captured = append(captured, status)
	}
	slices.SortFunc(captured, compareArenaFieldMedicStatuses)
	for _, hero := range opponents {
		isTransferred := false
		for _, status := range captured {
			key := arenaHitStatusKey{modifierID: status.modifierID}
			if status.isCasterUnique {
				key.sourceObjectID = e.sourceObjectID
			}
			previous := registry.sessions[hero.key].arenaHitStatuses[key]
			plan := status.fieldMedicTransferPlan(e.sourceObjectID)
			packets, err := e.runtime.applyArenaTargetStatusLocked(e.sessionKey, e.generation,
				e.sourceObjectID, timestamp, plan, []uint32{hero.objectID})
			if err != nil {
				transferErr = errors.Join(transferErr, fmt.Errorf("arenaTransfer[%d/%#x]: %w", hero.objectID, status.modifierID, err))
				continue
			}
			registry.queueArenaForcePulsePacketsLocked(source.binding.GameID, packets)
			current := registry.sessions[hero.key].arenaHitStatuses[key]
			isTransferred = isTransferred || (current != nil && current != previous)
		}
		if isTransferred {
			transferErr = errors.Join(transferErr, e.queueArenaTransferEffect(source.binding.GameID, hero.objectID, e.definition.EnemyEffectName))
		}
	}
	if transferErr != nil {
		return fmt.Errorf("arenaTransfer: %w", transferErr)
	}
	return nil
}

func (e *arenaHitStatus) fieldMedicTransferPlan(sourceObjectID uint32) zoneability.AreaPlan {
	definition := sim.AbilityDefinition{
		Name: fieldMedicArenaDebuffSource(e.modifierID), RootModifierID: e.modifierID,
		StatusKind: e.kind, StatusDuration: e.baseDuration,
		StatusMovementScale: e.movementScale, StatusAttackScale: e.attackScale,
	}
	if e.kind == arenaVoodooCurse {
		definition.StatusKind = sim.AbilityStatusKindCurse
		definition.Duration = e.baseDuration
		definition.StatusDamageBuff = e.damageBuff
		definition.StatusPhysicalIncrease = e.physicalIncrease
		definition.StatusEnergyIncrease = e.energyIncrease
	}
	// The ordinary Arena owner admits a fresh instance with the original
	// initiator's snapshot bonus and the new recipient's defenses.
	return zoneability.AreaPlan{SourceObjectID: sourceObjectID, StatusRank: e.rank,
		InitiatorDebuffDurationIncrease: &e.durationIncrease, Definition: definition}
}

type arenaFieldMedicHero struct {
	key      string
	objectID uint32
}

func compareArenaFieldMedicHeroes(first, second arenaFieldMedicHero) int {
	return cmp.Compare(first.objectID, second.objectID)
}

func compareArenaFieldMedicStatuses(first, second *arenaHitStatus) int {
	return cmp.Compare(first.instanceID, second.instanceID)
}

func (e *fieldMedicActiveSchedule) queueArenaTransferEffect(gameID, objectID uint32, asset string) error {
	packet, err := fieldMedicEffectPacket(asset, objectID)
	if err != nil {
		return fmt.Errorf("arenaTransferEffect: %w", err)
	}
	e.runtime.registry.queueArenaForcePulsePacketsLocked(gameID, [][]byte{packet})
	return nil
}
