package gameplay

import (
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
)

const hardenedMantleDuration = 6 * time.Second

// Modifiers/0x0A09D13C.lua publishes a reducer and force-attached hit effect
// on activation and each successful stack increment. Hits at the cap only
// reset its duration. The run owns the two presentation leases together.
type hardenedMantleRun struct {
	mutex        sync.Mutex
	registry     *gameplaySessionRegistry
	world        *zone.Zone
	arenaGameID  uint32
	modifierPool *modifierPool
	effectPool   *attachedEffectPool
	objectID     uint32
	instanceID   uint32
	effectSlot   uint8
	stackCount   uint32
	rank         uint32
	expiresAt    time.Time
	revision     uint64
	isStopped    bool
	cancel       raknet.CancelSchedule
}

type hardenedMantleExpiry struct {
	run      *hardenedMantleRun
	revision uint64
}

func (e *hardenedMantleRun) attachmentSlots() []uint8 {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	if e.isStopped {
		return nil
	}
	return []uint8{e.effectSlot}
}

func (e hardenedMantleExpiry) expire() {
	run := e.run
	registry := run.registry
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	run.mutex.Lock()
	if e.run.isStopped || e.run.revision != e.revision {
		run.mutex.Unlock()
		return
	}
	run.cancel = nil
	packets, err := run.stopLocked()
	run.mutex.Unlock()
	if err != nil && registry.logger != nil {
		registry.logger.Printf("Hardened Mantle expiry failed object=%d: %v", run.objectID, err)
	}
	if registry.isClosed {
		return
	}
	for key, member := range registry.sessions {
		if run.arenaGameID != 0 {
			if member.binding.Mode != game.ModeArena || member.binding.GameID != run.arenaGameID {
				continue
			}
			member.queuePackets(packets)
		} else {
			if member.zone != run.world || member.isZoneTerminal() {
				continue
			}
			member.queueCampaignPackets(packets)
		}
		if member.hardenedMantleRun == run {
			member.hardenedMantleRun = nil
		}
		registry.sessions[key] = member
	}
}

func (e *hardenedMantleRun) stopLocked() ([][]byte, error) {
	if e.isStopped {
		return nil, nil
	}
	e.isStopped = true
	if e.cancel != nil {
		e.cancel()
		e.cancel = nil
	}
	releaseErr := e.releaseLeases()
	deletedPacket, deleteErr := raknet.MarshalApplication(raknet.ModifierDeletedMessage{
		TargetID: e.objectID, InstanceID: e.instanceID,
	})
	removedPacket, removeErr := raknet.MarshalApplication(raknet.AttachedEffectMessage{
		Slot: e.effectSlot + 1, ObjectID: e.objectID,
		IsRemovalRequested: true, IsHardStop: true,
	})
	err := errors.Join(releaseErr, deleteErr, removeErr)
	if err != nil {
		return gameplayPeerPresentationPackets([][]byte{deletedPacket, removedPacket}), fmt.Errorf("mantleRelease: %w", err)
	}
	return [][]byte{deletedPacket, removedPacket}, nil
}

func (e *hardenedMantleRun) releaseLeases() error {
	err := e.modifierPool.Release(e.instanceID)
	if !e.effectPool.Release(e.objectID, e.effectSlot) {
		// Hero teardown can release all attachments before this run retires.
	}
	if err != nil {
		return fmt.Errorf("mantleInstance: %w", err)
	}
	return nil
}

func (e *gameplayPeerSession) stopHardenedMantle() {
	if e == nil || e.hardenedMantleRun == nil {
		return
	}
	run := e.hardenedMantleRun
	e.hardenedMantleRun = nil
	run.mutex.Lock()
	packets, err := run.stopLocked()
	run.mutex.Unlock()
	e.queuePackets(packets)
	if err != nil {
		log.Printf("Hardened Mantle cleanup object=%d: %v", run.objectID, err)
	}
}

