package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

type campaignNPCOozeGrowthRun struct {
	modifier *campaignNPCModifierRun
}

type campaignNPCOozeGrowthSchedule struct {
	runtime          campaignNPCActionRuntime
	packet           raknet.Packet
	sessionKey       string
	generation       uint64
	actionGeneration uint64
	sourceObjectID   uint32
	targetObjectID   uint32
	timestamp        uint64
	profile          zonenpc.ActionProfile
}

func (e campaignNPCOozeGrowthSchedule) hit() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation &&
		peerSession.isCampaignNPCSourceGenerationActive(
			e.generation, e.sourceObjectID, e.actionGeneration,
		) &&
		peerSession.zone != nil && peerSession.zone.NPCs() != nil
	if !isCurrent {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	if peerSession.campaignNPCOozeGrowths == nil {
		peerSession.campaignNPCOozeGrowths =
			make(map[uint32]*campaignNPCOozeGrowthRun)
	}
	run := peerSession.campaignNPCOozeGrowths[e.targetObjectID]
	isNew := run == nil
	if isNew {
		modifier, err := newCampaignNPCModifierRun(e.runtime.modifierPool)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("oozeGrowthModifier: %w", err)
		}
		run = &campaignNPCOozeGrowthRun{modifier: modifier}
		err = peerSession.trackCampaignNPCModifier(modifier)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			_, _ = modifier.release(e.runtime.modifierPool)
			return nil, fmt.Errorf("oozeGrowthTrack: %w", err)
		}
	}
	result, err := peerSession.zone.NPCs().ApplyOozeGrowth(
		e.sourceObjectID, e.targetObjectID,
	)
	if err != nil {
		if isNew {
			peerSession.untrackCampaignNPCModifier(run.modifier)
			_, _ = run.modifier.release(e.runtime.modifierPool)
		}
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	modifierPacket, err := raknet.MarshalApplication(raknet.ModifierCreatedMessage{
		TargetID: e.targetObjectID, ModifierGUID: util.HashID(e.profile.ModifierName),
		InstanceID: run.modifier.instanceID, DurationMilliseconds: 0,
		StackCount:        result.StackCount,
		StartMilliseconds: e.timestamp + uint64(e.profile.HitDelay/time.Millisecond),
		NPCAffixAssetID:   0,
	})
	if err != nil {
		if isNew {
			peerSession.untrackCampaignNPCModifier(run.modifier)
			_, _ = run.modifier.release(e.runtime.modifierPool)
		}
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("oozeGrowthMarshal: %w", err)
	}
	peerSession.campaignNPCOozeGrowths[e.targetObjectID] = run
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	if isNew {
		run.modifier.create()
	}
	packets := [][]byte{modifierPacket}
	bodyScaleBonus := 0.1 * float32(result.StackCount)
	targetPlan := result.Target.Plan
	bodyScalePacket, bodyScaleErr := raknet.MarshalApplication(
		raknet.AttributeDataUpdateMessage{
			ObjectID: e.targetObjectID,
			Value: map[uint8]float32{
				uint8(game.AttributeBodyScale): targetPlan.BodyScaleAttribute(bodyScaleBonus),
			},
		},
	)
	if bodyScaleErr != nil {
		e.runtime.logger.Printf(
			"RakNet campaign ooze body scale omitted target=%d: %v",
			e.targetObjectID, bodyScaleErr,
		)
	} else {
		packets = append(packets, bodyScalePacket)
	}
	if result.HealedAmount > 0 {
		objectiveErr := peerSession.zone.RecordNPCHeal(
			peerSession.zone.Context(), e.sourceObjectID,
			e.targetObjectID, result.HealedAmount,
		)
		if objectiveErr != nil {
			e.runtime.logger.Printf(
				"RakNet campaign ooze heal objective omitted source=%d target=%d: %v",
				e.sourceObjectID, e.targetObjectID, objectiveErr,
			)
		}
		healPackets, healErr := npcraknet.HealDelta(
			e.sourceObjectID, result.Target, result.HealedAmount,
		)
		if healErr != nil {
			e.runtime.logger.Printf(
				"RakNet campaign ooze heal presentation omitted source=%d target=%d: %v",
				e.sourceObjectID, e.targetObjectID, healErr,
			)
			return packets, nil
		}
		packets = append(healPackets, packets...)
	}
	return packets, nil
}

func (e campaignNPCOozeGrowthSchedule) next() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceGenerationActive(
		e.generation, e.sourceObjectID, e.actionGeneration,
	)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	timestamp := e.timestamp + uint64(e.profile.ReleaseDelay/time.Millisecond)
	packets, err := e.runtime.produceEnemyMelee(
		e.packet, e.sessionKey, e.generation, e.sourceObjectID, timestamp,
	)
	if err != nil {
		e.runtime.releaseActionGeneration(
			e.sessionKey, e.generation, e.sourceObjectID, e.actionGeneration,
		)
		return nil, fmt.Errorf("oozeGrowthNext: %w", err)
	}
	return packets, nil
}

