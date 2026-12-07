package gameplay

import (
	"fmt"
	"time"

	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

const boomerChargeSettleDelay = 250 * time.Millisecond

func (e campaignChargeSchedule) payBoomerChargeCooldown() bool {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !isFound || !member.isCampaignNPCSourceGenerationActive(e.generation, e.objectID, e.plan.ActionGeneration) ||
		!member.isCampaignNPCAttackActiveAt(e.generation, e.objectID, e.plan.TargetObjectID, e.runtime.now()) {
		return false
	}
	if member.campaignNPCChargeReadiness == nil {
		member.campaignNPCChargeReadiness = make(map[uint32]uint64)
	}
	// The build-103 charge template pays after delayBeforeMove.
	member.campaignNPCChargeReadiness[e.objectID] = e.timestamp + uint64((e.plan.Profile.HitDelay+e.plan.Profile.Cooldown)/time.Millisecond)
	e.runtime.registry.sessions[e.sessionKey] = member
	return true
}

func (e campaignChargeSchedule) finishBoomerCharge(timestamp uint64) ([][]byte, error) {
	// The charge template predicts the relax animation near the goal and
	// waits only delayAfterHit before returning to the gambit list.
	e.effects.finishAfter(boomerChargeSettleDelay)
	packets, err := e.boomerArrivalPackets(timestamp)
	if err != nil {
		return e.fail("boomerArrival", err)
	}
	step := boomerChargeEndStep{charge: e, timestamp: timestamp + uint64(boomerChargeSettleDelay/time.Millisecond)}
	err = scheduleNPCProducer(e.runtime.registry, e.packet, boomerChargeSettleDelay, step.produce)
	if err != nil {
		return e.fail("boomerSettle", err)
	}
	return packets, nil
}

func (e campaignChargeSchedule) boomerArrivalPackets(timestamp uint64) ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !isFound || !member.isCampaignNPCSourceGenerationActive(e.generation, e.objectID, e.plan.ActionGeneration) {
		e.runtime.registry.mutex.RUnlock()
		return nil, nil
	}
	actor, isActorFound := member.zone.NPCs().NPC(e.objectID)
	e.runtime.registry.mutex.RUnlock()
	if !isActorFound {
		return nil, nil
	}
	packets, err := npcraknet.ChargeMovementSpeed(e.objectID, zonenpc.EffectiveMovementSpeedBuff(actor.Plan))
	if err != nil {
		return nil, fmt.Errorf("boomerSpeed: %w", err)
	}
	animation, err := npcraknet.ChargeRelax(e.objectID, e.plan.Profile.EndAnimationName, timestamp)
	if err != nil {
		return nil, fmt.Errorf("boomerRelax: %w", err)
	}
	return append(packets, animation), nil
}

type boomerChargeEndStep struct {
	charge    campaignChargeSchedule
	timestamp uint64
}

func (e boomerChargeEndStep) produce() ([][]byte, error) {
	charge := e.charge
	packets, err := charge.restoreMovementState()
	if err != nil {
		return charge.fail("boomerRestore", err)
	}
	charge.runtime.registry.mutex.RLock()
	member, isFound := charge.runtime.registry.sessions[charge.sessionKey]
	isCurrent := isFound && member.isCampaignNPCSourceGenerationActive(charge.generation, charge.objectID, charge.plan.ActionGeneration)
	charge.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return packets, nil
	}
	if charge.runtime.finishScenarioNPCManualAction(charge.sessionKey, charge.generation, charge.objectID, charge.plan.ActionGeneration) {
		return packets, nil
	}
	nextPackets, err := charge.runtime.produceEnemyCharge(charge.packet, charge.sessionKey, charge.generation, charge.objectID, e.timestamp)
	if err != nil {
		return charge.fail("boomerNext", err)
	}
	return append(packets, nextPackets...), nil
}
