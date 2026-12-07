package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/zone"
	zonenavigation "github.com/darkspinnet/darkspin/server/zone/navigation"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

type campaignNPCPolarisState struct {
	nextBlinkTimestamp  uint64
	nextMarkTimestamp   uint64
	nextPushTimestamp   uint64
	nextOrbTimestamp    uint64
	nextSeekerTimestamp uint64
}

type campaignNPCPolarisBlinkSchedule struct {
	runtime    campaignNPCActionRuntime
	packet     raknet.Packet
	sessionKey string
	generation uint64
	objectID   uint32
	timestamp  uint64
	plan       zonenpc.AttackPlan
	isReleased bool
}

func (e campaignNPCPolarisBlinkSchedule) fail(
	step string, err error,
) ([][]byte, error) {
	e.runtime.releaseActionGeneration(
		e.sessionKey, e.generation, e.objectID, e.plan.ActionGeneration,
	)
	return nil, fmt.Errorf("%s: %w", step, err)
}

func (r campaignNPCActionRuntime) producePolarisPhaseTransition(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, actionGeneration uint64, timestamp uint64,
) ([][]byte, error) {
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceGenerationActive(generation, objectID, actionGeneration)
	r.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	step := polarisGambitStep{runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, actionGeneration: actionGeneration}
	isDeferred, deferErr := r.pursuit.deferAction(packet, sessionKey, generation, objectID, timestamp, step.resume)
	if deferErr != nil {
		return nil, fmt.Errorf("polarisGambitDefer: %w", deferErr)
	}
	if isDeferred {
		return nil, nil
	}
	r.registry.mutex.Lock()
	peerSession, isFound = r.registry.sessions[sessionKey]
	isCurrent = isFound && peerSession.isCampaignNPCSourceGenerationActive(generation, objectID, actionGeneration)
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	npc, isNPCFound := peerSession.zone.NPCs().NPC(objectID)
	if !isNPCFound || npc.IsDefeated {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	profile, isProfileFound := zonenpc.ZelemBossBlinkProfile(npc.Plan.NounName)
	if !isProfileFound {
		r.registry.mutex.Unlock()
		return nil, errors.New("enemy Polaris blink profile unavailable")
	}
	previousState := peerSession.campaignNPCPolarisStates[objectID]
	state := previousState
	isBlinkReady := npc.CanPolarisBlink() && timestamp >= state.nextBlinkTimestamp
	if !isBlinkReady {
		r.registry.mutex.Unlock()
		return r.selectPolarisGambit(
			packet, sessionKey, generation, objectID, actionGeneration, timestamp,
		)
	}
	target, isTargetFound := peerSession.campaignNPCAttackTarget(
		generation, objectID, npc.TargetObjectID,
	)
	if !isTargetFound {
		r.registry.mutex.Unlock()
		// No phase producer is installed after this handoff. Relinquish the
		// captured action so encounter polling can select another live target.
		r.releaseActionGeneration(sessionKey, generation, objectID, actionGeneration)
		return nil, nil
	}
	plan := zonenpc.AttackPlan{
		SourceObjectID: objectID, TargetObjectID: target.ObjectID,
		ActionGeneration: npc.ActionGeneration,
		SourcePosition:   npc.Plan.Position, TargetPosition: target.Position,
		Profile: profile,
	}
	if peerSession.campaignNPCPolarisStates == nil {
		peerSession.campaignNPCPolarisStates = make(map[uint32]campaignNPCPolarisState)
	}
	state.nextBlinkTimestamp = timestamp + uint64(profile.Cooldown/time.Millisecond)
	peerSession.campaignNPCPolarisStates[objectID] = state
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()

	startPackets, err := r.startNPCAttack(sessionKey, generation, plan, timestamp)
	if err != nil {
		r.restoreCampaignNPCPolarisState(
			sessionKey, generation, objectID, plan.ActionGeneration, previousState,
		)
		return nil, fmt.Errorf("enemyPolarisBlinkStart: %w", err)
	}
	schedule := &campaignNPCPolarisBlinkSchedule{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, timestamp: timestamp,
		plan: plan,
	}
	cancel, err := scheduleNPCProducers(r.registry, packet, []raknet.ScheduledPacketProducer{
		{Delay: profile.HitDelay, Produce: schedule.hit},
		{Delay: profile.ReleaseDelay, Produce: schedule.next},
	})
	if err == nil && cancel == nil {
		err = errors.New("nil cancellation")
	}
	if err != nil {
		r.restoreCampaignNPCPolarisState(
			sessionKey, generation, objectID, plan.ActionGeneration, previousState,
		)
		r.releaseActionGeneration(sessionKey, generation, objectID, plan.ActionGeneration)
		return nil, fmt.Errorf("enemyPolarisBlinkSchedule: %w", err)
	}
	return startPackets, nil
}

func (r campaignNPCActionRuntime) restoreCampaignNPCPolarisState(
	sessionKey string, generation uint64, objectID uint32,
	actionGeneration uint64, state campaignNPCPolarisState,
) {
	r.registry.mutex.Lock()
	defer r.registry.mutex.Unlock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	if !isFound || peerSession.generation != generation || peerSession.zone == nil ||
		peerSession.zone.NPCs() == nil || actionGeneration == 0 {
		return
	}
	actor, isActorFound := peerSession.zone.NPCs().NPC(objectID)
	if !isActorFound || actor.ActionGeneration != actionGeneration {
		return
	}
	if peerSession.campaignNPCPolarisStates == nil {
		peerSession.campaignNPCPolarisStates = make(map[uint32]campaignNPCPolarisState)
	}
	peerSession.campaignNPCPolarisStates[objectID] = state
	r.registry.sessions[sessionKey] = peerSession
}

func (e *campaignNPCPolarisBlinkSchedule) hit() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceGenerationActive(
		e.generation, e.objectID, e.plan.ActionGeneration,
	)
	if !isCurrent {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	npc, isNPCFound := peerSession.zone.NPCs().NPC(e.objectID)
	if !isNPCFound || npc.IsDefeated || peerSession.zone.NPCRandom() == nil {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	// BeforeRelease uses the captured target's current position, falling back
	// to the caster only when that target no longer exists (Lua chunk 983).
	var err error
	peerSession, err = e.runtime.pursuit.advanceTargetPoseLocked(peerSession, e.plan.TargetObjectID)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return e.fail("enemyPolarisTargetPose", err)
	}
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	center := npc.Plan.Position
	target, isTargetFound := peerSession.campaignNPCAttackTarget(e.generation, e.plan.SourceObjectID, e.plan.TargetObjectID)
	if isTargetFound {
		center = target.Position
	}
	destination, isDestinationFound, err := zonenavigation.RandomTeleportDestination(
		peerSession.zone.Navigation(), peerSession.zone.NPCRandom(),
		zonenavigation.RandomTeleportRequest{
			SourcePosition:  center,
			FootprintRadius: npc.Plan.NPCProfile.FootprintRadius,
			MinimumDistance: e.plan.Profile.TeleportMinimumDistance,
			NormalDistance:  e.plan.Profile.TeleportNormalDistance,
			MaximumDistance: e.plan.Profile.TeleportMaximumDistance,
		},
	)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return e.fail("enemyPolarisBlinkDestination", err)
	}
	if !isDestinationFound {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	packets, err := npcraknet.BlinkWithFacing(
		e.plan, destination, npc.Facing,
		e.timestamp+uint64(e.plan.Profile.HitDelay/time.Millisecond),
	)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return e.fail("enemyPolarisBlinkPresentation", err)
	}
	err = peerSession.zone.NPCs().SetPosition(e.objectID, destination)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return e.fail("enemyPolarisBlinkPosition", err)
	}
	e.isReleased = true
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	return packets, nil
}

