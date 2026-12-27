package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/zone"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

const merakClosestRadius = 30
const merakSelectionInterval = 250 * time.Millisecond

type merakCast struct {
	step           campaignNPCFirstActionStep
	profile        zonenpc.ActionProfile
	targetObjectID uint32
}

func isMerakPrioritySource(source zonenpc.Snapshot) bool {
	return zonenpc.IsMerakNoun(source.Plan.NounName) && source.IsScenarioAIEnabled() &&
		source.Plan.OwnerObjectID == 0 && !source.IsIntroductionPending()
}

func (e campaignNPCActionRuntime) produceMerakPriority(
	packet raknet.Packet, sessionKey string, generation uint64, source zonenpc.Snapshot, timestamp uint64,
) ([][]byte, error) {
	bolt, isBoltKnown := zonenpc.CryosBossChainLightningProfile(source.Plan.NounName)
	if !isBoltKnown {
		return nil, errors.New("Merak bolt profile unavailable")
	}
	if source.IsMerakCasting(e.now()) {
		return nil, nil
	}
	step := campaignNPCFirstActionStep{runtime: e, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: source.Plan.ObjectID, actionGeneration: source.ActionGeneration, timestamp: timestamp}
	isDeferred, err := e.pursuit.deferAction(packet, sessionKey, generation, step.objectID, timestamp, step.resumeMerak)
	if err != nil {
		return nil, fmt.Errorf("merakControl: %w", err)
	}
	if isDeferred {
		return nil, nil
	}
	stormPackets, isStormHandled, err := e.produceMerakStorm(packet, sessionKey, generation, step.objectID, timestamp)
	if err != nil {
		return nil, fmt.Errorf("merakStorm: %w", err)
	}
	if isStormHandled {
		return stormPackets, nil
	}

	e.registry.mutex.RLock()
	member, isFound := e.registry.sessions[sessionKey]
	if !isFound || !member.isCampaignNPCSourceGenerationActive(generation, step.objectID, step.actionGeneration) {
		e.registry.mutex.RUnlock()
		return nil, nil
	}
	source, isFound = member.zone.NPCs().NPC(step.objectID)
	if !isFound {
		e.registry.mutex.RUnlock()
		return nil, nil
	}
	now := e.now()
	if source.IsMerakCasting(now) {
		e.registry.mutex.RUnlock()
		return nil, nil
	}
	isBoltReady := !now.Before(source.MerakReadyAt(bolt.AbilityName)) && member.zone.NPCs().SilenceRemaining(step.objectID, now) == 0
	cast := merakCast{step: step, profile: bolt, targetObjectID: source.TargetObjectID}
	if !isBoltReady {
		melee, isMeleeKnown := zonenpc.CryosBossMeleeProfile(source.Plan.NounName)
		cast.targetObjectID = 0
		if isMeleeKnown && !now.Before(source.MerakReadyAt(melee.AbilityName)) {
			targets, sampleErr := e.merakTargetsLocked(&member, step.objectID, now)
			if sampleErr != nil {
				e.registry.mutex.RUnlock()
				return nil, fmt.Errorf("merakClosest: %w", sampleErr)
			}
			cast.profile = melee
			cast.targetObjectID = merakClosestTarget(member.zone, source, targets)
		}
	}
	e.registry.mutex.RUnlock()
	if cast.targetObjectID == 0 {
		err = step.retryMerak(timestamp)
		if err != nil {
			return nil, fmt.Errorf("merakRetry: %w", err)
		}
		return nil, nil
	}
	packets, err := cast.begin(timestamp)
	if err != nil {
		return nil, fmt.Errorf("merakCast: %w", err)
	}
	return packets, nil
}

func (e campaignNPCActionRuntime) merakTargetsLocked(member *gameplayPeerSession, sourceObjectID uint32, at time.Time) ([]zone.NPCTarget, error) {
	// Closest and Chain Lightning use the same native hostile validator.
	targets := member.zone.LiveNPCTargetsForNPC(sourceObjectID)
	eligibleTargets := targets[:0]
	for _, target := range targets {
		if !e.isNPCTargetIntangibleLocked(member, target, at) {
			eligibleTargets = append(eligibleTargets, target)
		}
	}
	samples, err := e.registry.sampleNPCTargetsLocked(member.zone, eligibleTargets, at)
	if err != nil {
		return nil, fmt.Errorf("merakTargets: %w", err)
	}
	return samples, nil
}

func merakClosestTarget(world *zone.Zone, source zonenpc.Snapshot, targets []zone.NPCTarget) uint32 {
	var objectID uint32
	distance := float32(merakClosestRadius)
	for _, target := range targets {
		separation := target.Position.Sub(source.Plan.Position).Length()
		if separation >= merakClosestRadius+world.NPCTargetSpatialRadius(target) {
			continue
		}
		if objectID == 0 || separation < distance || (separation == distance && target.ObjectID < objectID) {
			objectID = target.ObjectID
			distance = separation
		}
	}
	return objectID
}

func (e campaignNPCFirstActionStep) resumeMerak(timestamp uint64) ([][]byte, error) {
	e.timestamp = timestamp
	packets, err := e.produce()
	if err != nil {
		return nil, fmt.Errorf("merakResume: %w", err)
	}
	return packets, nil
}

func (e campaignNPCFirstActionStep) retryMerak(timestamp uint64) error {
	e.timestamp = timestamp + uint64(merakSelectionInterval/time.Millisecond)
	err := scheduleNPCProducer(e.runtime.registry, e.packet, merakSelectionInterval, e.produce)
	if err != nil {
		return fmt.Errorf("merakRetrySchedule: %w", err)
	}
	return nil
}

