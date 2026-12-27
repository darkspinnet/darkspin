package gameplay

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

const binarySentinelSupportName = "BinarySentinelSupport"
const binarySentinelPushDistance = float32(8)
const binarySentinelPushSpeed = float32(20)
const binarySentinelPushOutro = 250 * time.Millisecond
const binarySentinelPushEffectName = "binary_sentinel_push_attractor.ServerEventDef"

func cometKnockbackPlan(sourceObjectID, targetObjectID uint32, center, target game.Vec3) (zonenpc.AttackPlan, game.Vec3) {
	// Build-103 vector439 normalizes with an epsilon, preserving zero input
	// instead of inventing a direction when the victim is at the impact center.
	delta := target.Sub(center)
	length := float32(math.Sqrt(float64(delta.LengthSquared()) + 1e-8))
	direction := delta.Scale(1 / length)
	plan := zonenpc.AttackPlan{
		SourceObjectID: sourceObjectID, TargetObjectID: targetObjectID,
		SourcePosition: center, TargetPosition: target,
		Profile: zonenpc.ActionProfile{ForcedMovementSpeed: 12, ForcedMovementDistance: 4,
			ForcedMovementReactionName: "react_knockback"},
	}
	return plan, target.Add(direction.Scale(4))
}

type campaignAcceptedHitPushResetStep struct {
	runtime          campaignDamageRuntime
	world            *zone.Zone
	sessionKey       string
	generation       uint64
	objectID         uint32
	timestamp        uint64
	positionRevision uint64
	isStopOnly       bool
	effects          *channelEffects
}

func (e campaignAcceptedHitPushResetStep) produce() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation &&
		peerSession.zone == e.world && e.world != nil && e.world.NPCs() != nil
	// AI can reserve an action during the hold. Only a newer displacement or
	// replacement Kinetic Wave effect supersedes this landing.
	isPushOwner := isCurrent && e.effects != nil &&
		e.effects.world == peerSession.zone &&
		peerSession.campaignAcceptedHitPushEffects[e.objectID] == e.effects
	if isPushOwner {
		delete(peerSession.campaignAcceptedHitPushEffects, e.objectID)
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	}
	if e.effects != nil && !isPushOwner {
		isCurrent = false
	}
	e.effects.Retire()
	e.runtime.registry.commitChannelRemovalsLocked()
	var destination game.Vec3
	if isCurrent {
		target, isTargetFound := peerSession.zone.NPCs().LiveNPC(e.objectID)
		destination = target.Plan.Position
		isCurrent = isTargetFound && target.PositionRevision == e.positionRevision
	}
	e.runtime.registry.mutex.Unlock()
	if !isCurrent {
		return nil, nil
	}
	packets, err := npcraknet.KnockbackLanding(e.objectID, destination, e.timestamp, e.isStopOnly)
	if err != nil {
		return nil, fmt.Errorf("heroPushResetMarshal: %w", err)
	}
	return packets, nil
}

func (e *gameplayPeerSession) retireAcceptedHitPushEffect(objectID uint32) {
	effects := e.campaignAcceptedHitPushEffects[objectID]
	if effects == nil {
		return
	}
	effects.Retire()
	delete(e.campaignAcceptedHitPushEffects, objectID)
}

func (e *gameplaySessionRegistry) retireAcceptedHitPushEffectForDeath(
	sessionKey string, generation uint64, objectID uint32,
) {
	e.mutex.Lock()
	member, isFound := e.sessions[sessionKey]
	if !isFound || member.generation != generation || member.zone == nil {
		e.mutex.Unlock()
		return
	}
	for candidateKey, candidate := range e.sessions {
		if candidate.zone == member.zone {
			candidate.retireAcceptedHitPushEffect(objectID)
			e.sessions[candidateKey] = candidate
		}
	}
	for _, retained := range e.retainedSessions {
		if retained.peerSession.zone == member.zone {
			retained.peerSession.retireAcceptedHitPushEffect(objectID)
		}
	}
	e.commitChannelRemovalsLocked()
	e.mutex.Unlock()
}

func (e campaignDamageRuntime) applyAcceptedHitPushes(
	packet raknet.Packet, sessionKey string, generation uint64, sourceObjectID uint32,
	timestamp uint64, plan zoneability.AreaPlan, results []zoneability.AreaResult,
) ([][]byte, error) {
	if plan.Definition.Name != "SpacetimeRandom3" && plan.Definition.Name != binarySentinelSupportName {
		return nil, nil
	}
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	peerSession, isFound := e.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		peerSession.zone != nil && peerSession.zone.NPCs() != nil &&
		peerSession.zone.Navigation() != nil && peerSession.zone.Hero() != nil
	if !isCurrent {
		return nil, nil
	}
	hero, isHeroFound := peerSession.zone.Hero().Snapshot(
		peerSession.binding.UserID, generation,
	)
	if !isHeroFound || hero.ObjectID != sourceObjectID {
		return nil, nil
	}
	packets, err := e.applyHitPushesLocked(&peerSession, packet, sessionKey, generation, sourceObjectID, hero.Position, timestamp, plan, results)
	if err != nil {
		return packets, fmt.Errorf("hitPush: %w", err)
	}
	return packets, nil
}

