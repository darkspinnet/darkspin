package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/zone"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

func (e campaignNPCFirstActionStep) produceNashiraPriority() ([][]byte, error) {
	runtime := e.runtime
	control := campaignNPCControlResume{runtime: runtime.pursuit, packet: e.packet, sessionKey: e.sessionKey,
		generation: e.generation, objectID: e.objectID, timestamp: e.timestamp, resumeAction: e.resumeNashira, isSilenceIgnored: true}
	isDeferred, err := control.deferControl()
	if err != nil {
		return nil, fmt.Errorf("nashiraControl: %w", err)
	}
	if isDeferred {
		return nil, nil
	}
	runtime.registry.mutex.RLock()
	member, isFound := runtime.registry.sessions[e.sessionKey]
	if !isFound || !member.isCampaignNPCSourceGenerationActive(e.generation, e.objectID, e.actionGeneration) {
		runtime.registry.mutex.RUnlock()
		return nil, nil
	}
	source, isFound := member.zone.NPCs().NPC(e.objectID)
	target, isTargetFound := member.campaignNPCAttackTarget(e.generation, e.objectID, source.TargetObjectID)
	if !isFound || !isTargetFound {
		runtime.registry.mutex.RUnlock()
		runtime.releaseActionGeneration(e.sessionKey, e.generation, e.objectID, e.actionGeneration)
		return nil, nil
	}
	now := runtime.now()
	target, err = runtime.registry.sampleNPCTargetLocked(member.zone, target, now)
	isSilenced := member.zone.NPCs().SilenceRemaining(e.objectID, now) > 0
	movementScale, attackSpeed := member.zone.NPCs().SlowProfile(e.objectID, now)
	_ = movementScale // Pursuit samples movement slow separately when advancing.
	runtime.registry.mutex.RUnlock()
	if err != nil {
		return nil, fmt.Errorf("nashiraTarget: %w", err)
	}
	toss, isTossFound := zonenpc.NashiraShadowTossProfile(source.Plan.NounName)
	if isTossFound && !isSilenced && source.NashiraTossReady(now) &&
		campaignNPCWithinStopDistance(source.Plan, target.Position, target.ActorFootprintRadius, toss) {
		packets, err := runtime.produceEnemyLob(e.packet, e.sessionKey, e.generation, e.objectID, e.timestamp)
		if err != nil {
			return nil, fmt.Errorf("nashiraToss: %w", err)
		}
		return packets, nil
	}
	swipe, isSwipeFound := zonenpc.NashiraSwipeProfile(source.Plan.NounName)
	if isSwipeFound && source.NashiraSwipeReady(now) {
		swipe = applyNPCSlowTiming(zonenpc.ApplyAffixTiming(swipe, source.Plan), attackSpeed)
		plan, err := zonenpc.PlanAttackWithProfile(source, target.ObjectID, target.Position, swipe, target.ActorFootprintRadius)
		if errors.Is(err, zonenpc.ErrControlTargetOutOfRange) {
			packets, pursuitErr := e.pursueNashira(source, target, swipe)
			if pursuitErr != nil {
				return nil, fmt.Errorf("nashiraSwipePursuit: %w", pursuitErr)
			}
			return packets, nil
		}
		if err != nil {
			return nil, fmt.Errorf("nashiraSwipePlan: %w", err)
		}
		plan.Profile = zonenpc.NashiraSwipeVariant(plan.Profile, member.zone.NPCRandom().Float64())
		packets, err := e.startNashiraSwipe(plan, now)
		if err != nil {
			return nil, fmt.Errorf("nashiraSwipe: %w", err)
		}
		return packets, nil
	}
	pose := swipe
	pose.AbilityName = "ShadowBossPose"
	pose.Range = 32
	if !campaignNPCWithinStopDistance(source.Plan, target.Position, target.ActorFootprintRadius, pose) {
		packets, err := e.pursueNashira(source, target, pose)
		if err != nil {
			return nil, fmt.Errorf("nashiraPosePursuit: %w", err)
		}
		return packets, nil
	}
	roll, err := sim.ScriptRandom(member.zone.NPCRandom(), 3)
	if err != nil {
		return nil, fmt.Errorf("nashiraPoseChoice: %w", err)
	}
	index := int(roll) - 1
	animation := [...]string{"shadowboss_pose1", "shadowboss_pose2", "shadowboss_pose3"}[index]
	duration := [...]time.Duration{2530 * time.Millisecond, 2900 * time.Millisecond, 2360 * time.Millisecond}[index]
	packet, err := npcraknet.AnimationState(e.objectID, animation, e.timestamp)
	if err != nil {
		return nil, fmt.Errorf("nashiraPosePacket: %w", err)
	}
	err = e.scheduleNashiraSelection(duration)
	if err != nil {
		return nil, fmt.Errorf("nashiraPose: %w", err)
	}
	return [][]byte{packet}, nil
}

