package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// stop is called under the registry lock by expiry and death/disconnect cleanup.
type polarisMarkPresentation struct {
	effects   *channelEffects
	cancel    raknet.CancelSchedule
	isStopped bool
}

func (e *polarisMarkPresentation) stop() {
	if e.isStopped {
		return
	}
	e.isStopped = true
	if e.cancel != nil {
		e.cancel()
	}
	e.effects.Retire()
}

func (e campaignNPCActionRuntime) attachPolarisMark(
	sessionKey string, generation uint64, run *campaignNPCModifierRun, effectName string,
) ([][]byte, error) {
	if effectName == "" {
		return nil, errors.New("mark reticle effect unavailable")
	}
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	member, isFound := e.registry.sessions[sessionKey]
	if !isFound || member.generation != generation || member.campaignNPCModifiers[run.instanceID] != run || !run.isActive() {
		return nil, nil
	}
	effects, err := e.registry.allocateChannelEffectsLocked(member.zone, e.effectPool, []uint32{run.record.TargetObjectID})
	if err != nil {
		return nil, fmt.Errorf("reticleAllocate: %w", err)
	}
	slots := effects.Slots()
	startPacket, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
		ObjectID: run.record.TargetObjectID, Slot: slots[0].slot + 1,
		IsForceAttached: true, Asset: util.HashID(effectName),
	})
	if err != nil {
		effects.Retire()
		e.registry.commitChannelRemovalsLocked()
		return nil, fmt.Errorf("reticleMarshal: %w", err)
	}
	err = e.registry.publishChannelEffectsLocked(effects, [][]byte{startPacket})
	if err != nil {
		effects.Retire()
		e.registry.commitChannelRemovalsLocked()
		return nil, fmt.Errorf("reticlePublish: %w", err)
	}
	presentation := &polarisMarkPresentation{effects: effects, cancel: run.cancel}
	run.cancel = presentation.stop
	return nil, nil
}

type campaignPolarisMarkStep struct {
	runtime    campaignNPCActionRuntime
	packet     raknet.Packet
	sessionKey string
	generation uint64
	timestamp  uint64
	plan       zonenpc.AttackPlan
}

func (e campaignNPCActionRuntime) producePolarisMark(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, bool, error) {
	e.registry.mutex.Lock()
	member, isFound := e.registry.sessions[sessionKey]
	if !isFound || !member.isCampaignNPCSourceActive(generation, objectID) {
		e.registry.mutex.Unlock()
		return nil, true, nil
	}
	boss, isBossFound := member.zone.NPCs().NPC(objectID)
	profile, isProfileFound := zonenpc.ZelemMarkProfile(boss.Plan.NounName)
	state := member.campaignNPCPolarisStates[objectID]
	if !isBossFound || !isProfileFound || boss.IsDefeated || timestamp < state.nextMarkTimestamp ||
		member.zone.NPCs().SilenceRemaining(objectID, e.now()) > 0 {
		e.registry.mutex.Unlock()
		return nil, false, nil
	}
	target, isTargetFound := member.campaignNPCAttackTarget(generation, boss.Plan.ObjectID, boss.TargetObjectID)
	// CheckZelemMark (chunk 842) substitutes a pet's owner before admission.
	if isTargetFound && !target.IsHero && member.zone.Companion() != nil {
		for _, motion := range member.zone.Companion().MotionSnapshots(e.now()) {
			if motion.Actor.ObjectID == target.ObjectID {
				target, isTargetFound = member.campaignNPCAttackTarget(generation, boss.Plan.ObjectID, motion.Actor.OwnerObjectID)
				break
			}
		}
	}
	if !isTargetFound {
		e.registry.mutex.Unlock()
		return nil, false, nil
	}
	for _, modifier := range member.zone.Effect().Snapshot() {
		if modifier.GUID == profile.ModifierGUID() && modifier.TargetObjectID == target.ObjectID {
			e.registry.mutex.Unlock()
			return nil, false, nil
		}
	}
	// This gambit's condition explicitly overrides the selected pet with its owner.
	boss.TargetObjectID = target.ObjectID
	plan, err := zonenpc.PlanControlWithProfile(boss, target.ObjectID, target.Position, profile, target.ActorFootprintRadius)
	if err != nil {
		e.registry.mutex.Unlock()
		return nil, false, nil
	}
	previous := state
	state.nextMarkTimestamp = timestamp + uint64(profile.Cooldown/time.Millisecond)
	if member.campaignNPCPolarisStates == nil {
		member.campaignNPCPolarisStates = make(map[uint32]campaignNPCPolarisState)
	}
	member.campaignNPCPolarisStates[objectID] = state
	e.registry.sessions[sessionKey] = member
	e.registry.mutex.Unlock()
	packets, err := e.startNPCAttack(sessionKey, generation, plan, timestamp)
	if err != nil {
		e.restoreCampaignNPCPolarisState(sessionKey, generation, objectID, plan.ActionGeneration, previous)
		return nil, true, fmt.Errorf("markStart: %w", err)
	}
	step := campaignPolarisMarkStep{runtime: e, packet: packet, sessionKey: sessionKey,
		generation: generation, timestamp: timestamp, plan: plan}
	cancel, err := scheduleNPCProducers(e.registry, packet, []raknet.ScheduledPacketProducer{
		{Delay: profile.HitDelay, Produce: step.hit},
		{Delay: max(profile.HitDelay, profile.ReleaseDelay), Produce: step.next},
	})
	if err == nil && cancel == nil {
		err = errors.New("nil cancellation")
	}
	if err != nil {
		e.restoreCampaignNPCPolarisState(sessionKey, generation, objectID, plan.ActionGeneration, previous)
		e.releaseActionGeneration(sessionKey, generation, objectID, plan.ActionGeneration)
		return nil, true, fmt.Errorf("markSchedule: %w", err)
	}
	return packets, true, nil
}

func (e campaignPolarisMarkStep) hit() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && member.isCampaignNPCSourceGenerationActive(e.generation,
		e.plan.SourceObjectID, e.plan.ActionGeneration)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	packets, err := e.runtime.applyCampaignNPCTimedModifier(e.packet, e.sessionKey,
		e.generation, e.plan, e.timestamp+uint64(e.plan.Profile.HitDelay/time.Millisecond))
	if err != nil {
		return nil, fmt.Errorf("markHit: %w", err)
	}
	return packets, nil
}

func (e campaignPolarisMarkStep) next() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && member.isCampaignNPCSourceGenerationActive(e.generation,
		e.plan.SourceObjectID, e.plan.ActionGeneration)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	packets, err := e.runtime.producePolarisPhaseTransition(e.packet, e.sessionKey, e.generation,
		e.plan.SourceObjectID, e.plan.ActionGeneration, e.timestamp+uint64(max(e.plan.Profile.HitDelay, e.plan.Profile.ReleaseDelay)/time.Millisecond))
	if err != nil {
		return nil, fmt.Errorf("markNext: %w", err)
	}
	return packets, nil
}
