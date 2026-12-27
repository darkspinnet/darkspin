package gameplay

import (
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
	companionraknet "github.com/darkspinnet/darkspin/server/zone/companion/raknet103"
	zonecontent "github.com/darkspinnet/darkspin/server/zone/content"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
	geometryraknet "github.com/darkspinnet/darkspin/server/zone/geometry/raknet103"
	zonenavigation "github.com/darkspinnet/darkspin/server/zone/navigation"
)

const plasmaSentinelPetDuration = 30 * time.Second
const plasmaSentinelMaximumPetCount = 2
const plasmaSentinelFallbackHitPoint = float32(50)
const plasmaSentinelFallbackFootprint = float32(0.75)

type plasmaSentinelPetRun struct {
	fireThornsDamage   float32
	fireThornsSlot     uint8
	objectID           uint32
	modifierInstanceID uint32
	recallReadyAt      time.Time
	cancel             func()
	cancelEntrance     func()
}

type plasmaSentinelActiveRun struct {
	previous       *plasmaSentinelActiveRun
	runtime        campaignAbilityCommandRuntime
	packet         raknet.Packet
	arenaWorld     *arenaAbilityWorld
	arenaGameID    uint32
	startedAt      time.Time
	sessionKey     string
	generation     uint64
	ownerObjectID  uint32
	orientation    raknet.Quaternion
	pets           [plasmaSentinelMaximumPetCount]plasmaSentinelPetRun
	effectSlot     uint8
	triggerCount   uint32
	isShieldActive bool
	cancel         raknet.CancelSchedule
}

type plasmaSentinelPetExpiryStep struct {
	run      *plasmaSentinelActiveRun
	zone     *zone.Zone
	objectID uint32
}

func (e plasmaSentinelPetExpiryStep) execute() {
	packets, err := e.run.expirePet(e.objectID)
	if err != nil {
		e.run.runtime.logger.Printf(
			"RakNet Pain Hound expiry failed object=%d: %v", e.objectID, err,
		)
		return
	}
	if len(packets) == 0 {
		return
	}
	if e.run.arenaWorld != nil {
		e.run.runtime.registry.mutex.Lock()
		e.run.runtime.registry.queueArenaForcePulsePacketsLocked(e.run.arenaGameID, packets)
		e.run.runtime.registry.mutex.Unlock()
		return
	}
	e.run.runtime.registry.mutex.Lock()
	defer e.run.runtime.registry.mutex.Unlock()
	for sessionKey, peerSession := range e.run.runtime.registry.sessions {
		if peerSession.zone != e.zone || peerSession.isZoneTerminal() {
			continue
		}
		peerSession.queueCampaignPackets(packets)
		e.run.runtime.registry.sessions[sessionKey] = peerSession
	}
}

func (e *plasmaSentinelActiveRun) hasPets() bool {
	for _, pet := range e.pets {
		if pet.objectID != 0 {
			return true
		}
	}
	return false
}

func (e *plasmaSentinelActiveRun) hasPet(objectID uint32) bool {
	_, isFound := e.petIndex(objectID)
	return isFound
}

func (e *plasmaSentinelActiveRun) petIndex(objectID uint32) (int, bool) {
	if objectID == 0 {
		return 0, false
	}
	for index, pet := range e.pets {
		if pet.objectID == objectID {
			return index, true
		}
	}
	return 0, false
}

// Build 103 chunks 67 and 307 give each cast its own summon count.
// Older pets retain their own timers, recall state and owner modifiers.
func (e *plasmaSentinelActiveRun) petObjectIDs() []uint32 {
	objectIDs := make([]uint32, 0, plasmaSentinelMaximumPetCount)
	for run := e; run != nil; run = run.previous {
		for _, pet := range run.pets {
			if pet.objectID != 0 {
				objectIDs = append(objectIDs, pet.objectID)
			}
		}
	}
	return objectIDs
}

func (e *plasmaSentinelActiveRun) petCast(objectID uint32) *plasmaSentinelActiveRun {
	for run := e; run != nil; run = run.previous {
		if run.hasPet(objectID) {
			return run
		}
	}
	return nil
}

func (e *gameplayPeerSession) removePlasmaCast(cast *plasmaSentinelActiveRun) {
	for link := &e.plasmaSentinelActive; *link != nil; link = &(*link).previous {
		if *link == cast {
			*link = cast.previous
			cast.previous = nil
			return
		}
	}
}

func (e *plasmaSentinelActiveRun) isCurrent(
	peerSession gameplayPeerSession, isFound bool,
) bool {
	if e == nil || !isFound || peerSession.generation != e.generation {
		return false
	}
	for run := peerSession.plasmaSentinelActive; run != nil; run = run.previous {
		if run == e {
			return true
		}
	}
	return false
}

