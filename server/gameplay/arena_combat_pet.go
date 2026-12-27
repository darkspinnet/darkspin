package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
)

type arenaCombatPetKind uint8

const (
	arenaCombatPetBeast arenaCombatPetKind = iota + 1
	arenaCombatPetPlasma
	arenaCombatPetFire
	arenaCombatPetSage
)

// One Arena match owns companion actors independently of a campaign zone.
// Ability-specific runs may retain this actor, but the object and its AI
// cannot outlive its match, owner generation, or deployed hero.
type arenaCombatPetRun struct {
	runtime            campaignAbilityCommandRuntime
	packet             raknet.Packet
	world              *arenaAbilityWorld
	sessionKey         string
	gameID             uint32
	generation         uint64
	ownerObjectID      uint32
	objectID           uint32
	kind               arenaCombatPetKind
	startedAt          time.Time
	attackAbility      sim.AbilityDefinition
	petDamage          float32
	damageBuff         float32
	deletePacket       []byte
	modifierPacket     []byte
	modifierInstanceID uint32
	teamColor          *channelEffects
	fireThorns         *channelEffects
	plasmaOwner        *plasmaSentinelActiveRun
	plasmaIndex        int
	attackCancel       raknet.CancelSchedule
	activeAttack       *abilityraknet.MeleeRun
	attackRevision     uint64
	isCharging         bool
	cycleCancel        raknet.CancelSchedule
	expireCancel       raknet.CancelSchedule
	lifetimeCancel     func()
	isPublished        bool
	isCorpseRetained   bool
}

func (e *arenaCombatPetRun) currentLocked() (gameplayPeerSession, zonecompanion.Actor, bool) {
	match := e.runtime.registry.arenaMatches[e.gameID]
	owner, isOwnerFound := e.runtime.registry.sessions[e.sessionKey]
	if e.runtime.registry.isClosed || match == nil || !match.isCombatActive ||
		match.abilityWorld != e.world || e.world.combatPets[e.objectID] != e ||
		!isOwnerFound || owner.generation != e.generation || owner.binding.Mode != game.ModeArena ||
		owner.binding.GameID != e.gameID || !owner.isArenaCombatActive ||
		owner.deployedObjectID != e.ownerObjectID ||
		(owner.deployedHitPoint() <= 0 && !(e.kind == arenaCombatPetBeast && owner.squad != nil && owner.squad.IsResurrectionPending())) {
		return gameplayPeerSession{}, zonecompanion.Actor{}, false
	}
	actor, isActorFound := e.world.companion.Snapshot(e.objectID)
	if !isActorFound || actor.HitPoint <= 0 || actor.UserID != owner.binding.UserID ||
		actor.PeerGeneration != e.generation || actor.OwnerObjectID != e.ownerObjectID {
		return gameplayPeerSession{}, zonecompanion.Actor{}, false
	}
	return owner, actor, true
}

func (e *arenaCombatPetRun) stopAttackLocked() {
	e.isCharging = false
	if e.activeAttack != nil {
		e.activeAttack.Stop()
		e.activeAttack = nil
	}
	if e.attackCancel != nil {
		e.attackCancel()
		e.attackCancel = nil
	}
	if e.cycleCancel != nil {
		e.cycleCancel()
		e.cycleCancel = nil
	}
	if e.expireCancel != nil {
		e.expireCancel()
		e.expireCancel = nil
	}
	if e.lifetimeCancel != nil {
		e.lifetimeCancel()
		e.lifetimeCancel = nil
	}
}

func (e *arenaCombatPetRun) retireLocked() {
	if e.world.combatPets[e.objectID] != e {
		return
	}
	e.world.retireCompanionStatusesLocked(e.objectID)
	delete(e.world.combatPets, e.objectID)
	e.teamColor.Retire()
	e.teamColor = nil
	e.fireThorns.Retire()
	e.fireThorns = nil
	e.stopAttackLocked()
	if e.kind == arenaCombatPetFire {
		owner := e.runtime.registry.sessions[e.sessionKey]
		if fire := owner.fireTempestActive; fire != nil && fire.petObjectID == e.objectID {
			fire.retireEnrageEffect()
			fire.stopFireballs()
			if fire.attack != nil {
				fire.attack.Stop()
				fire.attack = nil
				fire.attackTargetObjectID = 0
				fire.isAttackLaunched = false
			}
		}
	}
	if !e.isCorpseRetained {
		e.world.companion.Remove(e.objectID)
	}
	if e.plasmaOwner != nil && e.plasmaIndex >= 0 && e.plasmaIndex < len(e.plasmaOwner.pets) &&
		e.plasmaOwner.pets[e.plasmaIndex].objectID == e.objectID {
		e.plasmaOwner.pets[e.plasmaIndex] = plasmaSentinelPetRun{}
		if !e.plasmaOwner.isShieldActive && !e.plasmaOwner.hasPets() {
			owner, isOwnerFound := e.runtime.registry.sessions[e.sessionKey]
			if isOwnerFound && owner.generation == e.generation {
				owner.removePlasmaCast(e.plasmaOwner)
				e.runtime.registry.sessions[e.sessionKey] = owner
			}
		}
	}
	if e.modifierInstanceID != 0 {
		err := e.runtime.modifierPool.Release(e.modifierInstanceID)
		if err != nil && e.runtime.logger != nil {
			e.runtime.logger.Printf("Arena pet modifier release failed object=%d: %v", e.objectID, err)
		}
		e.modifierInstanceID = 0
	}
	if e.isPublished {
		packets := make([][]byte, 0, 2)
		if len(e.modifierPacket) != 0 {
			packets = append(packets, e.modifierPacket)
		}
		packets = append(packets, e.deletePacket)
		e.runtime.registry.queueArenaForcePulsePacketsLocked(e.gameID, packets)
	}
}

