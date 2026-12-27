package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	zoneeffect "github.com/darkspinnet/darkspin/server/zone/effect"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const exhaustedModifierID = 0x9c5f36ba

func (r campaignNPCActionRuntime) applyNPCExhaustion(packet raknet.Packet, sessionKey string,
	generation uint64, plan zonenpc.AttackPlan, timestamp uint64,
) ([][]byte, bool, error) {
	sourceObjectID := plan.SourceObjectID
	r.registry.mutex.Lock()
	defer r.registry.mutex.Unlock()
	member, isFound := r.registry.sessions[sessionKey]
	if !isFound || !member.isCampaignNPCSourceGenerationActive(generation, sourceObjectID, plan.ActionGeneration) {
		return nil, false, nil
	}
	npc := member.zone.NPCs()
	source, isFound := npc.NPC(sourceObjectID)
	now := r.now()
	if !isFound || source.ControlImmunity(now).Sleep > 0 {
		return nil, false, nil
	}
	rank := plan.Profile.AbilityRank
	if rank <= 0 {
		rank = zonenpc.EffectiveNPCRank(source.Plan)
	}
	duration := [...]time.Duration{8 * time.Second, 4 * time.Second, 2 * time.Second}[min(rank, 3)-1]
	duration = zonenpc.CrowdControlDuration(source.Plan, duration)
	expiresAt := now.Add(duration)
	run, err := newCampaignNPCModifierRun(r.modifierPool)
	if err != nil {
		return nil, false, fmt.Errorf("exhaustionAllocate: %w", err)
	}
	run.record = zoneeffect.Modifier{
		InstanceID: run.instanceID, GUID: exhaustedModifierID, Rank: uint32(rank),
		SourceObjectID: sourceObjectID, TargetObjectID: sourceObjectID, InitiatorObject: sourceObjectID,
		Duration: duration, ExpiresAt: expiresAt, Kind: zoneeffect.ModifierKindDebuff, StackCount: 1,
	}
	createPacket, err := effectraknet.ModifierCreate(effectraknet.ModifierCreateRequest{
		SourceObjectID: sourceObjectID, TargetObjectID: sourceObjectID, ModifierID: exhaustedModifierID,
		InstanceID: run.instanceID, Rank: run.record.Rank, Duration: duration, Timestamp: timestamp,
	})
	if err != nil {
		return nil, false, fmt.Errorf("exhaustionPacket: %w", r.rollbackNPCExhaustion(&member, run, err))
	}
	if !npc.AdmitExhaustionModifier(sourceObjectID, run.instanceID, now, expiresAt) {
		err = r.rollbackNPCExhaustion(&member, run, nil)
		if err != nil {
			return nil, false, fmt.Errorf("exhaustionRejected: %w", err)
		}
		return nil, false, nil
	}
	run.exhaustionNPC = npc
	err = member.trackCampaignNPCModifier(run)
	if err != nil {
		return nil, false, fmt.Errorf("exhaustionTrack: %w", r.rollbackNPCExhaustion(&member, run, err))
	}
	err = member.zone.Effect().Put(run.record)
	if err != nil {
		return nil, false, fmt.Errorf("exhaustionRetain: %w", r.rollbackNPCExhaustion(&member, run, err))
	}
	step := campaignNPCTimedModifierExpiryStep{
		runtime: r, sessionKey: sessionKey, generation: generation,
		targetObjectID: sourceObjectID, run: run, expiresAt: expiresAt,
	}
	cancel, err := scheduleNPCProducers(r.registry, packet, []raknet.ScheduledPacketProducer{{
		Delay: duration, Produce: step.produce,
	}})
	if err != nil {
		member.zone.Effect().Remove(run.instanceID)
		return nil, false, fmt.Errorf("exhaustionExpiry: %w", r.rollbackNPCExhaustion(&member, run, err))
	}
	run.cancel = cancel
	run.create()
	r.registry.sessions[sessionKey] = member
	return [][]byte{createPacket}, true, nil
}

func (r campaignNPCActionRuntime) rollbackNPCExhaustion(member *gameplayPeerSession, run *campaignNPCModifierRun, cause error) error {
	member.untrackCampaignNPCModifier(run)
	isCreated, err := run.release(r.modifierPool)
	if isCreated {
		cause = errors.Join(cause, errors.New("unpublished exhaustion marked created"))
	}
	combinedErr := errors.Join(cause, err)
	if combinedErr != nil {
		return fmt.Errorf("exhaustionRollback: %w", combinedErr)
	}
	return nil
}