func (e *gameplayPeerSession) presentHardenedMantle(
	registry *gameplaySessionRegistry, modifierPool *modifierPool, effectPool *attachedEffectPool,
	timestamp uint64,
) ([][]byte, error) {
	if e == nil || e.deployedCreatureIndex >= uint32(len(e.binding.Creatures)) ||
		e.passiveReductionStack[e.deployedCreatureIndex] == 0 {
		return nil, nil
	}
	if registry == nil || registry.timer == nil || modifierPool == nil || effectPool == nil {
		return nil, errors.New("mantle presentation unavailable")
	}
	packets := make([][]byte, 0, 4)
	expiresAt := e.passiveReductionExpiresAt[e.deployedCreatureIndex]
	hitTime := expiresAt.Add(-hardenedMantleDuration)
	run := e.hardenedMantleRun
	if run != nil {
		run.mutex.Lock()
		if !run.isStopped && !hitTime.Before(run.expiresAt) {
			stopPackets, err := run.stopLocked()
			packets = append(packets, stopPackets...)
			if err != nil {
				run.mutex.Unlock()
				return packets, fmt.Errorf("mantleReplace: %w", err)
			}
		}
		if run.isStopped {
			run.mutex.Unlock()
			e.hardenedMantleRun = nil
			run = nil
		}
	}
	isNew := run == nil
	if isNew {
		instanceID, err := modifierPool.Allocate()
		if err != nil {
			return packets, fmt.Errorf("mantleAllocate: %w", err)
		}
		effectSlot, isAllocated := effectPool.Allocate(e.deployedObjectID)
		if !isAllocated {
			releaseErr := modifierPool.Release(instanceID)
			return packets, fmt.Errorf("mantleSlot: %w", errors.Join(errors.New("attachment unavailable"), releaseErr))
		}
		run = &hardenedMantleRun{
			registry: registry, world: e.zone,
			modifierPool: modifierPool, effectPool: effectPool,
			objectID: e.deployedObjectID, instanceID: instanceID, effectSlot: effectSlot,
			rank: e.passiveReductionRank[e.deployedCreatureIndex],
		}
		if e.binding.Mode == game.ModeArena {
			run.arenaGameID = e.binding.GameID
		}
		run.mutex.Lock()
	}
	defer run.mutex.Unlock()
	stackCount := e.passiveReductionStack[e.deployedCreatureIndex]
	refreshPackets, err := run.refresh(timestamp, stackCount, expiresAt, isNew)
	if err != nil {
		if isNew {
			err = errors.Join(err, run.releaseLeases())
		}
		return packets, fmt.Errorf("mantleRefresh: %w", err)
	}
	e.hardenedMantleRun = run
	return append(packets, refreshPackets...), nil
}

func (e *hardenedMantleRun) refresh(timestamp uint64, stackCount uint32, expiresAt time.Time, isNew bool) ([][]byte, error) {
	var message raknet.ApplicationMessage = raknet.ModifierUpdatedMessage{
		TargetID: e.objectID, InstanceID: e.instanceID,
		StartMilliseconds: int64(timestamp), StackCount: stackCount,
	}
	if isNew {
		message = e.created(timestamp, stackCount, hardenedMantleDuration)
	}
	modifierPacket, err := raknet.MarshalApplication(message)
	if err != nil {
		return nil, fmt.Errorf("mantleModifier: %w", err)
	}
	packets := [][]byte{modifierPacket}
	if stackCount > e.stackCount {
		effectPacket, effectErr := raknet.MarshalApplication(raknet.AttachedEffectMessage{
			Slot: e.effectSlot + 1, ObjectID: e.objectID, IsForceAttached: true,
			Asset: util.HashID("plasmasentinel_passive_takedamage.ServerEventDef"),
		})
		if effectErr != nil {
			return nil, fmt.Errorf("mantleEffect: %w", effectErr)
		}
		packets = append(packets, effectPacket)
	}
	expiry := hardenedMantleExpiry{run: e, revision: e.revision + 1}
	cancel, err := e.registry.timer.Schedule(hardenedMantleDuration, expiry.expire)
	if err == nil && cancel == nil {
		err = errors.New("mantle cancellation unavailable")
	}
	if err != nil {
		if cancel != nil {
			cancel()
		}
		return nil, fmt.Errorf("mantleSchedule: %w", err)
	}
	if e.cancel != nil {
		e.cancel()
	}
	e.cancel = cancel
	e.revision = expiry.revision
	e.stackCount = stackCount
	e.expiresAt = expiresAt
	return packets, nil
}

func (e *hardenedMantleRun) created(timestamp uint64, stackCount uint32, duration time.Duration) raknet.ModifierCreatedMessage {
	return raknet.ModifierCreatedMessage{
		TargetID: e.objectID, ModifierGUID: util.HashID("PlasmaSentinelDamageReducer"),
		InstanceID: e.instanceID, DurationMilliseconds: uint32(max(1, duration.Milliseconds())),
		StartMilliseconds: timestamp, StackCount: stackCount, Rank: e.rank,
	}
}

func (e *gameplaySessionRegistry) hardenedMantleReplay(world *zone.Zone, at time.Time, timestamp uint64) ([][]byte, error) {
	e.mutex.RLock()
	defer e.mutex.RUnlock()
	var packets [][]byte
	for _, member := range e.sessions {
		run := member.hardenedMantleRun
		if member.zone != world || run == nil || run.objectID != member.deployedObjectID {
			continue
		}
		run.mutex.Lock()
		if run.isStopped || !at.Before(run.expiresAt) {
			run.mutex.Unlock()
			continue
		}
		packet, err := raknet.MarshalApplication(run.created(timestamp, run.stackCount, run.expiresAt.Sub(at)))
		run.mutex.Unlock()
		if err != nil {
			return nil, fmt.Errorf("mantleReplay: %w", err)
		}
		packets = append(packets, packet)
	}
	return packets, nil
}
