package gameplay

import (
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
)

type heroDeployShieldKey struct {
	world    *zone.Zone
	arenaID  uint32
	objectID uint32
}

type heroDeployShieldRun struct {
	registry   *gameplaySessionRegistry
	key        heroDeployShieldKey
	generation uint64
	startsAt   time.Time
	endsAt     time.Time
	timestamp  uint64
	instanceID uint32
	effectSlot uint8
}

func (e *gameplaySessionRegistry) scheduleHeroDeployShieldLocked(member gameplayPeerSession, timestamp uint64) {
	arenaID := arenaAbilityGameID(member)
	if e.timer == nil || e.deployModifierPool == nil || e.deployEffectPool == nil ||
		(member.zone == nil && arenaID == 0) ||
		!member.heroDeployBonusEndsAt.After(member.heroDeployBonusStartsAt) {
		return
	}
	run := &heroDeployShieldRun{registry: e, key: heroDeployShieldKey{world: member.zone, arenaID: arenaID, objectID: member.deployedObjectID},
		generation: member.generation, startsAt: member.heroDeployBonusStartsAt, endsAt: member.heroDeployBonusEndsAt, timestamp: timestamp}
	cancel, err := e.timer.Schedule(max(0, run.startsAt.Sub(e.now())), run.activate)
	if err == nil && cancel == nil {
		err = errors.New("missing activation cancellation")
	}
	if err != nil {
		if cancel != nil {
			cancel()
		}
		if e.logger != nil {
			e.logger.Printf("Deploy shield activation scheduling failed object=%d: %v", run.key.objectID, err)
		}
	}
}

func (e *heroDeployShieldRun) activate() {
	registry := e.registry
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	at := registry.now()
	if registry.isClosed || !at.Before(e.endsAt) {
		return
	}
	for key, member := range registry.sessions {
		if !e.isCurrentOwner(member) {
			continue
		}
		if e.publishLocked(at) {
			member = registry.sessions[key]
			member.heroDeployShield = e
			registry.sessions[key] = member
		}
		return
	}
	for _, retained := range registry.retainedSessions {
		if !e.isCurrentOwner(retained.peerSession) {
			continue
		}
		if e.publishLocked(at) {
			retained.peerSession.heroDeployShield = e
		}
		return
	}
}

func (e *heroDeployShieldRun) isCurrentOwner(member gameplayPeerSession) bool {
	return member.zone == e.key.world && arenaAbilityGameID(member) == e.key.arenaID &&
		(e.key.arenaID == 0 || member.isArenaCombatActive) && member.deployedObjectID == e.key.objectID &&
		member.generation == e.generation && member.deployedHitPoint() > 0 && !member.isZoneTerminal() &&
		member.heroInputLockedObjectID == e.key.objectID && member.heroInputLockedUntil.Equal(e.startsAt) &&
		member.heroDeployBonusStartsAt.Equal(e.startsAt) && member.heroDeployBonusEndsAt.Equal(e.endsAt)
}

func (e *heroDeployShieldRun) publishLocked(at time.Time) bool {
	err := e.startLocked(at)
	if err != nil && e.registry.logger != nil {
		e.registry.logger.Printf("Deploy shield activation failed object=%d: %v", e.key.objectID, err)
	}
	return err == nil && e.registry.heroDeployShields[e.key] == e
}

func (e *heroDeployShieldRun) startLocked(at time.Time) error {
	registry := e.registry
	previous := registry.heroDeployShields[e.key]
	if previous != nil && previous.startsAt.Equal(e.startsAt) {
		return nil
	}
	instanceID, err := registry.deployModifierPool.Allocate()
	if err != nil {
		return fmt.Errorf("deployModifier: %w", err)
	}
	e.instanceID = instanceID
	slot, isAllocated := registry.deployEffectPool.AllocateHeld(e.key.objectID)
	if !isAllocated {
		return fmt.Errorf("deployEffect: %w", errors.Join(errors.New("no attached effect slot"), registry.deployModifierPool.Release(instanceID)))
	}
	e.effectSlot = slot
	packets, err := e.packets(at, advanceHeroArrivalTimestamp(e.timestamp, e.startsAt, at))
	if err != nil {
		e.releaseAllocation()
		return fmt.Errorf("deployPackets: %w", err)
	}
	cancel, err := registry.timer.Schedule(e.endsAt.Sub(at), e.expire)
	if err == nil && cancel == nil {
		err = errors.New("missing expiry cancellation")
	}
	if err != nil {
		if cancel != nil {
			cancel()
		}
		e.releaseAllocation()
		return fmt.Errorf("deployExpiry: %w", err)
	}
	if previous != nil {
		previous.retireLocked(nil)
	}
	if registry.heroDeployShields == nil {
		registry.heroDeployShields = make(map[heroDeployShieldKey]*heroDeployShieldRun)
	}
	registry.heroDeployShields[e.key] = e
	if e.key.arenaID != 0 {
		registry.queueArenaForcePulsePacketsLocked(e.key.arenaID, packets)
	} else {
		registry.queueChannelPresentationLocked(e.key.world, packets)
	}
	return nil
}