func (e *plasmaSentinelActiveRun) expire() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !e.isCurrent(peerSession, isFound) {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	if !e.isShieldActive {
		e.cancel = nil
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	e.isShieldActive = false
	if !e.hasPets() {
		peerSession.removePlasmaCast(e)
	}
	e.cancel = nil
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	e.runtime.effectPool.Release(e.ownerObjectID, e.effectSlot)
	packet, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
		Slot: e.effectSlot + 1, IsRemovalRequested: true, IsHardStop: true,
		ObjectID: e.ownerObjectID,
	})
	if err != nil {
		return nil, fmt.Errorf("plasmaSentinelActiveEffectDelete: %w", err)
	}
	return [][]byte{packet}, nil
}

func (e *plasmaSentinelActiveRun) expirePet(objectID uint32) ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	petIndex, isPetFound := e.petIndex(objectID)
	if e.arenaWorld != nil {
		if !isFound || peerSession.generation != e.generation || !isPetFound ||
			peerSession.binding.Mode != game.ModeArena || peerSession.binding.GameID != e.arenaGameID {
			e.runtime.registry.mutex.Unlock()
			return nil, nil
		}
		pet := e.arenaWorld.combatPets[objectID]
		var packets [][]byte
		if pet != nil && pet.plasmaOwner == e {
			_, deadActor, deathErr := e.arenaWorld.companion.SetHitPoint(objectID, 0)
			if deathErr == nil {
				timestamp := e.packet.SourceTime + uint64(max(time.Duration(0), e.runtime.now().Sub(e.startedAt))/time.Millisecond)
				packets, deathErr = pet.beginDeathLocked(deadActor, timestamp)
			}
			if deathErr != nil {
				if e.runtime.logger != nil {
					e.runtime.logger.Printf("Arena Pain Hound expiry death fallback object=%d: %v", objectID, deathErr)
				}
				pet.retireLocked()
			}
		}
		e.pets[petIndex] = plasmaSentinelPetRun{}
		peerSession = e.runtime.registry.sessions[e.sessionKey]
		if !e.isShieldActive && !e.hasPets() {
			peerSession.removePlasmaCast(e)
		}
		e.runtime.registry.sessions[e.sessionKey] = peerSession
		e.runtime.registry.mutex.Unlock()
		return packets, nil
	}
	if !isFound || peerSession.generation != e.generation || !isPetFound ||
		peerSession.zone == nil ||
		peerSession.zone.Companion() == nil {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	pet := e.pets[petIndex]
	packets, err := e.retirePetLocked(&peerSession, pet)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("petExpiry: %w", err)
	}
	e.pets[petIndex] = plasmaSentinelPetRun{}
	if !e.isShieldActive && !e.hasPets() {
		peerSession.removePlasmaCast(e)
	}
	delete(peerSession.sagePassiveActivations, objectID)
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	return packets, nil
}

// The installed pet modifier kills its living summon when it expires or its
// owner deactivates it. Reuse the ordinary death callback instead of deleting
// the object before its 1.9-second death animation can play.
func (e *plasmaSentinelActiveRun) retirePetLocked(peerSession *gameplayPeerSession, pet plasmaSentinelPetRun) ([][]byte, error) {
	if pet.cancelEntrance != nil {
		pet.cancelEntrance()
	}
	if e.arenaWorld != nil {
		actor := e.arenaWorld.combatPets[pet.objectID]
		if actor == nil || actor.plasmaOwner != e {
			return nil, nil
		}
		_, deadActor, deathErr := e.arenaWorld.companion.SetHitPoint(pet.objectID, 0)
		if deathErr == nil {
			timestamp := e.packet.SourceTime + uint64(max(time.Duration(0), e.runtime.now().Sub(e.startedAt))/time.Millisecond)
			packets, animateErr := actor.beginDeathLocked(deadActor, timestamp)
			if animateErr == nil {
				return packets, nil
			}
			deathErr = animateErr
		}
		if e.runtime.logger != nil {
			e.runtime.logger.Printf("Arena Pain Hound retirement death fallback object=%d: %v", pet.objectID, deathErr)
		}
		packets := make([][]byte, 0, 2)
		if len(actor.modifierPacket) != 0 {
			packets = append(packets, actor.modifierPacket)
		}
		packets = append(packets, actor.deletePacket)
		actor.isPublished = false
		actor.retireLocked()
		return packets, nil
	}
	packets, err := pet.stopFireThorns(e.runtime.effectPool)
	if err != nil {
		return nil, fmt.Errorf("petThornsStop: %w", err)
	}
	modifierPacket, err := effectraknet.ModifierDelete(e.ownerObjectID, pet.modifierInstanceID)
	if err != nil {
		return nil, fmt.Errorf("petModifier: %w", err)
	}
	packets = append(packets, modifierPacket)
	err = e.runtime.modifierPool.Release(pet.modifierInstanceID)
	if err != nil {
		// A previously released owner modifier must not strand its summon.
		e.runtime.logger.Printf("RakNet Pain Hound modifier release object=%d: %v", pet.objectID, err)
	}
	if peerSession.zone != nil && peerSession.zone.Companion() != nil {
		peerSession.cancelPetPlasmaBurn(pet.objectID)
		actor, isFound := peerSession.zone.Companion().Snapshot(pet.objectID)
		if !isFound || actor.Noun != util.HashID("PlasmaSentinelPet.Noun") || actor.OwnerObjectID != e.ownerObjectID {
			return packets, nil
		}
		if peerSession.zone.IsActive() && !e.runtime.registry.isClosed {
			if actor.HitPoint > 0 {
				previousActor, deadActor, deathErr := peerSession.zone.Companion().SetHitPoint(pet.objectID, 0)
				if deathErr != nil {
					return nil, fmt.Errorf("petKill: %w", deathErr)
				}
				if previousActor.ObjectID != actor.ObjectID || deadActor.HitPoint != 0 {
					return nil, fmt.Errorf("petKill: unexpected companion identity")
				}
				actor = deadActor
			}
			timestamp := e.packet.SourceTime + uint64(max(time.Duration(0), e.runtime.now().Sub(e.startedAt))/time.Millisecond)
			isHandled, deathErr := e.runtime.npc.scheduleCompanionDeathLocked(peerSession, actor, timestamp)
			if deathErr != nil {
				e.runtime.logger.Printf("RakNet Pain Hound death fallback object=%d: %v", pet.objectID, deathErr)
			}
			if isHandled {
				return packets, nil
			}
		}
		peerSession.zone.Companion().Remove(pet.objectID)
	}
	deletePacket, err := companionraknet.Defeat(pet.objectID)
	if err != nil {
		return nil, fmt.Errorf("petDelete: %w", err)
	}
	return append(packets, deletePacket), nil
}