func (r campaignNPCActionRuntime) produceVerdanthBasicOozeGrowth(
	packet raknet.Packet, sessionKey string, generation uint64,
	source zonenpc.Snapshot, timestamp uint64,
) ([][]byte, bool, error) {
	profile, isProfileFound := zonenpc.VerdanthBasicOozeGrowProfile(
		source.Plan.NounName,
	)
	if !isProfileFound {
		return nil, false, nil
	}
	profile = zonenpc.ApplyAffixTiming(profile, source.Plan)
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		peerSession.isCampaignNPCSourceGenerationActive(
			generation, source.Plan.ObjectID, source.ActionGeneration,
		) &&
		peerSession.zone != nil && peerSession.zone.NPCs() != nil
	if !isCurrent {
		r.registry.mutex.RUnlock()
		return nil, true, nil
	}
	npcSession := peerSession.zone.NPCs()
	now := r.now()
	if !peerSession.isCampaignNPCActionActiveAt(generation, source.Plan.ObjectID, now) ||
		npcSession.SilenceRemaining(source.Plan.ObjectID, now) > 0 {
		r.registry.mutex.RUnlock()
		return nil, false, nil
	}
	actor, isActorFound := npcSession.OozeGrowthTarget(source.Plan.ObjectID)
	if !isActorFound || !actor.IsOozeGrowthReady(timestamp) {
		r.registry.mutex.RUnlock()
		return nil, false, nil
	}
	schedule := campaignNPCOozeGrowthSchedule{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, sourceObjectID: actor.Plan.ObjectID,
		actionGeneration: actor.ActionGeneration,
		targetObjectID:   actor.Plan.ObjectID, timestamp: timestamp,
		profile: profile,
	}
	retreat, isRetreat, err := schedule.planRetreat(peerSession.zone, actor, now)
	r.registry.mutex.RUnlock()
	if err != nil {
		return nil, true, fmt.Errorf("oozeRetreatPlan: %w", err)
	}
	var packets [][]byte
	var cancel raknet.CancelSchedule
	if isRetreat {
		packets, cancel, err = retreat.start()
	} else {
		packets, cancel, err = schedule.start(actor.Plan.Position)
	}
	if err != nil {
		r.releaseActionGeneration(sessionKey, generation, actor.Plan.ObjectID, actor.ActionGeneration)
		return nil, true, fmt.Errorf("oozeGrowthSchedule: %w", err)
	}
	if !npcSession.CommitOozeGrowthAction(actor, timestamp) {
		cancel()
		r.releaseActionGeneration(sessionKey, generation, actor.Plan.ObjectID, actor.ActionGeneration)
		return nil, true, nil
	}
	return packets, true, nil
}

func (e campaignNPCOozeGrowthSchedule) start(position game.Vec3) ([][]byte, raknet.CancelSchedule, error) {
	packets, err := npcraknet.OozeGrowthCast(e.sourceObjectID, e.targetObjectID, position, e.profile, e.timestamp)
	if err != nil {
		return nil, nil, fmt.Errorf("oozeGrowthCast: %w", err)
	}
	cancel, err := scheduleNPCProducers(e.runtime.registry, e.packet, []raknet.ScheduledPacketProducer{
		{Delay: e.profile.HitDelay, Produce: e.hit},
		{Delay: e.profile.ReleaseDelay, Produce: e.next},
	})
	if err != nil {
		return nil, nil, fmt.Errorf("oozeGrowthTicks: %w", err)
	}
	return packets, cancel, nil
}

func (r campaignNPCActionRuntime) stopOozeGrowth(
	sessionKey string, generation uint64, objectID uint32,
) ([][]byte, error) {
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation
	var run *campaignNPCOozeGrowthRun
	if isCurrent {
		run = peerSession.campaignNPCOozeGrowths[objectID]
	}
	if run != nil {
		delete(peerSession.campaignNPCOozeGrowths, objectID)
		peerSession.untrackCampaignNPCModifier(run.modifier)
		r.registry.sessions[sessionKey] = peerSession
	}
	r.registry.mutex.Unlock()
	if run == nil {
		return nil, nil
	}
	isCreated, err := run.modifier.release(r.modifierPool)
	if err != nil {
		return nil, fmt.Errorf("oozeGrowthRelease: %w", err)
	}
	if !isCreated {
		return nil, nil
	}
	packet, err := raknet.MarshalApplication(raknet.ModifierDeletedMessage{
		TargetID: objectID, InstanceID: run.modifier.instanceID,
	})
	if err != nil {
		return nil, fmt.Errorf("oozeGrowthDelete: %w", err)
	}
	return [][]byte{packet}, nil
}