func (e *gameplaySessionRegistry) syncArenaPetTeamColorsLocked(gameID uint32) error {
	match := e.arenaMatches[gameID]
	if match == nil || !match.isCombatActive || match.abilityWorld == nil || match.effectPool == nil {
		return nil
	}
	for _, run := range match.abilityWorld.combatPets {
		switch run.kind {
		case arenaCombatPetBeast, arenaCombatPetPlasma, arenaCombatPetFire, arenaCombatPetSage:
		default:
			continue
		}
		owner, _, isCurrent := run.currentLocked()
		if !isCurrent || !run.isPublished {
			continue
		}
		if run.teamColor != nil {
			continue
		}
		var assetID uint32
		switch owner.binding.Team {
		case 1:
			assetID = util.HashID("team_color_blue.ServerEventDef")
		case 2:
			assetID = util.HashID("team_color_red.ServerEventDef")
		default:
			continue
		}
		effects, err := e.allocateAbilityChannelEffectsLocked(owner, match.effectPool, []uint32{run.objectID})
		if errors.Is(err, errChannelAttachmentCapacity) {
			continue
		}
		if err != nil {
			return fmt.Errorf("petTeamAllocate: %w", err)
		}
		attachment := effects.Slots()[0]
		packet, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
			Slot: attachment.slot + 1, ObjectID: run.objectID, Asset: assetID, IsForceAttached: true,
		})
		if err != nil {
			effects.Retire()
			return fmt.Errorf("petTeamCreate: %w", err)
		}
		err = e.publishChannelEffectsLocked(effects, [][]byte{packet})
		if err != nil {
			effects.Retire()
			return fmt.Errorf("petTeamPublish: %w", err)
		}
		run.teamColor = effects
	}
	return nil
}

func (e *gameplaySessionRegistry) retireArenaCombatPetsLocked(gameID uint32) {
	match := e.arenaMatches[gameID]
	if match == nil || match.abilityWorld == nil {
		return
	}
	for _, run := range match.abilityWorld.combatPets {
		run.retireLocked()
	}
	clear(match.abilityWorld.sages)
	for sourceID := range match.abilityWorld.droneGroups {
		e.retireArenaDronesLocked(match, gameID, sourceID)
	}
	for sourceID := range match.abilityWorld.sentinelMarks {
		match.abilityWorld.retireMarksLocked(sourceID)
	}
	for objectID := range match.abilityWorld.fireCharges {
		e.retireArenaFireChargeLocked(match, gameID, objectID)
	}
}

func (e *gameplaySessionRegistry) retireArenaCombatPetsForOwnerLocked(gameID uint32, objectID uint32) {
	match := e.arenaMatches[gameID]
	if match == nil || match.abilityWorld == nil {
		return
	}
	delete(match.abilityWorld.sages, objectID)
	e.retireArenaDronesLocked(match, gameID, objectID)
	match.abilityWorld.retireMarksLocked(objectID)
	e.retireArenaFireChargeLocked(match, gameID, objectID)
	for _, run := range match.abilityWorld.combatPets {
		if run.ownerObjectID == objectID {
			owner, isOwnerFound := e.sessions[run.sessionKey]
			if run.kind == arenaCombatPetBeast && isOwnerFound && owner.generation == run.generation &&
				owner.squad != nil && owner.squad.IsResurrectionPending() {
				continue
			}
			run.retireLocked()
		}
	}
}

func (e *arenaCombatPetRun) expire() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	_, _, isCurrent := e.currentLocked()
	if !isCurrent {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	e.isPublished = false
	e.retireLocked()
	e.runtime.registry.mutex.Unlock()
	packets := make([][]byte, 0, 2)
	if len(e.modifierPacket) != 0 {
		packets = append(packets, e.modifierPacket)
	}
	return append(packets, e.deletePacket), nil
}

func (e *arenaCombatPetRun) fail(cause error) {
	e.runtime.registry.mutex.Lock()
	_, _, isCurrent := e.currentLocked()
	if isCurrent {
		e.retireLocked()
	}
	e.runtime.registry.mutex.Unlock()
	if cause != nil && e.runtime.logger != nil {
		e.runtime.logger.Printf("Arena companion failed kind=%d game=%d object=%d: %v", e.kind, e.gameID, e.objectID, cause)
	}
}

func (e *arenaCombatPetRun) ensurePublished() error {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	_, _, isCurrent := e.currentLocked()
	if !isCurrent {
		return fmt.Errorf("companionPublish: actor unavailable")
	}
	e.isPublished = true
	return nil
}