func (e *gameplayPeerSession) stopPlasmaSentinelActive() ([][]byte, error) {
	if e == nil || e.plasmaSentinelActive == nil {
		return nil, nil
	}
	var removals [][]byte
	for e.plasmaSentinelActive != nil {
		run := e.plasmaSentinelActive
		e.removePlasmaCast(run)
		packets, err := e.stopPlasmaCast(run)
		if err != nil {
			return removals, fmt.Errorf("plasmaStop: %w", err)
		}
		removals = append(removals, packets...)
	}
	return removals, nil
}

func (e *gameplayPeerSession) stopPlasmaCast(run *plasmaSentinelActiveRun) ([][]byte, error) {
	if run.cancel != nil {
		run.cancel()
		run.cancel = nil
	}
	packets := make([][]byte, 0, 5)
	if run.isShieldActive {
		run.isShieldActive = false
		run.runtime.effectPool.Release(run.ownerObjectID, run.effectSlot)
		effectPacket, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
			Slot: run.effectSlot + 1, IsRemovalRequested: true, IsHardStop: true,
			ObjectID: run.ownerObjectID,
		})
		if err != nil {
			return nil, fmt.Errorf("plasmaSentinelStopEffect: %w", err)
		}
		packets = append(packets, effectPacket)
	}
	for index, pet := range run.pets {
		if pet.objectID == 0 {
			continue
		}
		if pet.cancel != nil {
			pet.cancel()
		}
		petPackets, err := run.retirePetLocked(e, pet)
		if err != nil {
			return nil, fmt.Errorf("plasmaSentinelStopPet[%d]: %w", index, err)
		}
		delete(e.sagePassiveActivations, pet.objectID)
		packets = append(packets, petPackets...)
		run.pets[index] = plasmaSentinelPetRun{}
	}
	return packets, nil
}

