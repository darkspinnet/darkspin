package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

// Build 103 chunk 447 limits only the second MoveTowardObject call.
type nomadLanding struct {
	charge   campaignChargeSchedule
	deadline time.Time
}

func (e campaignChargeSchedule) scheduleNomadLanding(action zonenpc.FirstActionPlan) error {
	start := e.runtime.now()
	pursuit := e.runtime.pursuit
	pursuit.landing = &nomadLanding{charge: e, deadline: start.Add(750 * time.Millisecond)}
	err := pursuit.scheduleActionCorrection(e.packet, e.sessionKey, e.generation, e.plan.ActionGeneration,
		e.objectID, 0, e.timestamp, action.TargetPosition, e.timestamp, action.Profile, e.arrive, start, false, false, nil)
	if err != nil {
		return fmt.Errorf("landingSchedule: %w", err)
	}
	return nil
}

func (e campaignChargeSchedule) haltNomadLanding(timestamp uint64, position, facing game.Vec3) ([][]byte, error) {
	e.effects.stop()
	if !e.isNomadActionCurrent() {
		return nil, nil
	}
	packets, err := npcraknet.StopAtPose(e.objectID, position, facing)
	if err != nil {
		return e.fail("landingStop", err)
	}
	halt, err := npcraknet.ChargeRelax(e.objectID, "nomad_lieu_lf_1_charge_end_halt", timestamp)
	if err != nil {
		return e.fail("landingHalt", err)
	}
	restored, err := e.restoreMovementState()
	if err != nil {
		return e.fail("landingSpeed", err)
	}
	const recovery = 933333 * time.Microsecond
	e.timestamp = timestamp + uint64(recovery/time.Millisecond)
	err = scheduleNPCProducer(e.runtime.registry, e.packet, recovery, e.resumeAfterNomadHalt)
	if err != nil {
		return e.fail("landingRecovery", err)
	}
	return append(append(packets, halt), restored...), nil
}

func (e campaignChargeSchedule) isNomadActionCurrent() bool {
	e.runtime.registry.mutex.RLock()
	defer e.runtime.registry.mutex.RUnlock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	return isFound && member.isCampaignNPCSourceGenerationActive(e.generation, e.objectID, e.plan.ActionGeneration)
}

func (e campaignChargeSchedule) resumeAfterNomadHalt() ([][]byte, error) {
	if !e.isNomadActionCurrent() || e.runtime.finishScenarioNPCManualAction(e.sessionKey, e.generation, e.objectID, e.plan.ActionGeneration) {
		return nil, nil
	}
	packets, err := e.runtime.produceEnemyCharge(e.packet, e.sessionKey, e.generation, e.objectID, e.timestamp)
	if err != nil {
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.objectID, e.plan.ActionGeneration)
		return nil, fmt.Errorf("landingResume: %w", err)
	}
	return packets, nil
}
