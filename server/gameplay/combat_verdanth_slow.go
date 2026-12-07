package gameplay

import (
	"errors"
	"fmt"

	"github.com/darkspinnet/darkspin/server/raknet"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
)

// Build 103 modifier chunk 665 keeps one stack history per recipient. Its
// StackModifier callback increments both contributions and resets the duration
// even at the cap, using the rank of the active modifier.
func (e campaignNPCActionRuntime) applyVerdanthMeleeSlowLocked(
	packet raknet.Packet, sessionKey string, member *gameplayPeerSession,
	run *campaignNPCModifierRun, maximumStack uint32, timestamp uint64,
) ([][]byte, error) {
	record := run.record
	for _, existing := range member.campaignNPCModifiers {
		if existing == nil || existing.record.GUID != record.GUID ||
			existing.record.TargetObjectID != record.TargetObjectID || !existing.isActive() {
			continue
		}
		_, err := run.release(e.modifierPool)
		if err != nil {
			return nil, fmt.Errorf("slowSpareRelease: %w", err)
		}
		return e.refreshVerdanthMeleeSlowLocked(packet, sessionKey, member, existing, maximumStack, timestamp)
	}
	record.StackCount = 1
	record.AttackSpeed = record.MovementSpeedBuff
	run.record = record
	created, err := effectraknet.ModifierCreate(effectraknet.ModifierCreateRequest{
		SourceObjectID: record.SourceObjectID, TargetObjectID: record.TargetObjectID,
		ModifierID: record.GUID, InstanceID: record.InstanceID, StackCount: record.StackCount,
		Rank: record.Rank, Duration: record.Duration, Timestamp: timestamp,
	})
	if err != nil {
		_, releaseErr := run.release(e.modifierPool)
		return nil, fmt.Errorf("slowCreate: %w", errors.Join(err, releaseErr))
	}
	expiry := campaignNPCTimedModifierExpiryStep{runtime: e, sessionKey: sessionKey,
		generation: member.generation, targetObjectID: record.TargetObjectID, run: run, expiresAt: record.ExpiresAt}
	cancel, err := scheduleNPCProducers(e.registry, packet, []raknet.ScheduledPacketProducer{{Delay: record.Duration, Produce: expiry.produce}})
	if err != nil {
		_, releaseErr := run.release(e.modifierPool)
		return nil, fmt.Errorf("slowSchedule: %w", errors.Join(err, releaseErr))
	}
	err = member.trackCampaignNPCModifier(run)
	if err == nil {
		err = member.zone.Effect().Put(record)
		if err != nil {
			member.untrackCampaignNPCModifier(run)
		}
	}
	if err != nil {
		cancel()
		_, releaseErr := run.release(e.modifierPool)
		return nil, fmt.Errorf("slowAdmit: %w", errors.Join(err, releaseErr))
	}
	run.cancel = cancel
	run.create()
	e.registry.sessions[sessionKey] = *member
	return [][]byte{created}, nil
}

func (e campaignNPCActionRuntime) refreshVerdanthMeleeSlowLocked(
	packet raknet.Packet, sessionKey string, member *gameplayPeerSession,
	run *campaignNPCModifierRun, maximumStack uint32, timestamp uint64,
) ([][]byte, error) {
	record := run.record
	if record.StackCount < maximumStack {
		scale := float32(record.StackCount+1) / float32(record.StackCount)
		record.StackCount++
		record.MovementSpeedBuff *= scale
		record.AttackSpeed *= scale
	}
	record.ExpiresAt = e.now().Add(record.Duration)
	updated, err := raknet.MarshalApplication(raknet.ModifierUpdatedMessage{
		TargetID: record.TargetObjectID, InstanceID: record.InstanceID,
		StackCount: record.StackCount, StartMilliseconds: int64(timestamp),
	})
	if err != nil {
		return nil, fmt.Errorf("slowUpdate: %w", err)
	}
	expiry := campaignNPCTimedModifierExpiryStep{runtime: e, sessionKey: sessionKey,
		generation: member.generation, targetObjectID: record.TargetObjectID, run: run, expiresAt: record.ExpiresAt}
	cancel, err := scheduleNPCProducers(e.registry, packet, []raknet.ScheduledPacketProducer{{Delay: record.Duration, Produce: expiry.produce}})
	if err != nil {
		return nil, fmt.Errorf("slowRefreshSchedule: %w", err)
	}
	err = member.zone.Effect().Update(record)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("slowRefreshInventory: %w", err)
	}
	run.cancel()
	run.cancel = cancel
	run.record = record
	return [][]byte{updated}, nil
}