func (r campaignAbilityCommandRuntime) handlePlasmaSentinelActive(
	req campaignCharacterAbilityRequest,
	peerSession gameplayPeerSession,
	creature game.GameplayCreature,
	ability zonecontent.HeroAbility,
	sessionKey string,
	abilityStartTime time.Time,
) ([][]byte, error) {
	definition := ability.Definition
	if ability.ID == 0 || definition.Name != "PlasmaSentinelActive" ||
		definition.Kind != sim.AbilityKindReactiveSummon || definition.Duration <= 0 {
		r.registry.mutex.Unlock()
		return req.reject("plasma sentinel definition unavailable")
	}
	if peerSession.plasmaSentinelActive != nil && peerSession.plasmaSentinelActive.isShieldActive {
		r.registry.mutex.Unlock()
		return req.reject("plasma sentinel active already running")
	}
	var arenaWorld *arenaAbilityWorld
	if peerSession.binding.Mode == game.ModeArena {
		world, worldErr := r.registry.arenaAbilityWorldLocked(peerSession.binding.GameID)
		if worldErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("plasmaArenaWorld: %w", worldErr)
		}
		arenaWorld = world
	}
	projected, err := zoneability.ProjectTiming(creature, definition)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("plasmaTiming: %w", err)
	}
	definition = projected
	manaCost, err := game.ResolveAbilityManaCost(definition.ManaCost, creature.DamageProfile.PrimaryAttribute, definition.ManaCoefficient, peerSession.isOverdriveActiveAt(abilityStartTime))
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("plasmaMana: %w", err)
	}
	previousManaPoint := peerSession.deployedManaPoint()
	if previousManaPoint < manaCost {
		r.registry.mutex.Unlock()
		return req.reject("power unavailable")
	}
	cooldownPacket, err := raknet.MarshalApplication(raknet.CooldownUpdateMessage{
		ObjectID: req.command.Common.ObjectID, AbilityKey: uint64(ability.ID),
		DurationMilliseconds: definition.Cooldown.Milliseconds(), SourceStartMilliseconds: int64(req.packet.SourceTime),
	})
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("plasmaCooldown: %w", err)
	}
	manaPacket, err := abilityraknet.Mana(req.command.Common.ObjectID, previousManaPoint-manaCost)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("plasmaManaPacket: %w", err)
	}
	effectSlot, isEffectAllocated := r.effectPool.Allocate(req.command.Common.ObjectID)
	if !isEffectAllocated {
		r.registry.mutex.Unlock()
		return req.reject("plasma sentinel effect unavailable")
	}
	ackPacket, err := abilityraknet.Acknowledge(abilityraknet.AcknowledgeRequest{
		SyncStamp: req.command.Common.Unknown[0], ResponseType: raknet.ActionResponseAccepted,
		ObjectID: ability.ID, AbilityIndex: req.command.Ability.Index,
		SourceStartMilliseconds:  req.packet.SourceTime,
		SourceCommitMilliseconds: req.packet.SourceTime,
		SourceEndMilliseconds:    req.packet.SourceTime + uint64(definition.Cooldown/time.Millisecond),
	})
	if err != nil {
		r.effectPool.Release(req.command.Common.ObjectID, effectSlot)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("plasmaSentinelActiveAck: %w", err)
	}
	releasePacket, err := abilityraknet.ReleaseResponse(
		req.command.Common.Unknown[0], ability.ID, req.command.Ability.Index,
		req.packet.SourceTime, 0, 0,
	)
	if err != nil {
		r.effectPool.Release(req.command.Common.ObjectID, effectSlot)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("plasmaSentinelActiveRelease: %w", err)
	}
	effectPacket, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
		Slot: effectSlot + 1, IsForceAttached: true,
		Asset:    util.HashID(definition.ActivationEffectName),
		ObjectID: req.command.Common.ObjectID,
	})
	if err != nil {
		r.effectPool.Release(req.command.Common.ObjectID, effectSlot)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("plasmaSentinelActiveEffect: %w", err)
	}
	cooldownReservation, isCooldownReserved := peerSession.abilityCooldownSession().Reserve(zoneability.HeroAbilityCooldown(ability.ID), abilityStartTime, definition.Cooldown)
	if !isCooldownReserved {
		r.effectPool.Release(req.command.Common.ObjectID, effectSlot)
		r.registry.mutex.Unlock()
		return req.reject("plasma sentinel cooldown unavailable")
	}
	err = peerSession.setDeployedManaPoints(previousManaPoint - manaCost)
	if err != nil {
		peerSession.abilityCooldownSession().Rollback(cooldownReservation)
		r.effectPool.Release(req.command.Common.ObjectID, effectSlot)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("plasmaPayment: %w", err)
	}
	run := &plasmaSentinelActiveRun{
		runtime: r, packet: req.packet, arenaWorld: arenaWorld, arenaGameID: peerSession.binding.GameID, startedAt: abilityStartTime, sessionKey: sessionKey,
		generation: peerSession.generation, ownerObjectID: req.command.Common.ObjectID,
		orientation: req.command.Common.Orientation, effectSlot: effectSlot,
		isShieldActive: true,
	}
	run.previous = peerSession.plasmaSentinelActive
	peerSession.plasmaSentinelActive = run
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()
	cancel, err := req.packet.ScheduleProducers([]raknet.ScheduledPacketProducer{{
		Delay: definition.Duration, Produce: run.expire,
	}})
	if err != nil {
		r.effectPool.Release(req.command.Common.ObjectID, effectSlot)
		r.registry.mutex.Lock()
		latest, isFound := r.registry.sessions[sessionKey]
		if run.isCurrent(latest, isFound) {
			latest.removePlasmaCast(run)
			latest.abilityCooldownSession().Rollback(cooldownReservation)
			manaErr := latest.setDeployedManaPoints(previousManaPoint)
			if manaErr != nil {
				r.logger.Printf("Pain Hounds payment rollback failed: %v", manaErr)
			}
			r.registry.sessions[sessionKey] = latest
		}
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("plasmaSentinelActiveSchedule: %w", err)
	}
	run.cancel = cancel
	return [][]byte{ackPacket, cooldownPacket, manaPacket, effectPacket, releasePacket}, nil
}

