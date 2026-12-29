package gameplay

import (
	"fmt"
	"time"

	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

func (e gameplayPendingRuntime) pollSwiftAurasLocked(member *gameplayPeerSession) ([][]byte, error) {
	changes := member.zone.NPCs().RefreshSwift()
	now := time.Now()
	for i := range changes {
		change := &changes[i]
		target := change.Target
		if !target.IsPublished || target.IsDefeated || target.HitPoint <= 0 || target.Plan.IsIntroductionHidden {
			continue
		}
		// Build 103 shares attribute 48 across strafe, Swift and slows.
		scale := e.registry.movementScaleLocked(*member, target, now)
		if target.IsFearSpeedActive(now) {
			change.MovementSpeedBuff += authoredFearSpeedBonus
		}
		change.MovementSpeedBuff = (1+change.MovementSpeedBuff)*scale - 1
	}
	packets, err := npcraknet.SwiftChanges(changes)
	if err != nil {
		return nil, fmt.Errorf("swiftChanges: %w", err)
	}
	if len(packets) == 0 {
		return nil, nil
	}
	for sessionKey, ally := range e.registry.sessions {
		if ally.zone != member.zone || ally.binding.UserID == member.binding.UserID {
			continue
		}
		ally.queuePackets(packets)
		e.registry.sessions[sessionKey] = ally
	}
	return packets, nil
}
