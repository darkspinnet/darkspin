package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

// The authored ghost charges wait relaxTime after selecting their ending
// animation. Cooldown readiness is a separate deadline, not a pose duration.
type campaignChargePoseEnd struct {
	runtime          campaignNPCActionRuntime
	sessionKey       string
	generation       uint64
	objectID         uint32
	actionGeneration uint64
	readyTimestamp   uint64
	timestamp        uint64
}

func (e campaignChargePoseEnd) produce() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && member.isCampaignNPCSourceGenerationActive(
		e.generation, e.objectID, e.actionGeneration,
	) && member.campaignNPCChargeReadiness[e.objectID] == e.readyTimestamp
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	packet, err := npcraknet.ResetAnimation(e.objectID, e.timestamp)
	if err != nil {
		return nil, fmt.Errorf("chargePoseReset: %w", err)
	}
	return [][]byte{packet}, nil
}

type campaignGhostPoseStep struct {
	campaignEnemyChargeNextStep
	actionGeneration uint64
}

func (e campaignGhostPoseStep) resume(timestamp uint64) ([][]byte, error) {
	e.timestamp = timestamp
	packets, err := e.produce()
	if err != nil {
		return packets, fmt.Errorf("ghostPoseResume: %w", err)
	}
	return packets, nil
}

func (e campaignGhostPoseStep) produce() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && member.isCampaignNPCSourceGenerationActive(e.generation, e.objectID, e.actionGeneration)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	packets, err := e.runtime.produceEnemyCharge(e.packet, e.sessionKey, e.generation, e.objectID, e.timestamp)
	if err != nil {
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.objectID, e.actionGeneration)
		return packets, fmt.Errorf("ghostPoseNext: %w", err)
	}
	return packets, nil
}

func (r campaignNPCActionRuntime) produceNoctGhostChargerPose(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64, chargeReadyTimestamp uint64,
) ([][]byte, error) {
	r.registry.mutex.RLock()
	member, isFound := r.registry.sessions[sessionKey]
	if !isFound || !member.isCampaignNPCSourceActive(generation, objectID) {
		r.registry.mutex.RUnlock()
		return nil, nil
	}
	npcSession := member.zone.NPCs()
	actor, isActorFound := npcSession.NPC(objectID)
	target, isTargetFound := member.campaignNPCAttackTarget(generation, objectID, actor.TargetObjectID)
	if !isActorFound || !isTargetFound {
		r.registry.mutex.RUnlock()
		r.releaseActionGeneration(sessionKey, generation, objectID, actor.ActionGeneration)
		return nil, nil
	}
	at := r.now()
	target, err := r.registry.sampleNPCTargetLocked(member.zone, target, at)
	if err != nil {
		r.registry.mutex.RUnlock()
		return nil, fmt.Errorf("ghostPoseTarget: %w", err)
	}
	profile := zonenpc.NoctGhostChargerPoseProfile()
	remainingCharge := time.Duration(chargeReadyTimestamp-timestamp) * time.Millisecond
	remainingPose := actor.GhostChargerPoseReadyAt().Sub(at)
	isInRange := campaignNPCWithinStopDistance(actor.Plan, target.Position, target.ActorFootprintRadius, profile)
	isUnblocked := member.isCampaignNPCActionActiveAt(generation, objectID, at)
	step := campaignGhostPoseStep{campaignEnemyChargeNextStep: campaignEnemyChargeNextStep{
		runtime: r, packet: packet, sessionKey: sessionKey, generation: generation, objectID: objectID,
	}, actionGeneration: actor.ActionGeneration}
	if !isUnblocked || remainingPose > 0 {
		r.registry.mutex.RUnlock()
		nextDelay := remainingCharge
		if isUnblocked && remainingPose > 0 {
			nextDelay = min(nextDelay, remainingPose)
		}
		step.timestamp = timestamp + uint64(nextDelay/time.Millisecond)
		err = scheduleNPCProducer(r.registry, packet, nextDelay, step.produce)
		if err != nil {
			r.releaseActionGeneration(sessionKey, generation, objectID, actor.ActionGeneration)
			return nil, fmt.Errorf("ghostPoseWait: %w", err)
		}
		return nil, nil
	}
	if !isInRange {
		chargeProfile, isProfileFound := zonenpc.ActionProfileForPlan(actor.Plan)
		if isProfileFound {
			profile.MovementSpeed = chargeProfile.MovementSpeed
		}
		action, actionErr := campaignNPCActionWithProfile(actor.Plan, target.ObjectID, target.Position, profile, target.ActorFootprintRadius)
		if actionErr != nil {
			r.registry.mutex.RUnlock()
			return nil, fmt.Errorf("ghostPoseApproach: %w", actionErr)
		}
		pursuitPackets, pursuitErr := npcraknet.Pursuit(action)
		if pursuitErr != nil {
			r.registry.mutex.RUnlock()
			return nil, fmt.Errorf("ghostPosePursuit: %w", pursuitErr)
		}
		idlePackets, isWindowSet, idleErr := prepareNPCIdleWindow(npcSession, actor, at, 0, 0)
		r.registry.mutex.RUnlock()
		if idleErr != nil {
			return nil, fmt.Errorf("ghostPosePursuitIdle: %w", idleErr)
		}
		if !isWindowSet {
			return nil, nil
		}
		err = r.pursuit.schedule(packet, sessionKey, generation, objectID, timestamp, action.TargetPosition, action.Profile, step.resume)
		if err != nil {
			r.releaseActionGeneration(sessionKey, generation, objectID, actor.ActionGeneration)
			return nil, fmt.Errorf("ghostPosePursuitSchedule: %w", err)
		}
		return append(idlePackets, pursuitPackets...), nil
	}
	posePacket, err := npcraknet.AnimationState(objectID, profile.AnimationName, timestamp)
	if err != nil {
		r.registry.mutex.RUnlock()
		return nil, fmt.Errorf("ghostPoseAnimation: %w", err)
	}
	idlePackets, isWindowSet, idleErr := prepareNPCIdleWindow(npcSession, actor, at, profile.ReleaseDelay, remainingCharge)
	r.registry.mutex.RUnlock()
	if idleErr != nil {
		return nil, fmt.Errorf("ghostPoseIdle: %w", idleErr)
	}
	if !isWindowSet {
		return nil, nil
	}
	step.timestamp = timestamp + uint64(profile.ReleaseDelay/time.Millisecond)
	cancel, err := scheduleNPCProducers(r.registry, packet, []raknet.ScheduledPacketProducer{{
		Delay: profile.ReleaseDelay, Produce: step.produce,
	}})
	if err != nil {
		r.releaseActionGeneration(sessionKey, generation, objectID, actor.ActionGeneration)
		return nil, fmt.Errorf("ghostPoseRelease: %w", err)
	}
	if !npcSession.PayGhostChargerPoseCooldown(objectID, actor.ActionGeneration, at) {
		cancel()
		return nil, nil
	}
	return append(idlePackets, posePacket), nil
}
