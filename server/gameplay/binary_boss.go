package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	zoneeffect "github.com/darkspinnet/darkspin/server/zone/effect"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

const binaryBossDisplacementModifier = "PushPullBossModifier"
const binaryBossDisplacementDuration = 1600 * time.Millisecond
const binaryBossPullEffect = "binary_sentinel_pull_attractor.ServerEventDef"

type binaryBossDisplacement struct {
	runtime          campaignDamageRuntime
	world            *zone.Zone
	run              *campaignNPCModifierRun
	effects          *channelEffects
	positionRevision uint64
	resetTimestamp   uint64
	deletePacket     []byte
}

func (e *binaryBossDisplacement) clear() {
	if e != nil {
		e.world.NPCs().ClearBinaryBossDisplacement(e.run.record.TargetObjectID, e.run.instanceID)
		e.effects.Retire()
	}
}

func (e *binaryBossDisplacement) expire() {
	registry := e.runtime.registry
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	if !e.run.isActive() {
		return
	}
	targetID := e.run.record.TargetObjectID
	packets := [][]byte{e.deletePacket}
	target, isFound := e.world.NPCs().LiveNPC(targetID)
	if isFound && target.PositionRevision == e.positionRevision {
		packet, err := npcraknet.ResetAnimation(targetID, e.resetTimestamp)
		if err != nil {
			e.runtime.logger.Printf("Binary boss displacement reset omitted target=%d: %v", targetID, err)
		} else {
			packets = append(packets, packet)
		}
	}
	registry.queueChannelRemovalsLocked(e.world, packets)
	for key, owner := range registry.sessions {
		if owner.zone == e.world {
			owner.untrackCampaignNPCModifier(e.run)
			registry.sessions[key] = owner
		}
	}
	for _, retained := range registry.retainedSessions {
		if retained.peerSession.zone == e.world {
			retained.peerSession.untrackCampaignNPCModifier(e.run)
		}
	}
	e.world.Effect().Remove(e.run.instanceID)
	isCreated, err := e.run.release(e.runtime.npc.modifierPool)
	if err != nil {
		e.runtime.logger.Printf("Binary boss displacement release failed target=%d instance=%d: %v", targetID, e.run.instanceID, err)
	}
	if isCreated {
		registry.commitChannelRemovalsLocked()
	}
}

func (e campaignDamageRuntime) applyBinaryBossDisplacementLocked(sessionKey string, member *gameplayPeerSession,
	sourceID uint32, sourcePosition game.Vec3, target zonenpc.Snapshot, timestamp uint64, isPull bool,
) error {
	now := e.npc.now()
	world := member.zone
	targetID := target.Plan.ObjectID
	isChain := member.binding.Mode == game.ModeChain
	if target.IsIntangibleAt(now) || world.NPCs().RootRemaining(targetID, now) > 0 ||
		world.NPCs().BanishRemaining(targetID, now) > 0 {
		return nil
	}
	if isPull {
		if target.IsBinaryBossPullImmune(now, isChain) {
			e.registry.queueControlImmunityLocked(member, sourceID, targetID)
			return nil
		}
	} else {
		isBlocked, isImmune := world.NPCs().TemplateKnockbackBlock(targetID, now, isChain)
		if isBlocked {
			if isImmune {
				e.registry.queueControlImmunityLocked(member, sourceID, targetID)
			}
			return nil
		}
	}
	if e.registry.timer == nil {
		return errors.New("Binary boss displacement timer unavailable")
	}
	direction := sourcePosition.Sub(target.Plan.Position)
	isFacingSource := direction.X*target.Facing.X+direction.Y*target.Facing.Y > 0
	animation := "cry_el_boss_stepback"
	if isPull == isFacingSource {
		animation = "cry_el_boss_stepforward"
	}
	animationPacket, err := npcraknet.AnimationState(targetID, animation, timestamp)
	if err != nil {
		return fmt.Errorf("binaryBossAnimation: %w", err)
	}
	run, err := newCampaignNPCModifierRun(e.npc.modifierPool)
	if err != nil {
		return fmt.Errorf("binaryBossAllocate: %w", err)
	}
	expiresAt := now.Add(binaryBossDisplacementDuration)
	run.record = zoneeffect.Modifier{InstanceID: run.instanceID, GUID: util.HashID(binaryBossDisplacementModifier),
		SourceObjectID: sourceID, TargetObjectID: targetID, InitiatorObject: sourceID, Rank: 1,
		Kind: zoneeffect.ModifierKindBuff, Duration: binaryBossDisplacementDuration, ExpiresAt: expiresAt, StackCount: 1}
	displacement := &binaryBossDisplacement{runtime: e, world: world, run: run,
		positionRevision: target.PositionRevision, resetTimestamp: timestamp + uint64(binaryBossDisplacementDuration/time.Millisecond)}
	run.binaryDisplacement = displacement
	err = e.commitBinaryBossDisplacementLocked(sessionKey, member, displacement, animationPacket, timestamp, isPull)
	if err != nil {
		e.rejectHeroPull(run, run.cancel)
		return fmt.Errorf("binaryBossCommit: %w", err)
	}
	return nil
}

