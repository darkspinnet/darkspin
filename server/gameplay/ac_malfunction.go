package gameplay

import (
	"context"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// Build 103 AcMalfunction draws an integer rest from six through eleven
// seconds before each two-second warning and freeze wave.
const acMalfunctionQueue = 2 * time.Second
const acMalfunctionFreeze = 3500 * time.Millisecond
const acMalfunctionRadius = float32(8)

type acMalfunctionCycle struct {
	warningAt      time.Time
	dischargeAt    time.Time
	completedAt    time.Time
	cycle          uint64
	completedCycle uint64
}

func (e *acMalfunctionCycle) rest(random *sim.SimulatorRandom, now time.Time) {
	rest := 6 + int(random.Float64()*6)
	e.warningAt = now.Add(time.Duration(rest) * time.Second)
	e.dischargeAt = e.warningAt.Add(acMalfunctionQueue)
	e.cycle++
}

func (e gameplayPendingRuntime) pollACMalfunctions(packet raknet.Packet) ([][]byte, error) {
	sessionKey := packet.Address.String()
	e.registry.mutex.Lock()
	member, isFound := e.registry.sessions[sessionKey]
	if !isFound || member.transportGeneration != packet.TransportGeneration || member.zone == nil ||
		member.isRejoinPending || !member.stage.IsDungeon() || !member.dungeonSetup.IsCommitted() ||
		member.isZoneTerminal() || member.zone.NPCs() == nil {
		e.registry.mutex.Unlock()
		return nil, nil
	}
	now := e.now()
	packets, plans, err := e.updateACMalfunctionsLocked(&member, now)
	if err == nil {
		e.registry.sessions[sessionKey] = member
	}
	e.registry.mutex.Unlock()
	if err != nil {
		return nil, fmt.Errorf("acMalfunctionCycle: %w", err)
	}
	peerPackets := make([][]byte, 0)
	for index, plan := range plans {
		damagePackets, isDamaged, damageErr := e.applyACMalfunctionDamage(sessionKey, member.generation, plan, packet.SourceTime)
		peerPackets = append(peerPackets, damagePackets...)
		if damageErr != nil {
			e.logger.Printf("AC malfunction failed to damage target=%d: %v", plan.TargetObjectID, damageErr)
			continue
		}
		if !isDamaged {
			continue
		}
		modifierPackets, modifierErr := e.damage.npc.applyCampaignNPCTimedModifier(
			packet, sessionKey, member.generation, plan, packet.SourceTime,
		)
		if modifierErr != nil {
			e.logger.Printf("AC malfunction failed to freeze target=%d plan=%d: %v", plan.TargetObjectID, index, modifierErr)
			continue
		}
		peerPackets = append(peerPackets, modifierPackets...)
	}
	err = publishCampaignPeersAfterCommit(e.registry, packet, peerPackets)
	if err != nil {
		return nil, fmt.Errorf("acMalfunctionPublish: %w", err)
	}
	return append(packets, peerPackets...), nil
}

func (e gameplayPendingRuntime) updateACMalfunctionsLocked(
	member *gameplayPeerSession, now time.Time,
) ([][]byte, []zonenpc.AttackPlan, error) {
	if member.acMalfunctions == nil {
		member.acMalfunctions = make(map[uint32]*acMalfunctionCycle)
		member.acMalfunctionWarnings = make(map[uint32]uint64)
		member.acMalfunctionDischarges = make(map[uint32]uint64)
	}
	packets := make([][]byte, 0)
	plans := make([]zonenpc.AttackPlan, 0)
	for _, source := range member.zone.NPCs().SelectedSnapshots(zonenpc.SelectCryosMalfunction) {
		if !zonenpc.IsCryosMalfunction(source.Plan) || !source.IsPublished || source.IsDefeated {
			continue
		}
		objectID := source.Plan.ObjectID
		state := member.acMalfunctions[objectID]
		if state == nil {
			for _, ally := range e.registry.sessions {
				if ally.zone == member.zone && ally.acMalfunctions[objectID] != nil {
					state = ally.acMalfunctions[objectID]
					break
				}
			}
			if state == nil {
				state = &acMalfunctionCycle{}
				state.rest(member.zone.NPCRandom(), now)
			}
			member.acMalfunctions[objectID] = state
		}
		if !now.Before(state.warningAt) && member.acMalfunctionWarnings[objectID] != state.cycle {
			warning, err := acMalfunctionEffect(objectID, "cryos_ac_jet_snow_side_venting_gentle_effect.ServerEventDef")
			if err != nil {
				return nil, nil, fmt.Errorf("acMalfunctionWarning: %w", err)
			}
			packets = append(packets, warning)
			member.acMalfunctionWarnings[objectID] = state.cycle
		}
		if !now.Before(state.dischargeAt) {
			state.completedCycle = state.cycle
			state.completedAt = now
			state.rest(member.zone.NPCRandom(), now)
		}
		if state.completedCycle == 0 || member.acMalfunctionDischarges[objectID] == state.completedCycle ||
			!now.Before(state.completedAt.Add(time.Second)) {
			continue
		}
		wave, err := acMalfunctionEffect(objectID, "cryos_ac_jet_snow_side_venting_effect.ServerEventDef")
		if err != nil {
			return nil, nil, fmt.Errorf("acMalfunctionWave: %w", err)
		}
		packets = append(packets, wave)
		member.acMalfunctionDischarges[objectID] = state.completedCycle
		for _, target := range member.zone.LiveNPCTargets() {
			if target.UserID != member.binding.UserID || target.PeerGeneration != member.generation || target.HitPoint <= 0 ||
				target.IsHero && member.isHeroSelectionPending {
				continue
			}
			target, err = member.sampleNPCTarget(target, now)
			if err != nil {
				return nil, nil, fmt.Errorf("acMalfunctionPosition: %w", err)
			}
			if target.Position.Sub(source.Plan.Position).Length() > acMalfunctionRadius {
				continue
			}
			profile := zonenpc.ActionProfile{
				Family: zonenpc.ActionRetainedArea, AbilityName: "AcMalfunction", IsRetainedVolumeDamage: true,
				MinimumDamage: 1, MaximumDamage: 3, DamageType: 3, DamageSource: 1, IsDamageProfileKnown: true,
				ModifierName: "AcFreeze", ModifierDuration: acMalfunctionFreeze,
			}
			plan, planErr := zonenpc.PlanRetainedAreaAttackWithProfile(source, target.ObjectID, target.Position, profile)
			if planErr != nil {
				return nil, nil, fmt.Errorf("acMalfunctionPlan: %w", planErr)
			}
			plans = append(plans, plan)
		}
	}
	return packets, plans, nil
}

func (e gameplayPendingRuntime) applyACMalfunctionDamage(sessionKey string, generation uint64, plan zonenpc.AttackPlan,
	timestamp uint64,
) ([][]byte, bool, error) {
	e.registry.mutex.Lock()
	member, isFound := e.registry.sessions[sessionKey]
	if !isFound || member.generation != generation || member.zone == nil || member.isZoneTerminal() {
		e.registry.mutex.Unlock()
		return nil, false, nil
	}
	target, isFound := member.campaignNPCTarget(generation, plan.TargetObjectID)
	if !isFound {
		e.registry.mutex.Unlock()
		return nil, false, nil
	}
	result, err := zonenpc.CommitAttack(member.zone.NPCRandom(), plan, 0, e.damage.npc.program.Critical)
	if err != nil {
		e.registry.mutex.Unlock()
		return nil, false, fmt.Errorf("acDamageRoll: %w", err)
	}
	packets, statDelta, isApplied, err := e.damage.npc.applyEnemyStatusDamage(&member, generation, plan, result, timestamp)
	survivor, isAlive := member.campaignNPCTarget(generation, plan.TargetObjectID)
	e.registry.sessions[sessionKey] = member
	e.registry.mutex.Unlock()
	if err != nil {
		return packets, false, fmt.Errorf("acDamageCommit: %w", err)
	}
	statErr := e.stats.Record(context.Background(), member.binding, statDelta)
	if statErr != nil {
		e.logger.Printf("AC malfunction stats failed for user=%d: %v", member.binding.UserID, statErr)
	}
	return packets, isApplied && isAlive && survivor.HitPoint < target.HitPoint, nil
}

func acMalfunctionEffect(objectID uint32, name string) ([]byte, error) {
	asset := util.HashID(name)
	packet, err := raknet.MarshalApplication(raknet.ServerEventContractMessage{Asset: &asset, ObjectID: &objectID})
	if err != nil {
		return nil, fmt.Errorf("acMalfunctionEvent: %w", err)
	}
	return packet, nil
}