func (e merakCast) begin(timestamp uint64) ([][]byte, error) {
	runtime := e.step.runtime
	runtime.registry.mutex.RLock()
	member, isFound := runtime.registry.sessions[e.step.sessionKey]
	if !isFound || !member.isCampaignNPCSourceGenerationActive(e.step.generation, e.step.objectID, e.step.actionGeneration) {
		runtime.registry.mutex.RUnlock()
		return nil, nil
	}
	source, isSourceFound := member.zone.NPCs().NPC(e.step.objectID)
	target, isTargetFound := member.campaignNPCAttackTarget(e.step.generation, e.step.objectID, e.targetObjectID)
	now := runtime.now()
	isMelee := e.profile.Family == zonenpc.ActionMelee
	isUnavailable := !member.isCampaignNPCActionActiveAt(e.step.generation, e.step.objectID, now) ||
		!isMelee && member.zone.NPCs().SilenceRemaining(e.step.objectID, now) > 0
	if !isSourceFound || !isTargetFound || isUnavailable {
		runtime.registry.mutex.RUnlock()
		err := e.step.retryMerak(timestamp)
		if err != nil {
			return nil, fmt.Errorf("merakUnavailable: %w", err)
		}
		return nil, nil
	}
	if source.IsMerakCasting(now) {
		runtime.registry.mutex.RUnlock()
		return nil, nil
	}
	target, err := runtime.registry.sampleNPCTargetLocked(member.zone, target, now)
	_, attackSlow := member.zone.NPCs().SlowProfile(e.step.objectID, now)
	runtime.registry.mutex.RUnlock()
	if err != nil {
		return nil, fmt.Errorf("merakTargetSample: %w", err)
	}
	if isMelee && target.Position.Sub(source.Plan.Position).Length() >= merakClosestRadius+member.zone.NPCTargetSpatialRadius(target) {
		err = e.step.retryMerak(timestamp)
		if err != nil {
			return nil, fmt.Errorf("merakRadius: %w", err)
		}
		return nil, nil
	}
	profile := applyNPCSlowTiming(zonenpc.ApplyAffixTiming(e.profile, source.Plan), attackSlow)
	// Closest selects a cast target without transferring aggro ownership.
	source.TargetObjectID = target.ObjectID
	plan, err := zonenpc.PlanAttackWithProfile(source, target.ObjectID, target.Position, profile, target.ActorFootprintRadius)
	if errors.Is(err, zonenpc.ErrControlTargetOutOfRange) {
		return e.pursue(source, target, profile, timestamp)
	}
	if err != nil {
		return nil, fmt.Errorf("merakAttackPlan: %w", err)
	}
	return e.schedule(plan, timestamp)
}

func (e merakCast) pursue(source zonenpc.Snapshot, target zone.NPCTarget, profile zonenpc.ActionProfile, timestamp uint64) ([][]byte, error) {
	action, err := campaignNPCActionWithProfile(source.Plan, target.ObjectID, target.Position, profile, target.ActorFootprintRadius)
	if err != nil {
		return nil, fmt.Errorf("merakPursuitPlan: %w", err)
	}
	packets, err := npcraknet.Pursuit(action)
	if err != nil {
		return nil, fmt.Errorf("merakPursuitMarshal: %w", err)
	}
	err = e.step.runtime.pursuit.scheduleTarget(e.step.packet, e.step.sessionKey, e.step.generation,
		e.step.objectID, target.ObjectID, timestamp, action.TargetPosition, action.Profile, e.begin)
	if err != nil {
		return nil, fmt.Errorf("merakPursuit: %w", err)
	}
	return packets, nil
}

func (e merakCast) schedule(plan zonenpc.AttackPlan, timestamp uint64) ([][]byte, error) {
	runtime := e.step.runtime
	startedAt := runtime.now()
	packets, err := runtime.startNPCAttack(e.step.sessionKey, e.step.generation, plan, timestamp)
	if err != nil {
		return nil, fmt.Errorf("merakAttackStart: %w", err)
	}
	if len(packets) == 0 {
		return nil, nil
	}
	profile := plan.Profile
	release := e.step
	release.timestamp = timestamp + uint64(profile.ReleaseDelay/time.Millisecond)
	var producers []raknet.ScheduledPacketProducer
	if profile.Family == zonenpc.ActionMelee {
		request := campaignNPCAttackRequest{runtime: runtime, packet: e.step.packet, sessionKey: e.step.sessionKey,
			generation: e.step.generation, objectID: e.step.objectID, timestamp: timestamp, kind: campaignNPCAttackMelee}
		hit := campaignNPCAttackSchedule{request: request, plan: plan, startedAt: startedAt}
		producers = append(producers, raknet.ScheduledPacketProducer{Delay: profile.HitDelay, Produce: hit.hit})
	} else {
		hit := campaignConeSchedule{runtime: runtime, packet: e.step.packet, sessionKey: e.step.sessionKey,
			generation: e.step.generation, actionGeneration: e.step.actionGeneration, objectID: e.step.objectID,
			timestamp: timestamp, nextDelay: profile.ReleaseDelay, plan: plan, isMerak: true, startedAt: startedAt}
		producers = append(producers, raknet.ScheduledPacketProducer{Delay: profile.HitDelay, Produce: hit.hit})
	}
	producers = append(producers, raknet.ScheduledPacketProducer{Delay: profile.ReleaseDelay, Produce: release.produce})
	cancel, err := scheduleNPCProducers(runtime.registry, e.step.packet, producers)
	if err != nil {
		return nil, fmt.Errorf("merakAttackSchedule: %w", err)
	}
	if cancel == nil {
		return nil, errors.New("Merak attack cancellation unavailable")
	}
	return packets, nil
}
