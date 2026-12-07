package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

type campaignPackCowerSchedule struct {
	runtime          campaignNPCActionRuntime
	packet           raknet.Packet
	sessionKey       string
	generation       uint64
	objectID         uint32
	actionGeneration uint64
	timestamp        uint64
}

func (e campaignPackCowerSchedule) next() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && member.isCampaignNPCSourceGenerationActive(e.generation, e.objectID, e.actionGeneration)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	if e.runtime.finishScenarioNPCManualAction(e.sessionKey, e.generation,
		e.objectID, e.actionGeneration) {
		return nil, nil
	}
	packets, err := e.runtime.produceEnemyMelee(
		e.packet, e.sessionKey, e.generation, e.objectID, e.timestamp,
	)
	if err != nil {
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.objectID, e.actionGeneration)
		return nil, fmt.Errorf("packCowerNext: %w", err)
	}
	return packets, nil
}

func (r campaignNPCActionRuntime) producePackMeleeCower(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, bool, error) {
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceActive(
		generation, objectID,
	)
	if !isCurrent {
		r.registry.mutex.RUnlock()
		return nil, false, nil
	}
	npcSession := peerSession.zone.NPCs()
	source, isSourceFound := npcSession.NPC(objectID)
	isPackMelee := isSourceFound && campaignDifficultyNounFamily(
		source.Plan.NounName,
	) == "zelembasicpackmelee"
	if !isPackMelee || npcSession.HasLivingAlly(objectID, 20) {
		r.registry.mutex.RUnlock()
		return nil, false, nil
	}
	acceptedAt := r.now()
	if !npcSession.TryBeginPackCower(objectID, source.ActionGeneration, acceptedAt) {
		r.registry.mutex.RUnlock()
		return nil, false, nil
	}
	cowerDuration := time.Duration(4-zonenpc.EffectiveNPCRank(source.Plan)) * time.Second
	r.registry.mutex.RUnlock()
	profile := zonenpc.ActionProfile{
		Family: zonenpc.ActionMelee, AbilityName: "ZelemBasicPackMeleeCower",
		AnimationName: "zlm_minn_sp_01_cower", ReleaseDelay: cowerDuration,
	}
	plan := zonenpc.AttackPlan{
		ActionGeneration: source.ActionGeneration,
		SourceObjectID:   objectID, TargetObjectID: objectID,
		SourcePosition: source.Plan.Position, TargetPosition: source.Plan.Position,
		Profile: profile,
	}
	packets, err := r.startNPCAttack(sessionKey, generation, plan, timestamp)
	if err != nil {
		npcSession.RollbackPackCower(objectID, acceptedAt)
		return nil, true, fmt.Errorf("packCowerStart: %w", err)
	}
	if len(packets) == 0 {
		npcSession.RollbackPackCower(objectID, acceptedAt)
		return nil, true, nil
	}
	schedule := campaignPackCowerSchedule{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID,
		actionGeneration: source.ActionGeneration,
		timestamp:        timestamp + uint64(cowerDuration/time.Millisecond),
	}
	err = scheduleNPCProducer(r.registry, packet, cowerDuration, schedule.next)
	if err != nil {
		npcSession.RollbackPackCower(objectID, acceptedAt)
		r.releaseActionGeneration(sessionKey, generation, objectID, source.ActionGeneration)
		return nil, true, fmt.Errorf("packCowerSchedule: %w", err)
	}
	return packets, true, nil
}
