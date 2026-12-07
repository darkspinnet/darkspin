package gameplay

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	zone "github.com/darkspinnet/darkspin/server/zone"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

const (
	nomadDragSlowShieldCooldown = 16 * time.Second
	nomadDragSlowShieldHitDelay = 233333334 * time.Nanosecond
	nomadDragSlowShieldRelease  = nomadDragSlowShieldHitDelay + 2*time.Second
	nomadDragTauntRelease       = 1800 * time.Millisecond
	nomadDragTauntCooldown      = 10 * time.Second
)

type campaignNomadDragPhaseStep struct {
	runtime          campaignNPCActionRuntime
	packet           raknet.Packet
	sessionKey       string
	generation       uint64
	actionGeneration uint64
	objectID         uint32
	timestamp        uint64
	isTauntRelease   bool
}

func (e campaignNomadDragPhaseStep) produce() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceGenerationActive(
		e.generation, e.objectID, e.actionGeneration,
	)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	var packets [][]byte
	if e.isTauntRelease {
		resetPacket, err := npcraknet.ResetAnimation(e.objectID, e.timestamp)
		if err != nil {
			return nil, fmt.Errorf("dragTauntReset: %w", err)
		}
		packets = append(packets, resetPacket)
		if e.runtime.finishScenarioNPCManualAction(e.sessionKey, e.generation, e.objectID, e.actionGeneration) {
			return packets, nil
		}
	}
	followupPackets, err := e.runtime.producePlunge(
		e.packet, e.sessionKey, e.generation, e.objectID, e.timestamp,
	)
	if err != nil {
		return packets, fmt.Errorf("dragPhase: %w", err)
	}
	return append(packets, followupPackets...), nil
}

func nomadDragSlowShieldPresentation(
	plan zonenpc.SpawnPlan,
) (float32, string, int32) {
	switch strings.ToLower(plan.NounName) {
	case "nomaddrag.noun", "nomaddrag_2.noun", "nomaddrag_3.noun":
	default:
		return 0, "", 0
	}
	rank := zonenpc.EffectiveNPCRank(plan)
	radius := [...]float32{5.25, 6.75, 8}[rank-1]
	effectName := [...]string{
		"spacetime_aoe_slow_globe_effect_enemy.ServerEventDef",
		"spacetime_aoe_slow_globe_effect_lvl2.ServerEventDef",
		"spacetime_aoe_slow_globe_effect_lvl3.ServerEventDef",
	}[rank-1]
	return radius, effectName, rank
}

