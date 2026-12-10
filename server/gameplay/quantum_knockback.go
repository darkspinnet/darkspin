package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/zone"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

func quantumKnockbackPlan(sourceObjectID, targetObjectID uint32, source, target game.Vec3) zonenpc.AttackPlan {
	return zonenpc.AttackPlan{
		SourceObjectID: sourceObjectID, TargetObjectID: targetObjectID,
		SourcePosition: source, TargetPosition: target,
		Profile: zonenpc.ActionProfile{
			ModifierName:               quantumStateKnockbackModifier,
			ForcedMovementSpeed:        quantumStateKnockbackSpeed,
			ForcedMovementDistance:     quantumStateKnockbackDistance,
			ForcedMovementReactionName: "react_knockback",
		},
	}
}

type campaignQuantumKnockback struct {
	runtime          campaignNPCActionRuntime
	world            *zone.Zone
	targetID         uint32
	instanceID       uint32
	positionRevision uint64
	landingTime      uint64
	isCommitted      bool
}

func (e *campaignQuantumKnockback) land() {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	target, isFound := e.world.NPCs().LiveNPC(e.targetID)
	if !e.isCommitted || !isFound || target.PositionRevision != e.positionRevision {
		return
	}
	packet, err := npcraknet.ResetAnimation(e.targetID, e.landingTime)
	if err != nil {
		e.runtime.logger.Printf("Quantum State landing animation omitted target=%d: %v", e.targetID, err)
		return
	}
	e.runtime.registry.queueChannelRemovalsLocked(e.world, [][]byte{packet})
}

func (e *campaignQuantumKnockback) expire() {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	if !e.isCommitted {
		return
	}
	e.isCommitted = false
	packet, err := effectraknet.ModifierDelete(e.targetID, e.instanceID)
	if err != nil {
		e.runtime.logger.Printf("Quantum State deletion omitted target=%d: %v", e.targetID, err)
	} else {
		e.runtime.registry.queueChannelRemovalsLocked(e.world, [][]byte{packet})
	}
	err = e.runtime.modifierPool.Release(e.instanceID)
	if err != nil {
		e.runtime.logger.Printf("Quantum State modifier release failed instance=%d: %v", e.instanceID, err)
	}
}

func (e quantumStateReactionStep) produceKnockbackLocked(member *gameplayPeerSession) ([][]byte, error) {
	runtime := e.run.quantum.runtime.npc
	npc := member.zone.NPCs()
	now := runtime.now()
	target, isFound := npc.LiveNPC(e.targetObjectID)
	if !isFound {
		return nil, nil
	}
	isBlocked, isImmune := npc.TemplateKnockbackBlock(e.targetObjectID, now, member.binding.Mode == game.ModeChain)
	if isImmune || target.IsMutationKnockbackImmune() || target.IsTurtleActive || target.HasAffixModifier(surefootedNPCAffixModifierName) {
		runtime.registry.queueControlImmunityLocked(member, e.run.quantum.ownerObjectID, e.targetObjectID)
		return nil, nil
	}
	if isBlocked {
		return nil, nil
	}
	plan := quantumKnockbackPlan(e.run.quantum.ownerObjectID, e.targetObjectID, game.Vec3(member.playerPosition), target.Plan.Position)
	desired := knockbackDestination(plan.SourcePosition, plan.TargetPosition, quantumStateKnockbackDistance)
	destination, isReachable, err := zoneaction.NPCDirectMovementDestination(member.zone.Navigation(),
		plan.TargetPosition, desired, max(target.NavigationRadius(), float32(0.25)), target.Navigation)
	if err != nil {
		return nil, fmt.Errorf("quantumDestination: %w", err)
	}
	if !isReachable {
		return nil, nil
	}
	jump, isNativeJump := plan.Profile.NativeForcedJump()
	if !isNativeJump || runtime.timer == nil {
		return nil, errors.New("Quantum State jump authority unavailable")
	}
	packets, err := npcraknet.ForcedJump(plan, destination, e.timestamp, jump.ArcParameters)
	if err != nil {
		return nil, fmt.Errorf("quantumJump: %w", err)
	}
	interruption, err := runtime.registry.prepareCampaignNPCForcedMovementLocked(member, e.targetObjectID)
	if err != nil {
		return nil, fmt.Errorf("quantumInterrupt: %w", err)
	}
	travel := basicKnockbackTravel(plan, destination)
	duration := travel + jump.Outro
	instanceID, err := runtime.modifierPool.Allocate()
	if err != nil {
		return nil, fmt.Errorf("quantumAllocate: %w", err)
	}
	created, err := quantumStateModifierPacket(plan.SourceObjectID, plan.TargetObjectID,
		quantumStateKnockbackModifier, instanceID, duration, e.timestamp)
	if err != nil {
		releaseErr := runtime.modifierPool.Release(instanceID)
		return nil, fmt.Errorf("quantumCreate: %w", errors.Join(err, releaseErr))
	}
	run := &campaignQuantumKnockback{runtime: runtime, world: member.zone, targetID: e.targetObjectID,
		instanceID: instanceID, landingTime: e.timestamp + uint64(travel/time.Millisecond)}
	landCancel, err := runtime.timer.Schedule(max(travel, time.Millisecond), run.land)
	if err != nil || landCancel == nil {
		return nil, run.discard("quantumLandingSchedule", err, landCancel)
	}
	expiryCancel, err := runtime.timer.Schedule(duration, run.expire)
	if err != nil || expiryCancel == nil {
		return nil, run.discard("quantumExpirySchedule", err, landCancel, expiryCancel)
	}
	err = npc.SetPosition(e.targetObjectID, destination)
	if err != nil {
		return nil, run.discard("quantumMove", err, landCancel, expiryCancel)
	}
	runtime.registry.commitCampaignNPCForcedMovementLocked(e.run.quantum.sessionKey, member, interruption)
	npc.HoldForcedJump(e.targetObjectID, now.Add(duration))
	latest, isCurrent := npc.LiveNPC(e.targetObjectID)
	if isCurrent {
		run.positionRevision = latest.PositionRevision
	}
	run.isCommitted = true
	runtime.registry.sessions[e.run.quantum.sessionKey] = *member
	return append(append(interruption.packets, created), packets...), nil
}

func (e *campaignQuantumKnockback) discard(step string, cause error, cancellations ...func()) error {
	if cause == nil {
		cause = errors.New("Quantum State jump cancellation unavailable")
	}
	for _, cancel := range cancellations {
		if cancel != nil {
			cancel()
		}
	}
	err := e.runtime.modifierPool.Release(e.instanceID)
	return fmt.Errorf("%s: %w", step, errors.Join(cause, err))
}