func (r campaignNPCActionRuntime) triggerPlasmaSentinelActive(
	peerSession *gameplayPeerSession, timestamp uint64,
) ([][]byte, error) {
	if peerSession != nil && peerSession.binding.Mode == game.ModeArena &&
		peerSession.plasmaSentinelActive != nil && peerSession.plasmaSentinelActive.arenaWorld != nil {
		packets, err := r.triggerArenaPlasmaSentinelActive(peerSession, timestamp)
		if err != nil {
			return nil, fmt.Errorf("plasmaArenaTrigger: %w", err)
		}
		return packets, nil
	}
	if peerSession == nil || peerSession.plasmaSentinelActive == nil ||
		peerSession.deployedObjectID == 0 || peerSession.zone == nil ||
		peerSession.zone.Companion() == nil {
		return nil, nil
	}
	run := peerSession.plasmaSentinelActive
	if !run.isShieldActive || run.triggerCount >= plasmaSentinelMaximumPetCount {
		return nil, nil
	}
	petIndex := int(run.triggerCount)
	rockPacket, err := raknet.MarshalApplication(raknet.ServerEventMessage{
		Asset:    util.HashID("plasmasentinel_got_hit_rocks.ServerEventDef"),
		ObjectID: run.ownerObjectID,
	})
	if err != nil {
		return nil, fmt.Errorf("plasmaSentinelRockEffect: %w", err)
	}
	var removePacket []byte
	if petIndex == plasmaSentinelMaximumPetCount-1 {
		removePacket, err = raknet.MarshalApplication(raknet.AttachedEffectMessage{
			Slot: run.effectSlot + 1, IsRemovalRequested: true, IsHardStop: true,
			ObjectID: run.ownerObjectID,
		})
		if err != nil {
			return nil, fmt.Errorf("plasmaSentinelShieldRemove: %w", err)
		}
	}
	petPackets, err := r.spawnPlasmaSentinelPet(
		peerSession, run, timestamp, petIndex,
	)
	if err != nil {
		return nil, fmt.Errorf("plasmaSentinelPetSpawn[%d]: %w", petIndex, err)
	}
	run.triggerCount++
	packets := append([][]byte{rockPacket}, petPackets...)
	if run.triggerCount < plasmaSentinelMaximumPetCount {
		return packets, nil
	}
	run.isShieldActive = false
	if run.cancel != nil {
		run.cancel()
		run.cancel = nil
	}
	run.runtime.effectPool.Release(run.ownerObjectID, run.effectSlot)
	return append(packets, removePacket), nil
}

