package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

func arenaBeastDamageIncrease(statuses map[arenaHitStatusKey]*arenaHitStatus, at time.Time) float32 {
	status := statuses[arenaHitStatusKey{modifierID: util.HashID("BeastPetDebuff")}]
	if status == nil || status.isRetired {
		return 0
	}
	state := zonenpc.BeastVulnerability{StackCount: status.stackCount, ExpiresAt: status.expiresAt}
	return state.DamageIncrease(at)
}

// Build 103 chunks 885 and 285 share one stack across attackers. Only a
// successful increment refreshes the duration set by the first hit.
func (e *arenaAbilityTargets) stackBeastVulnerabilityLocked(pet *arenaCombatPetRun, objectID uint32) error {
	if e.runtime.registry.timer == nil {
		return nil
	}
	key, target, isHero := e.member(objectID)
	statuses := target.arenaHitStatuses
	var recipient game.GameplayCreature
	if isHero {
		if target.isHeroDebuffImmune(objectID) || target.deployedCreatureIndex >= uint32(len(target.binding.Creatures)) {
			return nil
		}
		recipient = target.binding.Creatures[target.deployedCreatureIndex]
	} else {
		if pet.world.combatPets[objectID] == nil && pet.world.sprites[objectID] == nil {
			return nil
		}
		statuses = pet.world.companionStatuses[objectID]
	}
	now := e.runtime.now()
	statusKey := arenaHitStatusKey{modifierID: util.HashID("BeastPetDebuff")}
	previous := statuses[statusKey]
	if previous != nil && !previous.isRetired && (!isHero || previous.matches(target)) && now.Before(previous.expiresAt) {
		limit := uint32(5)
		if previous.rank >= 3 {
			limit = 10
		}
		if previous.stackCount >= limit {
			return nil
		}
		err := previous.updateBasic(&target, e.timestamp, previous.stackCount+1)
		if err != nil {
			return fmt.Errorf("beastStack: %w", err)
		}
		if isHero {
			e.runtime.registry.sessions[key] = target
		}
		return nil
	}
	rank := uint32(1)
	if e.source.isOverdriveActiveAt(now) {
		rank = 3
	}
	duration, err := projectRecipientModifierDuration(zonenpc.BeastVulnerabilityDuration, 1<<5, recipient, 0)
	if err != nil {
		return fmt.Errorf("beastDuration: %w", err)
	}
	status, packet, err := e.prepareBasicStatusLocked(key, target, objectID, "BeastPetDebuff",
		sim.AbilityStatusKindPhysicalVulnerability, rank, 1, duration, e.timestamp)
	if err != nil {
		return fmt.Errorf("beastCreate: %w", err)
	}
	status.sourceObjectID = pet.objectID
	if !isHero {
		status.companionWorld = pet.world
		status.attachCompanionLocked([][]byte{packet})
		return nil
	}
	if previous != nil {
		previous.retire(&target)
	}
	if target.arenaHitStatuses == nil {
		target.arenaHitStatuses = make(map[arenaHitStatusKey]*arenaHitStatus)
	}
	target.arenaHitStatuses[statusKey] = status
	status.queue(&target, [][]byte{packet})
	e.runtime.registry.sessions[key] = target
	return nil
}
