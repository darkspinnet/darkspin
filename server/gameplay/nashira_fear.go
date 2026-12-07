package gameplay

import (
	"fmt"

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
	step           campaignNashiraPanicStep
	profile        zonenpc.ActionProfile
	targetObjectID uint32
}

func (e campaignNashiraFearStep) produce() ([][]byte, error) {
	runtime := e.step.runtime
	runtime.registry.mutex.RLock()
	session, isFound := runtime.registry.sessions[e.step.sessionKey]
	if !isFound || !session.isCampaignNPCAttackGenerationActiveAt(e.step.generation, e.step.objectID,
		e.targetObjectID, e.step.actionGeneration, runtime.now()) {
		runtime.registry.mutex.RUnlock()
		return nil, nil
	}
	source, isSourceFound := session.zone.NPCs().NPC(e.step.objectID)
	if !isSourceFound || source.ActionGeneration != e.step.actionGeneration {
		runtime.registry.mutex.RUnlock()
		return nil, nil
	}
	target, isTargetFound := session.campaignNPCTarget(e.step.generation, e.targetObjectID)
	target, sampleErr := runtime.registry.sampleNPCTargetLocked(session.zone, target, runtime.now())
	runtime.registry.mutex.RUnlock()
	if sampleErr != nil {
		return nil, fmt.Errorf("panicImpactTarget: %w", sampleErr)
	}
	if !isTargetFound {
		return nil, nil
	}
	packets, err := runtime.applyCampaignNPCFear(e.step.packet,
		e.step.sessionKey, e.step.generation, source, target, e.profile, e.step.timestamp)
	if err != nil {
		return packets, fmt.Errorf("panicFear: %w", err)
	}
	if e.profile.AbilityName != "CastShadowPanic" {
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