func (r campaignNPCActionRuntime) spawnPlasmaSentinelPet(
	peerSession *gameplayPeerSession,
	run *plasmaSentinelActiveRun,
	timestamp uint64,
	petIndex int,
) ([][]byte, error) {
	if petIndex < 0 || petIndex >= len(run.pets) || run.pets[petIndex].objectID != 0 {
		return nil, fmt.Errorf("petIndex: %d", petIndex)
	}
	if r.timer == nil {
		return nil, fmt.Errorf("plasmaSentinelPetTimer: unavailable")
	}
	if peerSession.deployedCreatureIndex >= uint32(len(peerSession.binding.Creatures)) {
		return nil, fmt.Errorf("hound owner unavailable")
	}
	// Build 103 chunk 95 snapshots the pet's stats without the melee template's PetDamage multiplier.
	thorns, err := resolveHoundDamage(peerSession.binding.Creatures[peerSession.deployedCreatureIndex],
		game.AbilityDamage{Minimum: 6, Maximum: 6, Coefficient: 0.04})
	if err != nil {
		return nil, fmt.Errorf("houndThorns: %w", err)
	}
	objectID, err := peerSession.reserveCampaignObjectID()
	if err != nil {
		return nil, fmt.Errorf("plasmaSentinelPetObjectID: %w", err)
	}
	instanceID, err := r.modifierPool.Allocate()
	if err != nil {
		return nil, fmt.Errorf("plasmaSentinelPetModifier: %w", err)
	}
	hitPoint := r.program.NonPlayerHitPoint[util.HashID("PlasmaSentinelPet")]
	if hitPoint <= 0 {
		hitPoint = plasmaSentinelFallbackHitPoint
	}
	mirror := peerSession.mirroredCompanionAttributes(r.program, util.HashID("PlasmaSentinelPet.Noun"), hitPoint)
	hitPoint = mirror.MaximumHitPoint
	footprint, footprintErr := r.program.FootprintRadius("PlasmaSentinelPet.Noun")
	if footprintErr != nil || footprint <= 0 {
		footprint = plasmaSentinelFallbackFootprint
	}
	position, err := r.plasmaSentinelSpawnPosition(*peerSession, run.orientation, footprint,
		peerSession.zone.Navigation())
	if err != nil {
		_ = r.modifierPool.Release(instanceID)
		return nil, fmt.Errorf("plasmaSentinelPetPosition: %w", err)
	}
	err = peerSession.zone.Companion().Put(zonecompanion.Actor{
		UserID: peerSession.binding.UserID, PeerGeneration: peerSession.generation,
		ObjectID: objectID, OwnerObjectID: run.ownerObjectID,
		Noun:     util.HashID("PlasmaSentinelPet.Noun"),
		Position: position, FootprintRadius: footprint,
		AggroRadius: r.program.NonPlayerAggroRanges[util.HashID("PlasmaSentinelPet.Noun")],
		HitPoint:    hitPoint, MaximumHitPoint: hitPoint,
		MirroredAttributes: mirror,
		MovementSpeedBuff:  mirror.MovementSpeedBuff,
		IsTargetable:       true, IsCombatant: true,
		IsAbilityControlled: true, AbilityAnimation: plasmaPetSpawnAnimation,
		EntrancePhase: zonecompanion.EntranceHidden,
	})
	if err != nil {
		_ = r.modifierPool.Release(instanceID)
		return nil, fmt.Errorf("plasmaSentinelPetPut: %w", err)
	}
	run.pets[petIndex] = plasmaSentinelPetRun{
		objectID: objectID, modifierInstanceID: instanceID, fireThornsDamage: thorns.Minimum,
	}
	if peerSession.sagePassiveActivations == nil {
		peerSession.sagePassiveActivations = make(map[uint32]summonCompanionActivation)
	}
	peerSession.sagePassiveActivations[objectID] = summonCompanionActivation{
		Position: raknet.Vector3{X: position.X, Y: position.Y, Z: position.Z},
	}
	modifierPacket, err := effectraknet.ModifierCreate(effectraknet.ModifierCreateRequest{
		SourceObjectID: run.ownerObjectID, TargetObjectID: run.ownerObjectID,
		ModifierID: 0x95dcd059, InstanceID: instanceID,
		Duration: plasmaSentinelPetDuration, Timestamp: timestamp,
	})
	if err != nil {
		rollbackPlasmaSentinelPet(peerSession, run, objectID)
		return nil, fmt.Errorf("plasmaSentinelPetModifierCreate: %w", err)
	}
	createPackets, err := companionraknet.Create(raknet.ObjectCreateMessage{
		ObjectID: objectID, Noun: util.HashID("PlasmaSentinelPet.Noun"),
		PositionX: position.X, PositionY: position.Y, PositionZ: position.Z,
		Scale: 1, Team: 1, OwnerID: run.ownerObjectID, IsCollisionEnabled: true, IsInitiallyHidden: true,
	})
	if err != nil {
		rollbackPlasmaSentinelPet(peerSession, run, objectID)
		return nil, fmt.Errorf("plasmaSentinelPetCreate: %w", err)
	}
	attributePacket, err := raknet.MarshalApplication(raknet.AttributeDataUpdateMessage{
		ObjectID: objectID,
		Value: companionraknet.AttributesWithMirror(map[uint8]float32{
			4:                         hitPoint,
			11:                        zonecompanion.CompatibilityMovementSpeed,
			12:                        zonecompanion.CompatibilityMovementSpeed,
			enemyImmobilizedAttribute: 1,
			48:                        0,
		}, mirror),
	})
	if err != nil {
		rollbackPlasmaSentinelPet(peerSession, run, objectID)
		return nil, fmt.Errorf("plasmaSentinelPetAttribute: %w", err)
	}
	healthPacket, err := raknet.MarshalApplication(raknet.CombatantDataUpdateMessage{
		ObjectID: objectID, HitPoints: hitPoint,
	})
	if err != nil {
		rollbackPlasmaSentinelPet(peerSession, run, objectID)
		return nil, fmt.Errorf("plasmaSentinelPetHealth: %w", err)
	}
	breakoffPacket, err := plasmaPetBreakoff(run.ownerObjectID, objectID)
	if err != nil {
		rollbackPlasmaSentinelPet(peerSession, run, objectID)
		return nil, fmt.Errorf("plasmaSentinelPetBreakoff: %w", err)
	}
	var auraPacket []byte
	slot, isAllocated := run.runtime.effectPool.Allocate(objectID)
	if isAllocated {
		run.pets[petIndex].fireThornsSlot = slot + 1
		auraPacket, err = raknet.MarshalApplication(raknet.AttachedEffectMessage{
			Slot: slot + 1, IsForceAttached: true, ObjectID: objectID,
			Asset: util.HashID("FireThornsStatus.ServerEventDef"),
		})
		if err != nil {
			rollbackPlasmaSentinelPet(peerSession, run, objectID)
			return nil, fmt.Errorf("houndAura: %w", err)
		}
	}
	expiry := plasmaSentinelPetExpiryStep{
		run: run, zone: peerSession.zone, objectID: objectID,
	}
	cancel, err := r.timer.Schedule(plasmaSentinelPetDuration, expiry.execute)
	if err != nil {
		rollbackPlasmaSentinelPet(peerSession, run, objectID)
		return nil, fmt.Errorf("plasmaSentinelPetSchedule: %w", err)
	}
	if cancel == nil {
		rollbackPlasmaSentinelPet(peerSession, run, objectID)
		return nil, fmt.Errorf("plasmaSentinelPetSchedule: missing cancellation")
	}
	run.pets[petIndex].cancel = cancel
	packets := append([][]byte{modifierPacket}, createPackets...)
	packets = append(packets, attributePacket, healthPacket, breakoffPacket)
	if len(auraPacket) != 0 {
		packets = append(packets, auraPacket)
	}
	birth := plasmaPetBirthStep{
		run: run, identity: gameplayProducerIdentityFromSession(run.sessionKey, *peerSession, true),
		packet: run.packet.Autonomous(), objectID: objectID, timestamp: timestamp, packets: packets,
	}
	err = birth.schedule()
	if err != nil {
		cancel()
		rollbackPlasmaSentinelPet(peerSession, run, objectID)
		return nil, fmt.Errorf("plasmaSentinelBirth: %w", err)
	}
	// The birth producer owns these packets and seeds combat after commit.
	return nil, nil
}

