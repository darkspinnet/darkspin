package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

func (e campaignNPCActionRuntime) produceNashiraCombatPanic(
	packet raknet.Packet, sessionKey string, generation uint64, objectID uint32, timestamp uint64,
) ([][]byte, bool, error) {
	e.registry.mutex.RLock()
	session, isFound := e.registry.sessions[sessionKey]
	isNashira := false
	if isFound && session.isCampaignNPCSourceActive(generation, objectID) {
		source, isSourceFound := session.zone.NPCs().NPC(objectID)
		isNashira = isSourceFound && zonenpc.IsNashiraNoun(source.Plan.NounName)
	}
	e.registry.mutex.RUnlock()
	if !isNashira {
		return nil, false, nil
	}
	packets, isHandled, err := e.produceNashiraPanic(packet, sessionKey, generation, objectID, timestamp)
	if err != nil {
		return packets, isHandled, fmt.Errorf("combatPanic: %w", err)
	}
	return packets, isHandled, nil
}

type campaignNashiraFearStep struct {
	step      *campaignNashiraPanicStep
	plan      zonenpc.AttackPlan
	startedAt time.Time
	timestamp uint64
}

func (e campaignNashiraFearStep) produce() ([][]byte, error) {
	packets, err := e.hit()
	if err != nil {
		// A failed producer cancels the group's remaining release callback.
		e.step.runtime.releaseActionGeneration(e.step.sessionKey, e.step.generation, e.step.objectID, e.step.actionGeneration)
		return packets, fmt.Errorf("panicHit: %w", err)
	}
	return packets, nil
}

func (e campaignNashiraFearStep) hit() ([][]byte, error) {
	runtime := e.step.runtime
	runtime.registry.mutex.RLock()
	session, isFound := runtime.registry.sessions[e.step.sessionKey]
	now := runtime.now()
	if !isFound || !session.isCampaignNPCSourceGenerationActive(e.step.generation, e.step.objectID, e.step.actionGeneration) ||
		!session.isCampaignNPCActionActiveAt(e.step.generation, e.step.objectID, now) {
		runtime.registry.mutex.RUnlock()
		return nil, nil
	}
	source, isSourceFound := session.zone.NPCs().NPC(e.step.objectID)
	if !isSourceFound || source.ActionGeneration != e.step.actionGeneration {
		runtime.registry.mutex.RUnlock()
		return nil, nil
	}
	isNashira := e.plan.Profile.AbilityName == "CastShadowPanic"
	// InstantCast pays after the windup, before it validates the saved target.
	// The Corruptor's existing phase owns payment for its own Panic variant.
	if isNashira && !session.zone.NPCs().PayNashiraCooldown(e.plan, e.startedAt) {
		runtime.registry.mutex.RUnlock()
		return nil, nil
	}
	target, isTargetFound := session.campaignNPCAttackTarget(e.step.generation, e.step.objectID, e.plan.TargetObjectID)
	if !isTargetFound || (isNashira && runtime.isNPCTargetIntangibleLocked(&session, target, now)) {
		runtime.registry.mutex.RUnlock()
		if isNashira {
			// InstantCast returns before its release wait when ValidateTarget fails.
			packets, err := e.step.resumeAt(e.timestamp)
			if err != nil {
				return packets, fmt.Errorf("panicInvalidTarget: %w", err)
			}
			return packets, nil
		}
		return nil, nil
	}
	target, sampleErr := runtime.registry.sampleNPCTargetLocked(session.zone, target, now)
	runtime.registry.mutex.RUnlock()
	if sampleErr != nil {
		return nil, fmt.Errorf("panicImpactTarget: %w", sampleErr)
	}
	packets, err := runtime.applyCampaignNPCFear(e.step.packet,
		e.step.sessionKey, e.step.generation, source, target, e.plan.Profile, e.timestamp)
	if err != nil {
		return packets, fmt.Errorf("panicFear: %w", err)
	}
	if !isNashira {
		return packets, nil
	}
	// The build-103 callback discards nVector.scale's returned components
	// and adds the original caster-to-target direction to the target position.
	direction := target.Position.Sub(source.Plan.Position)
	if length := direction.Length(); length > 0 {
		direction = direction.Scale(1 / length)
	}
	ghost, err := raknet.MarshalApplication(raknet.PositionedEffectMessage{
		Asset: util.HashID("ShadowPanicGhost.ServerEventDef"), Position: raknet.Vector3(target.Position.Add(direction)),
	})
	if err != nil {
		return packets, fmt.Errorf("panicGhost: %w", err)
	}
	return append(packets, ghost), nil
}