func (r campaignNPCActionRuntime) produceNomadDragPhase(
	packet raknet.Packet, sessionKey string, generation uint64,
	enemy zonenpc.Snapshot, target zone.NPCTarget, timestamp uint64,
) ([][]byte, bool, error) {
	radius, effectName, rank := nomadDragSlowShieldPresentation(enemy.Plan)
	if rank == 0 {
		return nil, false, nil
	}
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceGenerationActive(
		generation, enemy.Plan.ObjectID, enemy.ActionGeneration,
	)
	r.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, true, nil
	}
	readiness := enemy.NomadDragReadiness()
	now := r.now()
	if !now.Before(readiness.ShieldAt) {
		packets, err := r.startNPCAttack(sessionKey, generation, zonenpc.AttackPlan{
			SourceObjectID: enemy.Plan.ObjectID, TargetObjectID: target.ObjectID,
			ActionGeneration: enemy.ActionGeneration,
			SourcePosition:   enemy.Plan.Position, TargetPosition: target.Position,
			Profile: zonenpc.ActionProfile{AbilityName: "NomadDrag_SlowShield", AnimationName: "nomad_lieu_sp_3_attack2",
				ReleaseDelay: nomadDragSlowShieldRelease},
		}, timestamp)
		if err != nil {
			return nil, true, fmt.Errorf("dragSlowShieldStart: %w", err)
		}
		if len(packets) == 0 {
			return nil, true, nil
		}
		err = r.scheduleNomadDragShield(packet, sessionKey, generation, enemy.Plan.ObjectID,
			enemy.ActionGeneration, radius, effectName, rank, timestamp)
		if err != nil {
			return nil, true, fmt.Errorf("dragSlowShieldSchedule: %w", err)
		}
		r.logger.Printf(
			"RakNet campaign Dimensionist Slow Shield object=%d radius=%.2f hit=%s",
			enemy.Plan.ObjectID, radius, nomadDragSlowShieldHitDelay,
		)
		return packets, true, nil
	}
	meteor, isMeteorKnown := zonenpc.NomadDragMeteorProfile(enemy.Plan.NounName)
	if !isMeteorKnown {
		return nil, false, nil
	}
	isMeteorReady := !now.Before(readiness.MeteorAt)
	if isMeteorReady {
		stopDistance, err := zoneaction.NPCStopDistance(meteor.Range, enemy.Plan.ActorFootprintRadius(), target.ActorFootprintRadius)
		if err != nil {
			return nil, true, fmt.Errorf("dragMeteorAdmission: %w", err)
		}
		if zonegeometry.Distance(enemy.Plan.Position, target.Position) < stopDistance {
			return nil, false, nil
		}
	}
	step := campaignNomadDragPhaseStep{
		runtime: r, packet: packet, sessionKey: sessionKey, generation: generation,
		objectID: enemy.Plan.ObjectID, actionGeneration: enemy.ActionGeneration,
	}
	if !now.Before(readiness.TauntAt) {
		profile := zonenpc.ActionProfile{AbilityName: "NomadDrag_Taunt", AnimationName: "nomad_lieu_sp_3_taunt_b",
			Range: 50, ReleaseDelay: nomadDragTauntRelease, Cooldown: nomadDragTauntCooldown}
		plan, err := zonenpc.PlanControlWithProfile(enemy, target.ObjectID, target.Position, profile, target.ActorFootprintRadius)
		if err == nil {
			if peerSession.zone.NPCRandom().Float64() > 0.5 {
				plan.Profile.AnimationName = "nomad_lieu_sp_3_taunt_a"
			}
			packets, castErr := r.startNomadDragTaunt(step, plan, timestamp, peerSession.zone.NPCs())
			if castErr != nil {
				return nil, true, fmt.Errorf("dragTaunt: %w", castErr)
			}
			return packets, true, nil
		}
		if !errors.Is(err, zonenpc.ErrControlTargetOutOfRange) {
			return nil, true, fmt.Errorf("dragTauntAdmission: %w", err)
		}
	}
	if isMeteorReady {
		// Preserve existing pursuit when the target is beyond both cast ranges.
		return nil, false, nil
	}
	readyAt := readiness.MeteorAt
	if readiness.ShieldAt.Before(readyAt) {
		readyAt = readiness.ShieldAt
	}
	if readiness.TauntAt.After(now) && readiness.TauntAt.Before(readyAt) {
		readyAt = readiness.TauntAt
	}
	wait := readyAt.Sub(now)
	step.timestamp = timestamp + uint64(wait/time.Millisecond)
	packets, isWindowSet, err := prepareNPCIdleWindow(peerSession.zone.NPCs(), enemy, now, 0, wait)
	if err != nil {
		return nil, true, fmt.Errorf("dragIdle: %w", err)
	}
	if !isWindowSet {
		return nil, true, nil
	}
	err = scheduleNPCProducer(r.registry, packet, wait, step.produce)
	if err != nil {
		r.releaseActionGeneration(sessionKey, generation, enemy.Plan.ObjectID, enemy.ActionGeneration)
		return nil, true, fmt.Errorf("dragReady: %w", err)
	}
	return packets, true, nil
}

func (r campaignNPCActionRuntime) startNomadDragTaunt(step campaignNomadDragPhaseStep, plan zonenpc.AttackPlan,
	timestamp uint64, npcSession *zonenpc.Session,
) ([][]byte, error) {
	packets, err := r.startNPCAttack(step.sessionKey, step.generation, plan, timestamp)
	if err != nil {
		return nil, fmt.Errorf("tauntStart: %w", err)
	}
	if len(packets) == 0 {
		return nil, nil
	}
	step.timestamp = timestamp + uint64(nomadDragTauntRelease/time.Millisecond)
	step.isTauntRelease = true
	readyAt := r.now().Add(nomadDragTauntCooldown)
	err = scheduleNPCProducer(r.registry, step.packet, nomadDragTauntRelease, step.produce)
	if err != nil {
		r.releaseActionGeneration(step.sessionKey, step.generation, step.objectID, step.actionGeneration)
		return nil, fmt.Errorf("tauntRelease: %w", err)
	}
	npcSession.PayNomadDragCooldown(step.objectID, step.actionGeneration, plan.Profile.AbilityName, readyAt)
	return packets, nil
}
