package gameplay

import (
	"context"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
)

func (e gameplayPeerSession) isGhostFormActive() bool {
	return e.ghostFormRun != nil && e.ghostFormRun.IsActive(e.deployedCreatureIndex, e.deployedHitPoint() > 0)
}

func isGhostFormProjectile(definition sim.AbilityDefinition) bool {
	switch definition.Kind {
	case sim.AbilityKindProjectile, sim.AbilityKindProjectileBurst, sim.AbilityKindProjectileStatus:
		return true
	default:
		return false
	}
}

func ghostFormPassthroughPacket(objectID uint32) ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.ServerEventMessage{
		Asset: util.HashID(zoneability.GhostFormPassthroughEffect), ObjectID: objectID,
	})
	if err != nil {
		return nil, fmt.Errorf("passthroughMarshal: %w", err)
	}
	return packet, nil
}

func (e campaignNPCActionRuntime) isGhostFormTarget(member *gameplayPeerSession, target zone.NPCTarget) bool {
	hero, sessionKey := e.heroTargetSession(member, target)
	return hero != nil && (hero == member || sessionKey != "") && hero.isGhostFormActive()
}

func (e arenaAbilityTargets) isGhostFormTarget(objectID uint32) bool {
	memberKey, victim, isFound := e.member(objectID)
	return isFound && memberKey != "" && victim.isGhostFormActive()
}

// Terminal-only projectile schedules have no further motion sample to run.
// Resolve their final step as a miss and release the registry lock.
func (e campaignProjectileStep) finishGhostContactLocked(targets *arenaAbilityTargets, objectID uint32, position sim.Position) ([][]byte, error) {
	schedule := e.schedule
	defer schedule.runtime.registry.mutex.Unlock()
	effectPacket, err := ghostFormPassthroughPacket(objectID)
	if err != nil {
		return nil, fmt.Errorf("basicProjectilePassthrough: %w", err)
	}
	packets, err := schedule.run.ResolveCollision(context.Background(), e.deadline,
		false, false, 0, 0, false, position, sim.Position(schedule.facing))
	if err != nil {
		return nil, fmt.Errorf("basicProjectilePassthroughResolve: %w", err)
	}
	packets = append(packets, effectPacket)
	return append(packets, targets.ghostSpeedPacketsLocked(objectID)...), nil
}

type ghostFormProjectileContacts struct {
	newContactIDs []uint32
	passedIDs     map[uint32]struct{}
}

// Pass through each incorporeal contact before the nearest solid impact, once
// per projectile. Replay the same movement sample after removing that contact.
func (e *ghostFormProjectileContacts) advance(
	flight *sim.ProjectileFlight, deadline time.Duration,
	segments []sim.ProjectileMotionSegment, isExpired bool,
	targets []sim.ProjectileCollisionTarget, ghostIDs []uint32,
) (sim.ProjectileFlightResult, [][]byte, error) {
	targetCount := 0
	for _, target := range targets {
		if _, isPassed := e.passedIDs[target.ObjectID]; isPassed {
			continue
		}
		targets[targetCount] = target
		targetCount++
	}
	targets = targets[:targetCount]
	var packets [][]byte
	var passedIDs []uint32
	for {
		preview := *flight
		result, err := preview.AdvanceMotion(deadline, segments, isExpired, targets)
		if err != nil {
			return sim.ProjectileFlightResult{}, nil, fmt.Errorf("ghostFlightAdvance: %w", err)
		}
		if !slices.Contains(ghostIDs, result.TargetObjectID) {
			if len(passedIDs) != 0 && e.passedIDs == nil {
				e.passedIDs = make(map[uint32]struct{})
			}
			for _, objectID := range passedIDs {
				e.passedIDs[objectID] = struct{}{}
			}
			e.newContactIDs = passedIDs
			*flight = preview
			return result, packets, nil
		}
		packet, err := ghostFormPassthroughPacket(result.TargetObjectID)
		if err != nil {
			return sim.ProjectileFlightResult{}, nil, fmt.Errorf("ghostFlightEffect: %w", err)
		}
		passedIDs = append(passedIDs, result.TargetObjectID)
		packets = append(packets, packet)
		for index, target := range targets {
			if target.ObjectID == result.TargetObjectID {
				targets = slices.Delete(targets, index, index+1)
				break
			}
		}
	}
}

// Full recovery cancels the expiry job. Queue the same modifier removal now
// so the client cannot retain a permanent Ghostform tooltip after recovery.
func (e *gameplayPeerSession) retireGhostForm(modifierInstancePool *modifierPool) {
	if e == nil || e.ghostFormRun == nil {
		return
	}
	run := e.ghostFormRun
	e.ghostFormRun = nil
	run.Cancel()
	packets, err := run.CleanupPackets()
	if err != nil {
		log.Printf("RakNet Ghost Form recovery cleanup failed user=%d instance=%d: %v",
			e.binding.UserID, run.InstanceID(), err)
	}
	e.queueCampaignPackets(packets)
	if modifierInstancePool == nil {
		return
	}
	err = modifierInstancePool.Release(run.InstanceID())
	if err != nil {
		log.Printf("RakNet Ghost Form recovery modifier release failed user=%d instance=%d: %v",
			e.binding.UserID, run.InstanceID(), err)
	}
}