func rollbackPlasmaSentinelPet(
	peerSession *gameplayPeerSession, run *plasmaSentinelActiveRun, objectID uint32,
) {
	if peerSession == nil || run == nil || objectID == 0 {
		return
	}
	petIndex, isFound := run.petIndex(objectID)
	if !isFound {
		return
	}
	pet := run.pets[petIndex]
	if peerSession.zone != nil && peerSession.zone.Companion() != nil {
		peerSession.cancelPetPlasmaBurn(objectID)
		peerSession.zone.Companion().Remove(objectID)
	}
	delete(peerSession.sagePassiveActivations, objectID)
	if pet.fireThornsSlot != 0 {
		run.runtime.effectPool.Release(objectID, pet.fireThornsSlot-1)
	}
	_ = run.runtime.modifierPool.Release(pet.modifierInstanceID)
	run.pets[petIndex] = plasmaSentinelPetRun{}
}

func (r campaignNPCActionRuntime) plasmaSentinelSpawnPosition(
	peerSession gameplayPeerSession, orientation raknet.Quaternion,
	footprint float32, mesh *navigation.Mesh,
) (game.Vec3, error) {
	if peerSession.zone != nil && peerSession.zone.Hero() != nil {
		owner, isFound := peerSession.zone.Hero().Snapshot(peerSession.binding.UserID, peerSession.generation)
		if isFound && owner.ObjectID == peerSession.deployedObjectID {
			orientation = raknet.Quaternion(owner.Orientation)
		}
	}
	facing, err := geometryraknet.Forward(orientation)
	if err != nil {
		return game.Vec3{}, fmt.Errorf("plasmaSentinelFacing: %w", err)
	}
	center := game.Vec3(peerSession.playerPosition)
	if peerSession.playerMotion != nil {
		position, err := peerSession.playerMotion.SamplePosition(r.now())
		if err != nil {
			return game.Vec3{}, fmt.Errorf("plasmaSentinelOwner: %w", err)
		}
		center = game.Vec3(position)
	}
	random, err := r.registry.abilityRandomLocked(peerSession)
	if err != nil {
		return game.Vec3{}, fmt.Errorf("plasmaSentinelRandom: %w", err)
	}
	// Chunk 307 rotates the current right direction by random() times 3.14.
	angle := math.Atan2(float64(-facing.X), float64(facing.Y)) + random.Float64()*3.14
	desired := center.Add(game.Vec3{
		X: float32(math.Cos(angle)) * 5,
		Y: float32(math.Sin(angle)) * 5,
	})
	position, isProjected, err := zonenavigation.DirectMovementDestination(
		mesh, center, desired, footprint,
	)
	if err != nil {
		return game.Vec3{}, fmt.Errorf("plasmaSentinelProjection: %w", err)
	}
	if isProjected {
		return position, nil
	}
	return desired, nil
}

func (r campaignDamageRuntime) startPlasmaSentinelPetAttack(
	packet raknet.Packet, sessionKey string, generation uint64, sourceTime uint64,
) ([][]byte, error) {
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		peerSession.plasmaSentinelActive != nil &&
		peerSession.zone != nil && peerSession.zone.Companion() != nil &&
		peerSession.zone.NPCs() != nil
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	objectIDs := peerSession.plasmaSentinelActive.petObjectIDs()
	r.registry.mutex.Unlock()
	packets := make([][]byte, 0, len(objectIDs))
	for _, objectID := range objectIDs {
		petPackets, err := r.startPlasmaSentinelPetActorAttack(
			packet, sessionKey, generation, sourceTime, objectID,
		)
		if err != nil {
			return nil, fmt.Errorf("plasmaSentinelPetAttack[%d]: %w", objectID, err)
		}
		packets = append(packets, petPackets...)
	}
	return packets, nil
}