func (e campaignNPCFirstActionStep) pursueNashira(source zonenpc.Snapshot, target zone.NPCTarget,
	profile zonenpc.ActionProfile) ([][]byte, error) {
	action, err := campaignNPCActionWithProfile(source.Plan, target.ObjectID, target.Position, profile, target.ActorFootprintRadius)
	if err != nil {
		return nil, fmt.Errorf("nashiraPursuitPlan: %w", err)
	}
	packets, err := npcraknet.Pursuit(action)
	if err != nil {
		return nil, fmt.Errorf("nashiraPursuitPackets: %w", err)
	}
	err = e.runtime.pursuit.schedule(e.packet, e.sessionKey, e.generation, e.objectID,
		e.timestamp, action.TargetPosition, action.Profile, e.resumeNashira)
	if err != nil {
		return nil, fmt.Errorf("nashiraPursuit: %w", err)
	}
	return packets, nil
}

func (e campaignNPCFirstActionStep) scheduleNashiraSelection(delay time.Duration) error {
	e.timestamp += uint64(delay / time.Millisecond)
	err := scheduleNPCProducer(e.runtime.registry, e.packet, delay, e.produce)
	if err != nil {
		return fmt.Errorf("nashiraSelection: %w", err)
	}
	return nil
}

func (e campaignNPCFirstActionStep) resumeNashira(timestamp uint64) ([][]byte, error) {
	e.timestamp = timestamp
	packets, err := e.produce()
	if err != nil {
		return nil, fmt.Errorf("nashiraResume: %w", err)
	}
	return packets, nil
}

func (e campaignNPCFirstActionStep) startNashiraSwipe(plan zonenpc.AttackPlan, startedAt time.Time) ([][]byte, error) {
	runtime := e.runtime
	packets, err := runtime.startNPCAttack(e.sessionKey, e.generation, plan, e.timestamp)
	if err != nil {
		return nil, fmt.Errorf("nashiraSwipeStart: %w", err)
	}
	if len(packets) == 0 {
		return nil, nil
	}
	hit := campaignNPCAttackSchedule{request: campaignNPCAttackRequest{
		runtime: runtime, packet: e.packet, sessionKey: e.sessionKey, generation: e.generation,
		objectID: e.objectID, timestamp: e.timestamp, kind: campaignNPCAttackMelee,
	}, plan: plan}
	release := e
	release.timestamp += uint64(plan.Profile.ReleaseDelay / time.Millisecond)
	cancel, err := scheduleNPCProducers(runtime.registry, e.packet, []raknet.ScheduledPacketProducer{
		{Delay: plan.Profile.HitDelay, Produce: hit.hit},
		{Delay: plan.Profile.ReleaseDelay, Produce: release.produce},
	})
	if err != nil {
		return nil, fmt.Errorf("nashiraSwipeSchedule: %w", err)
	}
	runtime.registry.mutex.RLock()
	member, isFound := runtime.registry.sessions[e.sessionKey]
	isPaid := isFound && member.isCampaignNPCSourceGenerationActive(e.generation, e.objectID, e.actionGeneration) &&
		member.zone.NPCs().PayNashiraCooldown(plan, startedAt)
	runtime.registry.mutex.RUnlock()
	if !isPaid {
		cancel()
		return nil, nil
	}
	return packets, nil
}