func (e campaignDamageRuntime) commitBinaryBossDisplacementLocked(sessionKey string, member *gameplayPeerSession,
	displacement *binaryBossDisplacement, animationPacket []byte, timestamp uint64, isPull bool,
) error {
	run := displacement.run
	record := run.record
	admission := campaignAbilityCommandRuntime{registry: e.registry, modifierPool: e.npc.modifierPool, logger: e.logger}
	replacements, err := admission.prepareNativeUniqueReplacementsLocked(member, run)
	if err != nil {
		return fmt.Errorf("binaryBossReplacements: %w", err)
	}
	createPacket, err := effectraknet.ModifierCreate(effectraknet.ModifierCreateRequest{
		SourceObjectID: record.SourceObjectID, TargetObjectID: record.TargetObjectID, ModifierID: record.GUID,
		InstanceID: record.InstanceID, Duration: record.Duration, Timestamp: timestamp, IsBound: true,
	})
	if err != nil {
		return fmt.Errorf("binaryBossCreate: %w", err)
	}
	displacement.deletePacket, err = effectraknet.ModifierDelete(record.TargetObjectID, run.instanceID)
	if err != nil {
		return fmt.Errorf("binaryBossDelete: %w", err)
	}
	cancel, err := e.registry.timer.Schedule(record.Duration, displacement.expire)
	if err != nil {
		if cancel != nil {
			cancel()
		}
		return fmt.Errorf("binaryBossExpiry: %w", err)
	}
	if cancel == nil {
		return errors.New("Binary boss expiry cancellation unavailable")
	}
	run.cancel = cancel
	err = member.trackCampaignNPCModifier(run)
	if err != nil {
		return fmt.Errorf("binaryBossTrack: %w", err)
	}
	err = member.zone.Effect().Put(record)
	if err != nil {
		member.untrackCampaignNPCModifier(run)
		return fmt.Errorf("binaryBossInventory: %w", err)
	}
	npc := member.zone.NPCs()
	if !npc.BeginBinaryBossDisplacement(record.TargetObjectID, run.instanceID, record.ExpiresAt) || !run.create() {
		member.zone.Effect().Remove(run.instanceID)
		member.untrackCampaignNPCModifier(run)
		return errors.New("Binary boss target unavailable")
	}
	npc.ResetAction(record.TargetObjectID)
	deletes := admission.commitNativeUniqueReplacementsLocked(sessionKey, member, replacements)
	packets := append(deletes, createPacket, animationPacket)
	e.queueHeroPullPacketsLocked(sessionKey, member, packets)
	e.registry.sessions[sessionKey] = *member
	e.registry.commitChannelRemovalsLocked()
	if isPull {
		displacement.publishAttractorLocked()
		*member = e.registry.sessions[sessionKey]
	}
	return nil
}

func (e *binaryBossDisplacement) publishAttractorLocked() {
	record := e.run.record
	registry := e.runtime.registry
	effects, err := registry.allocateChannelEffectsLocked(e.world, e.runtime.effectPool, []uint32{record.TargetObjectID})
	if err != nil {
		e.runtime.logger.Printf("Binary boss pull attractor omitted target=%d: %v", record.TargetObjectID, err)
		return
	}
	slot := effects.Slots()[0].slot
	packet, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{Slot: slot + 1, ObjectID: record.TargetObjectID,
		SecondaryObjectID: record.SourceObjectID, Asset: util.HashID(binaryBossPullEffect), IsForceAttached: true})
	if err == nil {
		err = registry.publishChannelEffectsLocked(effects, [][]byte{packet})
	}
	if err != nil {
		effects.Retire()
		registry.commitChannelRemovalsLocked()
		e.runtime.logger.Printf("Binary boss pull attractor omitted target=%d: %v", record.TargetObjectID, err)
		return
	}
	e.effects = effects
}