func (r campaignDamageRuntime) startPlasmaSentinelPetActorAttack(
	packet raknet.Packet,
	sessionKey string,
	generation uint64,
	sourceTime uint64,
	objectID uint32,
) ([][]byte, error) {
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		peerSession.plasmaSentinelActive != nil &&
		peerSession.deployedObjectID == peerSession.plasmaSentinelActive.ownerObjectID &&
		peerSession.plasmaSentinelActive.petCast(objectID) != nil &&
		peerSession.zone != nil && peerSession.zone.Companion() != nil &&
		peerSession.zone.NPCs() != nil
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	actor, isActorFound := peerSession.zone.Companion().Snapshot(objectID)
	if !isActorFound || actor.AbilityAnimation == plasmaPetSpawnAnimation {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	activation, isActivationFound := peerSession.sagePassiveActivations[objectID]
	if !isActivationFound || activation.Attack != nil {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	run := peerSession.plasmaSentinelActive.petCast(objectID)
	at := r.npc.now()
	recallPackets, recallErr := run.recallCampaignPetLocked(&peerSession, plasmaPetOwnerPosition(peerSession, at), at, objectID)
	if len(recallPackets) != 0 {
		r.registry.sessions[sessionKey] = peerSession
		r.registry.queueChannelPresentationLocked(peerSession.zone, recallPackets)
	}
	if recallErr != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("plasmaRecallAdmission: %w", recallErr)
	}
	ability := r.npc.program.PlasmaSentinelPetBasic
	damageRange, err := peerSession.plasmaPetDamageRange(ability)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("plasmaSentinelPetDamage: %w", err)
	}
	ability.MinimumDamage = damageRange.Minimum
	ability.MaximumDamage = damageRange.Maximum
	targets := peerSession.zone.NPCs().PetTargets()
	plan, isPlanFound, err := r.registry.reserveCompanionAttackWithAuraLocked(
		peerSession, peerSession.zone.Companion(), objectID, targets, ability.Range,
		r.npc.now(), ability.Cooldown,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("plasmaSentinelPetReserve: %w", err)
	}
	if !isPlanFound {
		pursuit, isPursuitFound, pursuitErr :=
			peerSession.zone.Companion().ReserveActorPursuit(
				objectID, targets, ability.Range,
				actor.AcquisitionRange(),
				zonecompanion.CompatibilityMovementSpeed,
				r.npc.now(),
			)
		r.registry.mutex.Unlock()
		if pursuitErr != nil {
			return nil, fmt.Errorf("plasmaSentinelPetPursuit: %w", pursuitErr)
		}
		if !isPursuitFound {
			return nil, nil
		}
		pursuitPackets, marshalErr := companionraknet.Pursuit(pursuit)
		if marshalErr != nil {
			r.cancelCompanionPursuit(
				sessionKey, generation, pursuit.ObjectID,
				pursuit.TargetObjectID, pursuit.Position, pursuit.Revision,
			)
			return nil, fmt.Errorf("plasmaSentinelPetPursuitMarshal: %w", marshalErr)
		}
		step := campaignCompanionPursuitStep{
			runtime: r, packet: packet, sessionKey: sessionKey,
			generation: generation, sourceTime: sourceTime, plan: pursuit,
		}
		marshalErr = step.schedule()
		if marshalErr != nil {
			return nil, fmt.Errorf("plasmaSentinelPetPursuitSchedule: %w", marshalErr)
		}
		return pursuitPackets, nil
	}
	ability = applyCompanionAttackBuff(ability, plan)
	activation.Position = raknet.Vector3{
		X: plan.Position.X, Y: plan.Position.Y, Z: plan.Position.Z,
	}
	start, err := newSummonCompanionAttack(summonCompanionAttackInput{
		Ability: ability, CompanionID: plan.ObjectID, TargetID: plan.TargetObjectID,
		Companion: sim.Position(plan.Position), Target: sim.Position(plan.TargetPosition),
		TargetHitPoint: plan.TargetHitPoint, Damage: ability.MinimumDamage,
		SourceTime: sourceTime, CenterRange: plan.CenterRange, StartedAt: r.npc.now(),
	})
	if err != nil {
		peerSession.zone.Companion().ReleaseAttack(plan.ObjectID, plan.TargetObjectID)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("plasmaSentinelPetStart: %w", err)
	}
	activation.Attack = start.Run
	activation.TargetObjectID = plan.TargetObjectID
	activation.CooldownEnd = plan.CooldownEnd
	peerSession.sagePassiveActivations[plan.ObjectID] = activation
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()
	step := campaignCompanionAttackStep{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, sourceTime: sourceTime, plan: plan,
		start: start, ability: ability,
		criticalNounID:   util.HashID("PlasmaSentinelPet"),
		isPlasmaSentinel: true,
	}
	err = step.schedule()
	if err != nil {
		return nil, fmt.Errorf("plasmaSentinelPetSchedule: %w", err)
	}
	return start.Packet, nil
}
