package gameplay

import (
	"context"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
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

type acMalfunctionImpact struct {
	plan     zonenpc.AttackPlan
	identity gameplayProducerIdentity
	packet   raknet.Packet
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
	if !isFound || member.transportGeneration != packet.TransportGeneration || !isACMalfunctionMemberActive(member) {
		e.registry.mutex.Unlock()
		return nil, nil
	}
	now := e.now()
	packets, impacts, err := e.updateACMalfunctionsLocked(&member, now)
	if err == nil {
		e.registry.sessions[sessionKey] = member
	}
	e.registry.mutex.Unlock()
	if err != nil {
		return nil, fmt.Errorf("acMalfunctionCycle: %w", err)
	}
	peerPackets := make([][]byte, 0)
	for _, impact := range impacts {
		plan := impact.plan
		damagePackets, isDamaged, damageErr := e.applyACMalfunctionDamage(impact, packet.SourceTime)
		peerPackets = append(peerPackets, damagePackets...)
		if damageErr != nil {
			e.logger.Printf("AC malfunction failed to damage target=%d: %v", plan.TargetObjectID, damageErr)
			continue
		}
		if !isDamaged || !e.registry.producerGuard.isCurrent(impact.identity) {
			continue
		}
		targetPacket := impact.packet
		if impact.identity.sessionKey == sessionKey {
			targetPacket = packet
		}
		modifierPackets, modifierErr := e.damage.npc.applyCampaignNPCTimedModifier(
			targetPacket, impact.identity.sessionKey, impact.identity.zoneGeneration, plan, packet.SourceTime,
		)
		if modifierErr != nil {
			e.logger.Printf("AC malfunction failed to freeze target=%d: %v", plan.TargetObjectID, modifierErr)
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

func isACMalfunctionMemberActive(member gameplayPeerSession) bool {
	return member.zone != nil && member.zone.NPCs() != nil && !member.isRejoinPending &&
		member.stage.IsDungeon() && member.dungeonSetup.IsCommitted() && !member.isZoneTerminal()
}

func (e gameplayPendingRuntime) updateACMalfunctionsLocked(
	member *gameplayPeerSession, now time.Time,
) ([][]byte, []acMalfunctionImpact, error) {
	if member.acMalfunctions == nil {
		member.acMalfunctions = make(map[uint32]*acMalfunctionCycle)
		member.acMalfunctionWarnings = make(map[uint32]uint64)
		member.acMalfunctionDischarges = make(map[uint32]uint64)
	}
	packets := make([][]byte, 0)
	impacts := make([]acMalfunctionImpact, 0)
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
			// Only the transition to the next cycle snapshots and damages
			// recipients. Other peers still consume the wave presentation.
			impacts = append(impacts, e.acMalfunctionImpactsLocked(member.zone, source, now)...)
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
	}
	return packets, impacts, nil
}

func (e gameplayPendingRuntime) acMalfunctionImpactsLocked(world *zone.Zone, source zonenpc.Snapshot,
	at time.Time,
) []acMalfunctionImpact {
	attack := zonenpc.ActionProfile{
		Family: zonenpc.ActionRetainedArea, AbilityName: "AcMalfunction", IsRetainedVolumeDamage: true,
		MinimumDamage: 1, MaximumDamage: 3, DamageType: 3, DamageSource: 1, IsDamageProfileKnown: true,
		ModifierName: "AcFreeze", ModifierDuration: acMalfunctionFreeze,
	}
	impacts := make([]acMalfunctionImpact, 0)
	for _, target := range world.LiveNPCTargets() {
		sessionKey, member, isFound := e.acMalfunctionRecipientLocked(world, target)
		if !isFound {
			continue
		}
		sample, noun, isCreature, err := acMalfunctionCreatureAt(member, target, at)
		if err != nil {
			e.logger.Printf("AC malfunction failed to sample target=%d: %v", target.ObjectID, err)
			continue
		}
		if !isCreature {
			continue
		}
		profile := game.CampaignNPCProfile{FootprintRadius: sample.ActorFootprintRadius}
		if footprint, isFound := e.damage.npc.program.NavigationFootprintsByNoun[noun]; isFound {
			profile.ActorFootprint = &footprint
		}
		bounds := zonenpc.SpawnPlan{NPCProfile: profile}
		if !zonegeometry.ContainsSphereStrict(sample.Position, source.Plan.Position, acMalfunctionRadius+bounds.SpatialRadius()) {
			continue
		}
		plan, err := zonenpc.PlanRetainedAreaAttackWithProfile(source, sample.ObjectID, sample.Position, attack)
		if err != nil {
			e.logger.Printf("AC malfunction failed to plan target=%d: %v", sample.ObjectID, err)
			continue
		}
		packet := member.schedulePacket
		if member.binding.IsServerBot {
			packet = serverBotPacket(packet, member)
		}
		impacts = append(impacts, acMalfunctionImpact{plan: plan,
			identity: gameplayProducerIdentityFromSession(sessionKey, member, true), packet: packet})
	}
	return impacts
}

func (e gameplayPendingRuntime) acMalfunctionRecipientLocked(world *zone.Zone, target zone.NPCTarget) (string, gameplayPeerSession, bool) {
	for sessionKey, member := range e.registry.sessions {
		if member.zone == world && member.binding.UserID == target.UserID && member.generation == target.PeerGeneration &&
			isACMalfunctionMemberActive(member) {
			return sessionKey, member, true
		}
	}
	return "", gameplayPeerSession{}, false
}

func acMalfunctionCreatureAt(member gameplayPeerSession, target zone.NPCTarget, at time.Time) (zone.NPCTarget, uint32, bool, error) {
	if target.IsHero {
		if target.ObjectID != member.deployedObjectID || member.isHeroSelectionPending || member.isHeroIntangible(at) ||
			member.deployedCreatureIndex >= uint32(len(member.binding.Creatures)) {
			return zone.NPCTarget{}, 0, false, nil
		}
		sample, err := member.sampleNPCTarget(target, at)
		if err != nil {
			return zone.NPCTarget{}, 0, false, fmt.Errorf("heroPosition: %w", err)
		}
		return sample, member.binding.Creatures[member.deployedCreatureIndex].Noun, true, nil
	}
	actor, isFound := member.zone.Companion().Snapshot(target.ObjectID)
	if !isFound || actor.IsIntangible || actor.HitPoint <= 0 {
		return zone.NPCTarget{}, 0, false, nil
	}
	nounType := member.zone.DirectorDefinition().NounTypeForAssetID(actor.Noun)
	if nounType != 0 && nounType != game.NounTypeCreature {
		return zone.NPCTarget{}, 0, false, nil
	}
	target.Position = actor.PositionAt(at)
	return target, actor.Noun, true, nil
}

func (e gameplayPendingRuntime) applyACMalfunctionDamage(impact acMalfunctionImpact,
	timestamp uint64,
) ([][]byte, bool, error) {
	plan, identity := impact.plan, impact.identity
	sessionKey, generation := identity.sessionKey, identity.zoneGeneration
	e.registry.mutex.Lock()
	member, isFound := e.registry.sessions[sessionKey]
	if !isFound || member.generation != generation || member.transportGeneration != identity.transportGeneration ||
		gameplaySessionMemberKey(member) != identity.memberKey || !isACMalfunctionMemberActive(member) {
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