func (e campaignDamageRuntime) applyHitPushesLocked(peerSession *gameplayPeerSession,
	packet raknet.Packet, sessionKey string, generation uint64, sourceObjectID uint32, sourcePosition game.Vec3,
	timestamp uint64, plan zoneability.AreaPlan, results []zoneability.AreaResult,
) ([][]byte, error) {
	if packet.ScheduleFunc == nil {
		return nil, errors.New("hero push reset schedule unavailable")
	}
	isBinary := plan.Definition.Name == binarySentinelSupportName
	isCharge := plan.Definition.Name == "BeastCharge"
	pushDistance := binarySentinelPushDistance
	pushSpeed := binarySentinelPushSpeed
	pushOutro := binarySentinelPushOutro
	isComet := plan.Definition.Name == "SpacetimeRandom3"
	if isComet {
		// Build 103 CometKnockback inherits the shared jump template and
		// overrides distance, speed and recovery, without an attached effect.
		pushDistance = 4
		pushSpeed = 12
		pushOutro = 500 * time.Millisecond
	} else if isCharge {
		// Build 103 chunk 692 overrides the knockback template's short hop and recovery.
		pushDistance, pushSpeed, pushOutro = 0.2, 0.75, time.Second
	}
	packets := make([][]byte, 0)
	for _, result := range results {
		if result.Damage.IsDamageImmune || result.Damage.IsDefeated ||
			result.Damage.IsTurtleStarted || (isBinary && result.Damage.Damage <= 0) {
			continue
		}
		target, isTargetFound := peerSession.zone.NPCs().NPC(result.Damage.ObjectID)
		if !isTargetFound || target.IsDefeated || target.IsTurtleActive {
			continue
		}
		if isBinary && target.Plan.NPCProfile.NPCType == 2 {
			err := e.applyBinaryBossDisplacementLocked(sessionKey, peerSession, sourceObjectID, sourcePosition, target, timestamp, false)
			if err != nil {
				return packets, fmt.Errorf("binaryBossPush[%d]: %w", result.Damage.ObjectID, err)
			}
			continue
		}
		isBlocked, isImmune := peerSession.zone.NPCs().TemplateKnockbackBlock(
			target.Plan.ObjectID, e.npc.now(), peerSession.binding.Mode == game.ModeChain)
		if isImmune {
			e.registry.queueControlImmunityLocked(peerSession, sourceObjectID, target.Plan.ObjectID)
		}
		if isBlocked {
			continue
		}
		delta := target.Plan.Position.Sub(sourcePosition)
		distance := delta.Length()
		if distance <= 0 && !isCharge {
			delta = game.Vec3{X: 1}
			distance = 1
		}
		desired := target.Plan.Position.Add(
			delta.Scale(pushDistance / max(distance, 0.0001)),
		)
		var cometPlan zonenpc.AttackPlan
		if isComet {
			cometPlan, desired = cometKnockbackPlan(sourceObjectID, target.Plan.ObjectID, plan.Center, target.Plan.Position)
		}
		destination, isDestinationFound, err := navigationClippedMovementDestination(
			peerSession.zone.Navigation(), target.Plan.Position, desired,
			max(target.NavigationRadius(), float32(0.25)), target.Navigation,
		)
		if err != nil {
			return packets, fmt.Errorf("heroPushDestination[%d]: %w", target.Plan.ObjectID, err)
		}
		if !isDestinationFound {
			continue
		}
		interruptionPackets, err :=
			e.registry.interruptCampaignNPCForForcedMovementLocked(
				sessionKey, peerSession, target.Plan.ObjectID,
			)
		if err != nil {
			return packets, fmt.Errorf(
				"heroPushInterrupt[%d]: %w", target.Plan.ObjectID, err,
			)
		}
		packets = append(packets, interruptionPackets...)
		attackPlan := zonenpc.AttackPlan{
			SourceObjectID: sourceObjectID,
			TargetObjectID: target.Plan.ObjectID,
			SourcePosition: sourcePosition,
			TargetPosition: target.Plan.Position,
			Profile: zonenpc.ActionProfile{
				ForcedMovementSpeed:        pushSpeed,
				ForcedMovementDistance:     pushDistance,
				ForcedMovementReactionName: "react_knockback",
			},
		}
		arcParameters := [3]float32{2, 2, 4}
		if isCharge {
			attackPlan.Profile.ForcedMovementReactionName = "react_knockup"
			arcParameters = [3]float32{2, 4, 0.1}
		} else if isComet || isBinary {
			if isComet {
				attackPlan = cometPlan
			}
			arcParameters = [3]float32{2, 4, 4}
		}
		movementPackets, err := npcraknet.ForcedJump(
			attackPlan, destination, timestamp, arcParameters,
		)
		if err != nil {
			return packets, fmt.Errorf("heroPushMarshal[%d]: %w", target.Plan.ObjectID, err)
		}
		movementDuration := basicKnockbackTravel(attackPlan, destination)
		err = peerSession.zone.NPCs().BeginForcedJump(attackPlan, destination, e.npc.now(), movementDuration, pushOutro)
		if err != nil {
			return packets, fmt.Errorf("heroPushMove[%d]: %w", target.Plan.ObjectID, err)
		}
		packets = append(packets, movementPackets...)
		resetDelay := movementDuration + pushOutro
		if !isBinary {
			latestTarget, isLatestTargetFound := peerSession.zone.NPCs().NPC(target.Plan.ObjectID)
			if !isLatestTargetFound {
				continue
			}
			reset := campaignAcceptedHitPushResetStep{
				runtime: e, world: peerSession.zone, sessionKey: sessionKey, generation: generation,
				objectID:         target.Plan.ObjectID,
				timestamp:        timestamp + uint64(movementDuration/time.Millisecond),
				positionRevision: latestTarget.PositionRevision,
			}
			err = packet.ScheduleFunc(movementDuration, reset.produce)
			if err != nil {
				return packets, fmt.Errorf("jumpResetSchedule[%d]: %w", target.Plan.ObjectID, err)
			}
			continue
		}
		effects, err := e.registry.allocateChannelEffectsLocked(
			peerSession.zone, e.effectPool, []uint32{target.Plan.ObjectID},
		)
		if err != nil {
			return packets, fmt.Errorf("heroPushEffectSlot[%d]: %w", target.Plan.ObjectID, err)
		}
		slot := effects.Slots()[0].slot
		effectPacket, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
			Slot: slot + 1, ObjectID: target.Plan.ObjectID,
			Asset: util.HashID(binarySentinelPushEffectName), IsForceAttached: true,
		})
		if err != nil {
			effects.Retire()
			e.registry.commitChannelRemovalsLocked()
			return packets, fmt.Errorf("heroPushEffectMarshal[%d]: %w", target.Plan.ObjectID, err)
		}
		reset := campaignAcceptedHitPushResetStep{
			runtime: e, world: peerSession.zone, sessionKey: sessionKey, generation: generation,
			objectID: target.Plan.ObjectID, effects: effects,
			timestamp: timestamp + uint64(resetDelay/time.Millisecond),
		}
		latestTarget, isLatestTargetFound := peerSession.zone.NPCs().NPC(target.Plan.ObjectID)
		if !isLatestTargetFound {
			effects.Retire()
			e.registry.commitChannelRemovalsLocked()
			continue
		}
		reset.positionRevision = latestTarget.PositionRevision
		err = packet.ScheduleFunc(resetDelay, reset.produce)
		if err != nil {
			effects.Retire()
			e.registry.commitChannelRemovalsLocked()
			return packets, fmt.Errorf(
				"heroPushResetSchedule[%d]: %w", target.Plan.ObjectID, err,
			)
		}
		peerSession.retireAcceptedHitPushEffect(target.Plan.ObjectID)
		e.registry.commitChannelRemovalsLocked()
		if peerSession.campaignAcceptedHitPushEffects == nil {
			peerSession.campaignAcceptedHitPushEffects = make(map[uint32]*channelEffects)
		}
		peerSession.campaignAcceptedHitPushEffects[target.Plan.ObjectID] = effects
		e.registry.sessions[sessionKey] = *peerSession
		err = e.registry.publishChannelEffectsLocked(effects, [][]byte{effectPacket})
		if err != nil {
			peerSession.retireAcceptedHitPushEffect(target.Plan.ObjectID)
			e.registry.commitChannelRemovalsLocked()
			return packets, fmt.Errorf("heroPushEffectPublish[%d]: %w", target.Plan.ObjectID, err)
		}
		*peerSession = e.registry.sessions[sessionKey]
	}
	e.registry.sessions[sessionKey] = *peerSession
	return packets, nil
}