func (e *heroDeployShieldRun) packets(at time.Time, timestamp uint64) ([][]byte, error) {
	packets, err := marshalHeroDeployShieldPackets(
		raknet.ModifierCreatedMessage{TargetID: e.key.objectID, InstanceID: e.instanceID, StackCount: 1,
			ModifierGUID: util.HashID("Deploy_BonusModifier"), StartMilliseconds: timestamp,
			DurationMilliseconds: uint32(max(1, e.endsAt.Sub(at).Milliseconds()))},
		raknet.AttachedEffectMessage{ObjectID: e.key.objectID, Slot: e.effectSlot + 1,
			Asset: util.HashID("cyber_omnishield.ServerEventDef"), IsForceAttached: true},
	)
	if err != nil {
		return nil, fmt.Errorf("deployShieldCreate: %w", err)
	}
	return packets, nil
}

func (e *heroDeployShieldRun) expire() {
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	e.retireLocked(nil)
}

func (e *heroDeployShieldRun) retireLocked(member *gameplayPeerSession) {
	registry := e.registry
	if registry.heroDeployShields[e.key] != e {
		return
	}
	packets, err := marshalHeroDeployShieldPackets(
		raknet.AttachedEffectMessage{ObjectID: e.key.objectID, Slot: e.effectSlot + 1, IsRemovalRequested: true},
		raknet.ModifierDeletedMessage{TargetID: e.key.objectID, InstanceID: e.instanceID})
	if err != nil {
		if registry.logger != nil {
			registry.logger.Printf("Deploy shield removal failed object=%d: %v", e.key.objectID, err)
		}
		return
	}
	delete(registry.heroDeployShields, e.key)
	if e.key.arenaID != 0 {
		registry.queueArenaForcePulsePacketsLocked(e.key.arenaID, packets)
		e.releaseAllocation()
		return
	}
	registry.queueHeroShieldRemovalLocked(member, &omniShieldRemoval{world: e.key.world, allocation: e, packets: packets})
}

func (e *heroDeployShieldRun) releaseAllocation() {
	registry := e.registry
	isReleased := registry.deployEffectPool.CommitRemoval(e.key.objectID, e.effectSlot)
	if !isReleased && registry.logger != nil {
		registry.logger.Printf("Deploy shield attachment release unavailable object=%d slot=%d", e.key.objectID, e.effectSlot)
	}
	err := registry.deployModifierPool.Release(e.instanceID)
	if err != nil && registry.logger != nil {
		registry.logger.Printf("Deploy shield instance release failed object=%d: %v", e.key.objectID, err)
	}
}

func marshalHeroDeployShieldPackets(messages ...raknet.ApplicationMessage) ([][]byte, error) {
	packets := make([][]byte, 0, len(messages))
	for _, message := range messages {
		packet, err := raknet.MarshalApplication(message)
		if err != nil {
			return nil, fmt.Errorf("deployShieldEncode: %w", err)
		}
		packets = append(packets, packet)
	}
	return packets, nil
}

func (e *gameplaySessionRegistry) heroDeployShieldReplay(world *zone.Zone, at time.Time, timestamp uint64) ([][]byte, error) {
	e.mutex.RLock()
	defer e.mutex.RUnlock()
	runs := make([]*heroDeployShieldRun, 0)
	for key, run := range e.heroDeployShields {
		if key.arenaID == 0 && key.world == world && at.Before(run.endsAt) {
			runs = append(runs, run)
		}
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].key.objectID < runs[j].key.objectID })
	var packets [][]byte
	for _, run := range runs {
		created, err := run.packets(at, timestamp)
		if err != nil {
			return nil, fmt.Errorf("deployShieldReplay: %w", err)
		}
		packets = append(packets, created...)
	}
	return packets, nil
}
