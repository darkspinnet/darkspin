package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
)

const (
	plasmaPetSpawnAnimation = "el_plasmasentinel_pet_spawn"
	plasmaPetSpawnLand      = 500 * time.Millisecond
	plasmaPetSpawnAnimate   = 800 * time.Millisecond
	plasmaPetSpawnReveal    = 900 * time.Millisecond
	plasmaPetSpawnRelease   = 1400 * time.Millisecond
)

type plasmaPetEntrance struct {
	run       *plasmaSentinelActiveRun
	packet    raknet.Packet
	objectID  uint32
	timestamp uint64
}

type plasmaPetEntranceTimers struct {
	cancels []func()
}

func (e plasmaPetEntranceTimers) cancel() {
	for _, cancel := range e.cancels {
		cancel()
	}
}

func (e plasmaPetEntrance) schedule() (func(), error) {
	timer := e.run.runtime.npc.timer
	if timer == nil {
		return nil, errors.New("Pain Hound entrance timer unavailable")
	}
	steps := []struct {
		delay time.Duration
		apply func()
	}{
		{plasmaPetSpawnLand, e.land},
		{plasmaPetSpawnAnimate, e.animate},
		{plasmaPetSpawnReveal, e.reveal},
		{plasmaPetSpawnRelease, e.release},
	}
	var timers plasmaPetEntranceTimers
	for _, step := range steps {
		cancel, err := timer.Schedule(step.delay, step.apply)
		if cancel != nil {
			timers.cancels = append(timers.cancels, cancel)
		}
		if err == nil && cancel == nil {
			err = errors.New("entrance cancellation unavailable")
		}
		if err != nil {
			timers.cancel()
			return nil, fmt.Errorf("entranceTimer[%s]: %w", step.delay, err)
		}
	}
	return timers.cancel, nil
}

func (e plasmaPetEntrance) land() {
	asset := util.HashID("plasmasentinel_pet_land.ServerEventDef")
	e.publish(zonecompanion.EntranceInactive, raknet.ServerEventContractMessage{
		Asset: &asset, ObjectID: &e.objectID,
	})
}

func (e plasmaPetEntrance) animate() {
	e.publish(zonecompanion.EntranceAnimating, raknet.SetAnimationStateMessage{
		ObjectID: e.objectID, State: util.HashID(plasmaPetSpawnAnimation), Scale: 1,
		Timestamp: e.timestamp + uint64(plasmaPetSpawnAnimate/time.Millisecond),
	})
}

func (e plasmaPetEntrance) reveal() {
	isVisible := true
	e.publish(zonecompanion.EntranceVisible, raknet.ObjectUpdateContractMessage{
		ObjectID: e.objectID, Object: raknet.ObjectReflection{IsVisible: &isVisible},
	})
}

func plasmaPetBreakoff(ownerObjectID, petObjectID uint32) ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.ChainedEffectMessage{
		Asset:    util.HashID("plasmasentinel_pet_breakoff.ServerEventDef"),
		ObjectID: ownerObjectID, SecondaryObjectID: petObjectID,
	})
	if err != nil {
		return nil, fmt.Errorf("painHoundBreakoff: %w", err)
	}
	return packet, nil
}

func (e plasmaPetEntrance) publish(phase zonecompanion.EntrancePhase, message raknet.ApplicationMessage) {
	registry := e.run.runtime.registry
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	member, companion, isCurrent := e.currentLocked()
	if !isCurrent {
		return
	}
	actor, isFound := companion.Snapshot(e.objectID)
	if !isFound || actor.HitPoint <= 0 || actor.AbilityAnimation != plasmaPetSpawnAnimation {
		return
	}
	packet, err := raknet.MarshalApplication(message)
	if err != nil {
		e.logError(err)
		return
	}
	if phase != zonecompanion.EntranceInactive && !companion.AdvanceEntrance(e.objectID, plasmaPetSpawnAnimation, phase) {
		return
	}
	e.queueLocked(member.zone, [][]byte{packet})
	if phase == zonecompanion.EntranceVisible && e.run.arenaWorld != nil {
		pet := e.run.arenaWorld.combatPets[e.objectID]
		if pet != nil {
			attachErr := pet.attachArenaFireThornsLocked(member)
			if attachErr != nil {
				e.logError(attachErr)
			}
		}
	}
}

func (e plasmaPetEntrance) logError(err error) {
	if e.run.runtime.logger != nil {
		e.run.runtime.logger.Printf("Pain Hound entrance failed object=%d: %v", e.objectID, err)
	}
}

func (e plasmaPetEntrance) currentLocked() (gameplayPeerSession, *zonecompanion.Session, bool) {
	registry := e.run.runtime.registry
	member, isFound := registry.sessions[e.run.sessionKey]
	if registry.isClosed || !e.run.isCurrent(member, isFound) || !e.run.hasPet(e.objectID) {
		return gameplayPeerSession{}, nil, false
	}
	if e.run.arenaWorld != nil {
		pet := e.run.arenaWorld.combatPets[e.objectID]
		if pet == nil || pet.plasmaOwner != e.run || !pet.isPublished {
			return gameplayPeerSession{}, nil, false
		}
		_, _, isCurrent := pet.currentLocked()
		return member, e.run.arenaWorld.companion, isCurrent
	}
	if member.zone == nil || member.isZoneTerminal() {
		return gameplayPeerSession{}, nil, false
	}
	companion := member.zone.Companion()
	return member, companion, companion != nil
}

func (e plasmaPetEntrance) queueLocked(world *zone.Zone, packets [][]byte) {
	registry := e.run.runtime.registry
	if e.run.arenaWorld != nil {
		registry.queueArenaForcePulsePacketsLocked(e.run.arenaGameID, packets)
		return
	}
	registry.queueChannelPresentationLocked(world, packets)
}

func (e plasmaPetEntrance) release() {
	registry := e.run.runtime.registry
	registry.mutex.Lock()
	member, companion, isCurrent := e.currentLocked()
	if !isCurrent {
		registry.mutex.Unlock()
		return
	}
	actor, isFound := companion.Snapshot(e.objectID)
	if !isFound || actor.HitPoint <= 0 || !companion.ReleaseRecall(e.objectID, plasmaPetSpawnAnimation) {
		registry.mutex.Unlock()
		return
	}
	packet, err := marshalEnemyImmobilizedAttribute(e.objectID, 0)
	if err != nil {
		e.logError(err)
	} else {
		e.queueLocked(member.zone, [][]byte{packet})
	}
	if e.run.arenaWorld != nil {
		pet := e.run.arenaWorld.combatPets[e.objectID]
		registry.mutex.Unlock()
		packets, err := pet.startMelee()
		if err != nil {
			e.logError(err)
		}
		if len(packets) > 0 {
			registry.mutex.Lock()
			_, _, isCurrent := pet.currentLocked()
			if isCurrent {
				e.queueLocked(member.zone, packets)
			}
			registry.mutex.Unlock()
		}
		return
	}
	index, isFound := e.run.petIndex(e.objectID)
	if isFound {
		e.run.pets[index].cancelEntrance = nil
	}
	registry.mutex.Unlock()
	step := plasmaPetBirthStep{run: e.run, packet: e.packet, objectID: e.objectID,
		timestamp: e.timestamp + uint64(plasmaPetSpawnRelease/time.Millisecond),
		identity:  registry.producerGuard.identity(e.run.sessionKey)}
	step.scheduleAttack()
}