func (e *campaignNPCPolarisBlinkSchedule) next() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	current, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && current.isCampaignNPCSourceGenerationActive(
		e.generation, e.objectID, e.plan.ActionGeneration,
	)
	if isCurrent && e.isReleased {
		current.zone.NPCs().CompletePolarisBlink(e.objectID, e.plan.ActionGeneration)
	}
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	timestamp := e.timestamp + uint64(e.plan.Profile.ReleaseDelay/time.Millisecond)
	packets, err := e.runtime.producePolarisPhaseTransition(
		e.packet, e.sessionKey, e.generation, e.objectID, e.plan.ActionGeneration, timestamp,
	)
	if err != nil {
		return e.fail("enemyPolarisBlinkNext", err)
	}
	return packets, nil
}

func (r campaignNPCActionRuntime) producePolarisSeeker(
	packet raknet.Packet, sessionKey string, generation uint64,
	npc zonenpc.Snapshot, target zone.NPCTarget, timestamp uint64,
) ([][]byte, error) {
	objectID := npc.Plan.ObjectID
	profile, isProfileFound := zonenpc.ZelemMarkSeekerProfile(npc.Plan.NounName)
	if !isProfileFound {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, errors.New("enemy Polaris mark seeker profile unavailable")
	}
	plan, err := zonenpc.PlanAttackWithProfile(
		npc, target.ObjectID, target.Position, profile, target.ActorFootprintRadius,
	)
	if err != nil {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	return r.produceZelemShotWithVolley(
		packet, sessionKey, generation, objectID, timestamp,
		campaignNPCProjectileVolley{
			isActive: true, startTimestamp: timestamp,
			retainedTargetPosition: plan.TargetPosition, plan: plan,
		},
	)
}
