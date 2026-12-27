package gameplay

import (
	"log"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
)

// Build 103 chunks 29 and 557 give the movement buff its own lifetime.
type ghostSpeedBuff struct {
	registry   *gameplaySessionRegistry
	objectID   uint32
	stackCount int
	increase   float32
	until      time.Time
	cancel     func()
}

func (e campaignNPCActionRuntime) ghostSpeedPacketsLocked(member *gameplayPeerSession, objectID uint32) [][]byte {
	if member.deployedObjectID == objectID {
		return e.registry.stackGhostSpeedLocked(member)
	}
	for key, ally := range e.registry.sessions {
		if ally.zone == member.zone && ally.deployedObjectID == objectID {
			packets := e.registry.stackGhostSpeedLocked(&ally)
			e.registry.sessions[key] = ally
			return packets
		}
	}
	return nil
}

func (e arenaAbilityTargets) ghostSpeedPacketsLocked(objectID uint32) [][]byte {
	key, member, isFound := e.member(objectID)
	if !isFound {
		return nil
	}
	packets := e.runtime.registry.stackGhostSpeedLocked(&member)
	e.runtime.registry.sessions[key] = member
	return packets
}

func (e *gameplaySessionRegistry) stackGhostSpeedLocked(member *gameplayPeerSession) [][]byte {
	if !member.isGhostFormActive() || e.timer == nil {
		return nil
	}
	rank := member.ghostFormRun.rank
	if rank != 7 && rank != 8 {
		return nil
	}
	limit, increment := 10, float32(0.05)
	if rank == 8 {
		limit, increment = 5, 0.10
	}
	now := e.now()
	const duration = 10 * time.Second
	buff := &ghostSpeedBuff{registry: e, objectID: member.deployedObjectID,
		stackCount: 1, until: now.Add(duration)}
	previous := member.ghostSpeed
	if previous != nil && previous.objectID == buff.objectID && now.Before(previous.until) {
		buff.stackCount = min(limit, previous.stackCount+1)
	}
	buff.increase = increment * float32(buff.stackCount)
	cancel, err := e.timer.Schedule(duration, buff.expire)
	if err != nil {
		log.Printf("Ghostform movement expiry unavailable object=%d: %v", buff.objectID, err)
		return nil
	}
	buff.cancel = cancel
	if previous != nil && previous.cancel != nil {
		previous.cancel()
	}
	member.ghostSpeed = buff
	return buff.updateMovement(*member, now)
}

func (e *ghostSpeedBuff) updateMovement(member gameplayPeerSession, now time.Time) [][]byte {
	err := member.retimePassiveAuraMovement(now)
	if err != nil {
		log.Printf("Ghostform movement retiming failed object=%d: %v", e.objectID, err)
	}
	packet, err := member.chargeMovementPacket(e.registry, e.objectID)
	if err != nil {
		log.Printf("Ghostform movement update failed object=%d: %v", e.objectID, err)
		return nil
	}
	return [][]byte{packet}
}

func (e *ghostSpeedBuff) expire() {
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	for key, member := range e.registry.sessions {
		if member.ghostSpeed != e {
			continue
		}
		member.ghostSpeed = nil
		e.registry.sessions[key] = member
		if member.deployedObjectID != e.objectID {
			return
		}
		if member.binding.Mode == game.ModeArena {
			e.registry.queueArenaForcePulsePacketsLocked(member.binding.GameID, e.updateMovement(member, e.registry.now()))
		} else if member.zone != nil {
			e.registry.queueChannelRemovalsLocked(member.zone, e.updateMovement(member, time.Now()))
		}
		return
	}
}
