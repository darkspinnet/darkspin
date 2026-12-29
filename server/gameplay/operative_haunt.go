package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

func (e operativeCageSchedule) beginSupportChannel(producer *operativeCageProducer) ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	member, isCurrent := e.currentLocked()
	isContinuing := isCurrent && !e.state.isComplete && member.isCampaignNPCActionActiveAt(e.generation, e.state.plan.SourceObjectID, e.runtime.now())
	isTargetAlive := false
	isHaunt := e.state.plan.Profile.AbilityName == "NocturnaSpecialHauntLockdown"
	if isCurrent {
		target, isTargetFound := member.campaignNPCTarget(e.generation, e.state.plan.TargetObjectID)
		isTargetAlive = isTargetFound && target.HitPoint > 0
		if isHaunt && e.state.isHauntSnared && isTargetAlive {
			// Build 103 chunk 365 checks lockdownRange once, at the end of the wind-up.
			enemy, isEnemyFound := member.zone.NPCs().NPC(e.state.plan.SourceObjectID)
			isContinuing = isContinuing && isEnemyFound &&
				campaignNPCSurfaceDistance(enemy.Plan, target.Position, target.ActorFootprintRadius) < 8
		}
	}
	isContinuing = isContinuing && isTargetAlive
	e.runtime.registry.mutex.RUnlock()
	if !isContinuing {
		if isHaunt && !e.state.isHauntSnared && !isTargetAlive {
			e.runtime.registry.mutex.Lock()
			e.state.isCooldownRemoved = true
			e.runtime.registry.mutex.Unlock()
		}
		return e.finish(producer)
	}
	if e.state.plan.Profile.AbilityName == "FireStream" {
		return e.tickFire(producer)
	}
	if isHaunt && !e.state.isHauntSnared {
		plan := e.state.plan
		plan.Profile.ModifierName = "NocturnaSpecialHaunt_Snare"
		plan.Profile.ModifierDuration = 2 * time.Second
		plan.Profile.MovementSpeedBuff = -0.8999999761581421
		packets, err := e.runtime.applyCampaignNPCTimedModifier(e.packet, e.sessionKey, e.generation, plan, e.timestamp+300)
		if err != nil {
			return e.fail("hauntSnare", err, packets)
		}
		e.runtime.registry.mutex.Lock()
		e.state.isHauntSnared = true
		e.runtime.registry.mutex.Unlock()
		// Chunk 365 starts the victim's web with the snare, before the
		// range check that decides whether the lockdown succeeds.
		webPackets, webErr := e.attachSupportEffects()
		if webErr != nil && e.runtime.logger != nil {
			e.runtime.logger.Printf("Haunt web omitted target=%d: %v", plan.TargetObjectID, webErr)
		}
		packets = append(packets, webPackets...)
		producer.nextStep = operativeCageBegin
		producer.nextDelay = 1700 * time.Millisecond
		return packets, nil
	}
	bindDelay := e.state.plan.Profile.HitDelay
	if isHaunt {
		// Chunk365 separates the .3-second snare from its two-second lockdown.
		bindDelay = 2 * time.Second
	}
	packets, err := e.runtime.applyCampaignNPCTimedModifier(e.packet, e.sessionKey, e.generation, e.state.plan, e.timestamp+uint64(bindDelay/time.Millisecond))
	if err != nil {
		return e.fail("agentCageBind", err, packets)
	}
	e.runtime.registry.mutex.RLock()
	member, isCurrent = e.currentLocked()
	isBound := isCurrent && e.state.run != nil && e.state.run.isActive()
	e.runtime.registry.mutex.RUnlock()
	if !isBound {
		return e.finish(producer)
	}
	_ = member
	// The two channels have distinct intros: Haunt2.333s, LightningPet.466667s.
	animation, err := npcraknet.AnimationState(e.state.plan.SourceObjectID, e.state.plan.Profile.LoopAnimationName, e.timestamp+uint64(e.state.plan.Profile.ReleaseDelay/time.Millisecond))
	if err != nil {
		return e.fail("agentChannelLoop", err, packets)
	}
	if !isHaunt {
		effectPackets, effectErr := e.attachSupportEffects()
		if effectErr != nil {
			return e.fail("supportChannelEffect", effectErr, packets)
		}
		packets = append(packets, effectPackets...)
	}
	packets = append(packets, animation)
	producer.nextStep = operativeCageTick
	producer.nextDelay = operativeChannelStep
	if isHaunt {
		producer.nextDelay = 1200 * time.Millisecond
	}
	return packets, nil
}

func (e operativeCageSchedule) tickHaunt(producer *operativeCageProducer) ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	member, isCurrent := e.currentLocked()
	isContinuing := isCurrent && !e.state.isComplete && e.runtime.registry.isOperativeChannelLocked(member, e.state.plan.SourceObjectID, e.state.plan.TargetObjectID)
	if !isContinuing {
		e.runtime.registry.mutex.Unlock()
		return e.finish(producer)
	}
	e.state.hauntLoopCount++
	e.state.elapsed = 2900*time.Millisecond + time.Duration(e.state.hauntLoopCount-1)*e.state.plan.Profile.TickDuration
	e.runtime.registry.mutex.Unlock()
	packets, err := e.damage()
	if err != nil {
		return e.fail("hauntPulse", err, packets)
	}
	producer.nextStep = operativeCageTick
	producer.nextDelay = e.state.plan.Profile.TickDuration
	return packets, nil
}

func (e operativeCageSchedule) healHauntAlliesLocked(member gameplayPeerSession, damage float32) ([][]byte, error) {
	source, isSourceFound := member.zone.NPCs().NPC(e.state.plan.SourceObjectID)
	if !isSourceFound || damage <= 0 {
		return nil, nil
	}
	var packets [][]byte
	for _, ally := range member.zone.NPCs().LiveSnapshots() {
		if ally.Plan.ObjectID == source.Plan.ObjectID || ally.Plan.Position.Sub(source.Plan.Position).Length() > 10 {
			continue
		}
		healed, amount, err := member.zone.NPCs().Heal(ally.Plan.ObjectID, damage)
		if err != nil {
			return nil, fmt.Errorf("hauntAllyHeal: %w", err)
		}
		if amount <= 0 {
			continue
		}
		healPackets, err := npcraknet.HealDelta(ally.Plan.ObjectID, healed, amount)
		if err != nil {
			return nil, fmt.Errorf("hauntAllyHealMarshal: %w", err)
		}
		packets = append(packets, healPackets...)
	}
	return packets, nil
}

func revealHauntLocked(member gameplayPeerSession, objectID uint32) ([][]byte, error) {
	revealErr := member.zone.NPCs().RevealHaunt(objectID)
	if revealErr != nil {
		return nil, fmt.Errorf("hauntRevealWorld: %w", revealErr)
	}
	statePacket, err := npcraknet.StealthState(objectID, 0)
	if err != nil {
		return nil, fmt.Errorf("hauntRevealState: %w", err)
	}
	effectPacket, err := raknet.MarshalApplication(raknet.ObjectEffectMessage{Asset: util.HashID("shadow_stealther_minion_smoke_effect.ServerEventDef"), ObjectID: objectID, AttackerID: objectID})
	if err != nil {
		return nil, fmt.Errorf("hauntRevealEffect: %w", err)
	}
	return [][]byte{statePacket, effectPacket}, nil
}
