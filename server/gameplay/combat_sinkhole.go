package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

const (
	// Ability chunk 579 waits until cast time 8s to remove the well; modifier
	// chunk 17 waits 1s after its creation at the 1s hit point before stabilizing.
	scaldronSinkholeActiveDuration = 6 * time.Second
	scaldronSinkholePulseDuration  = projectileGravityInterval
	scaldronSinkholeChance         = float32(0.02)
)

type campaignScaldronSinkholePulse struct {
	runtime            campaignNPCActionRuntime
	sessionKey         string
	generation         uint64
	objectID           uint32
	actionGeneration   uint64
	profile            zonenpc.ActionProfile
	reductionExpiresAt time.Time
	effectSlot         uint8
	isEffectAllocated  bool
	isFirst            bool
}

func (e campaignScaldronSinkholePulse) produce() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceGenerationActive(e.generation, e.objectID, e.actionGeneration)
	if !isCurrent {
		if isFound && peerSession.zone != nil && peerSession.zone.NPCs() != nil {
			peerSession.zone.NPCs().ClearDamageReduction(
				e.objectID, e.reductionExpiresAt,
			)
		}
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	source, isSourceFound := peerSession.zone.NPCs().NPC(e.objectID)
	if !isSourceFound || source.IsDefeated {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	field := zonenpc.GravityField{
		ExpiresAt: e.reductionExpiresAt, Radius: e.profile.Radius,
		Force: -e.profile.ProjectileGravity, ForceForMover: -e.profile.ForcedMovementSpeed,
	}
	if e.isFirst {
		if peerSession.campaignNPCSinkholeFields == nil {
			peerSession.campaignNPCSinkholeFields = make(map[uint32]sinkholeField)
		}
		peerSession.campaignNPCSinkholeFields[e.objectID] = sinkholeField{
			expiresAt: e.reductionExpiresAt, radius: e.profile.Radius,
		}
		err := peerSession.zone.NPCs().ApplyDamageReduction(
			e.objectID, e.profile.SelfDamageReduction, e.reductionExpiresAt,
		)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("sinkholeReductionApply: %w", err)
		}
		peerSession.zone.NPCs().SetGravityField(e.objectID, field)
	}
	packets := make([][]byte, 0)
	if e.isFirst {
		fieldPacket, err := marshalGravityField(e.objectID, field)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("sinkholeActivate: %w", err)
		}
		packets = append(packets, fieldPacket)
	}
	if e.isFirst && e.isEffectAllocated {
		removePacket, err := npcraknet.ForcedMovementEffect(e.objectID, e.effectSlot, "", true)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("sinkholeStartupRemove: %w", err)
		}
		packets = append(packets, removePacket)
		stablePacket, err := npcraknet.ForcedMovementEffect(
			e.objectID, e.effectSlot,
			"spacetime_ScaldronBasicSinkhole_well_stable.ServerEventDef",
			false,
		)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("sinkholeStableEffect: %w", err)
		}
		packets = append(packets, stablePacket)
	}
	added, err := e.runtime.pullProjectilesLocked(peerSession.zone, source, source.Plan.Position,
		e.profile.Radius, e.profile.ProjectileGravity, e.runtime.now())
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("sinkholeGravity: %w", err)
	}
	packets = append(packets, added...)
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	return packets, nil
}

type campaignScaldronSinkholeFizzle struct {
	runtime            campaignNPCActionRuntime
	sessionKey         string
	generation         uint64
	objectID           uint32
	reductionExpiresAt time.Time
	effectSlot         uint8
	isEffectAllocated  bool
}

func (e campaignScaldronSinkholeFizzle) produce() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation &&
		peerSession.zone != nil && peerSession.zone.NPCs() != nil
	if !isCurrent {
		if e.isEffectAllocated && e.runtime.effectPool != nil {
			isEffectReleased := e.runtime.effectPool.Release(e.objectID, e.effectSlot)
			if !isEffectReleased {
				// A newer cleanup already returned this presentation slot.
			}
		}
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	peerSession.zone.NPCs().ClearDamageReduction(e.objectID, e.reductionExpiresAt)
	source, isSourceFound := peerSession.zone.NPCs().NPC(e.objectID)
	e.runtime.registry.mutex.Unlock()
	cleanup := campaignDamageRuntime{
		registry: e.runtime.registry, npc: e.runtime, effectPool: e.runtime.effectPool,
	}
	packets, err := cleanup.stopSinkholeFields(e.sessionKey, e.generation, e.objectID)
	if err != nil {
		return nil, fmt.Errorf("sinkholeExpiry: %w", err)
	}
	if !isSourceFound || source.IsDefeated {
		return packets, nil
	}
	packet, err := npcraknet.PositionedEffect(
		"spacetime_ScaldronBasicSinkhole_well_fizzle.ServerEventDef",
		source.Plan.Position,
	)
	if err != nil {
		return nil, fmt.Errorf("sinkholeFizzleEffect: %w", err)
	}
	return append(packets, packet), nil
}

type campaignScaldronSinkholeEnd struct {
	runtime          campaignNPCActionRuntime
	packet           raknet.Packet
	sessionKey       string
	generation       uint64
	objectID         uint32
	actionGeneration uint64
	timestamp        uint64
	profile          zonenpc.ActionProfile
}

type campaignScaldronSinkholeStartup struct {
	end            campaignScaldronSinkholeEnd
	targetObjectID uint32
}

func (e campaignScaldronSinkholeEnd) next() ([][]byte, error) {
	if !e.runtime.isActionCurrent(e.sessionKey, e.generation, e.objectID, e.actionGeneration) {
		return nil, nil
	}
	e.runtime.registry.mutex.RLock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isManual := false
	isWellOnCooldown := false
	if isFound && peerSession.generation == e.generation && peerSession.zone != nil {
		actor, isActorFound := peerSession.zone.NPCs().NPC(e.objectID)
		isManual = isActorFound && actor.IsScenarioControlled() &&
			!actor.IsScenarioAIEnabled() && actor.IsActionStarted &&
			actor.ActionGeneration == e.actionGeneration
		isWellOnCooldown = peerSession.campaignNPCSinkholeReadiness[e.objectID] > e.timestamp
	}
	e.runtime.registry.mutex.RUnlock()
	if isManual && !isWellOnCooldown {
		e.runtime.finishScenarioNPCManualAction(e.sessionKey, e.generation,
			e.objectID, e.actionGeneration)
		return nil, nil
	}
	packets, err := e.runtime.produceZelemShot(
		e.packet, e.sessionKey, e.generation, e.objectID, e.timestamp,
	)
	if err != nil {
		e.runtime.releaseAction(e.sessionKey, e.generation, e.objectID)
		return nil, fmt.Errorf("sinkholeNext: %w", err)
	}
	return packets, nil
}

func (e campaignScaldronSinkholeEnd) produce() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceGenerationActive(
		e.generation, e.objectID, e.actionGeneration,
	)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	animationPacket, err := npcraknet.AnimationState(
		e.objectID, e.profile.EndAnimationName, e.timestamp,
	)
	if err != nil {
		e.runtime.releaseAction(e.sessionKey, e.generation, e.objectID)
		return nil, fmt.Errorf("sinkholeEndAnimation: %w", err)
	}
	e.timestamp += uint64(e.profile.EndAnimationDelay / time.Millisecond)
	_, err = scheduleNPCProducers(e.runtime.registry, e.packet, []raknet.ScheduledPacketProducer{{
		Delay: e.profile.EndAnimationDelay, Produce: e.next,
	}})
	if err != nil {
		e.runtime.releaseAction(e.sessionKey, e.generation, e.objectID)
		return nil, fmt.Errorf("sinkholeRecoverySchedule: %w", err)
	}
	return [][]byte{animationPacket}, nil
}

func (r campaignNPCActionRuntime) produceScaldronBasicSinkhole(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, bool, error) {
	if sessionKey == "" || generation == 0 || objectID == 0 {
		return nil, false, errors.New("sinkhole request invalid")
	}
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceActive(
		generation, objectID,
	)
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, false, nil
	}
	source, isSourceFound := peerSession.zone.NPCs().NPC(objectID)
	target, isTargetFound := peerSession.campaignNPCTarget(
		generation, source.TargetObjectID,
	)
	profile, isProfileFound := zonenpc.ScaldronBasicSinkholeWellProfile(
		source.Plan.NounName,
	)
	readyTimestamp := peerSession.campaignNPCSinkholeReadiness[objectID]
	now := r.now()
	isInRange := isTargetFound && zonegeometry.Distance(
		source.Plan.Position, target.Position,
	) <= profile.Range+target.FootprintRadius
	if !isSourceFound || !isProfileFound || !isInRange ||
		readyTimestamp > timestamp ||
		!peerSession.isCampaignNPCActionActiveAt(generation, objectID, now) ||
		peerSession.zone.NPCs().SilenceRemaining(objectID, now) > 0 {
		r.registry.mutex.Unlock()
		return nil, false, nil
	}
	roll, err := sim.ScriptRandom(peerSession.zone.NPCRandom())
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, false, fmt.Errorf("sinkholeChance: %w", err)
	}
	if roll >= float64(scaldronSinkholeChance) {
		r.registry.mutex.Unlock()
		return nil, false, nil
	}
	profile = zonenpc.ApplyAffixTiming(profile, source.Plan)
	plan := zonenpc.AttackPlan{
		ActionGeneration: source.ActionGeneration,
		SourceObjectID:   objectID, TargetObjectID: target.ObjectID,
		SourcePosition: source.Plan.Position, TargetPosition: target.Position,
		Profile: profile,
	}
	if peerSession.campaignNPCSinkholeReadiness == nil {
		peerSession.campaignNPCSinkholeReadiness = make(map[uint32]uint64)
	}
	peerSession.campaignNPCSinkholeReadiness[objectID] = timestamp +
		uint64(profile.Cooldown/time.Millisecond)
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()

	startPackets, err := r.startNPCAttack(sessionKey, generation, plan, timestamp)
	if err != nil {
		r.releaseActionGeneration(sessionKey, generation, objectID, source.ActionGeneration)
		return nil, false, fmt.Errorf("sinkholeStart: %w", err)
	}
	startup := campaignScaldronSinkholeStartup{
		end: campaignScaldronSinkholeEnd{
			runtime: r, packet: packet, sessionKey: sessionKey, generation: generation,
			objectID: objectID, actionGeneration: source.ActionGeneration,
			timestamp: timestamp + uint64((profile.ReleaseDelay-2*time.Second)/time.Millisecond),
			profile:   profile,
		},
		targetObjectID: plan.TargetObjectID,
	}
	err = scheduleNPCProducer(r.registry, packet, profile.HitDelay, startup.produce)
	if err != nil {
		r.releaseActionGeneration(sessionKey, generation, objectID, source.ActionGeneration)
		return nil, false, fmt.Errorf("sinkholeWindup: %w", err)
	}
	return startPackets, true, nil
}

func (e campaignScaldronSinkholeStartup) produce() ([][]byte, error) {
	end := e.end
	r := end.runtime
	r.registry.mutex.Lock()
	member, isFound := r.registry.sessions[end.sessionKey]
	if !isFound || !member.isCampaignNPCSourceGenerationActive(end.generation, end.objectID, end.actionGeneration) {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	now := r.now()
	target, isTargetFound := member.campaignNPCAttackTarget(end.generation, end.objectID, e.targetObjectID)
	// Build 103 chunk 579 checks the retained target after the wind-up.
	if !isTargetFound || r.isNPCTargetIntangibleLocked(&member, target, now) {
		r.registry.mutex.Unlock()
		r.releaseActionGeneration(end.sessionKey, end.generation, end.objectID, end.actionGeneration)
		return nil, nil
	}
	var effectSlot uint8
	var isEffectAllocated bool
	var packets [][]byte
	if r.effectPool != nil {
		effectSlot, isEffectAllocated = r.effectPool.Allocate(end.objectID)
	}
	if isEffectAllocated {
		packet, err := npcraknet.ForcedMovementEffect(end.objectID, effectSlot,
			"spacetime_ScaldronBasicSinkhole_well_startup.ServerEventDef", false)
		if err != nil {
			isReleased := r.effectPool.Release(end.objectID, effectSlot)
			if !isReleased && r.logger != nil {
				r.logger.Printf("Sinkhole effect slot unavailable for release object=%d", end.objectID)
			}
			r.registry.mutex.Unlock()
			r.releaseActionGeneration(end.sessionKey, end.generation, end.objectID, end.actionGeneration)
			return nil, fmt.Errorf("sinkholeStartup: %w", err)
		}
		packets = append(packets, packet)
	}
	activeEndDelay := time.Second + scaldronSinkholeActiveDuration
	reductionExpiresAt := now.Add(activeEndDelay)
	pulseCount := int(scaldronSinkholeActiveDuration / scaldronSinkholePulseDuration)
	producers := make([]raknet.ScheduledPacketProducer, 0, pulseCount+2)
	for pulseIndex := 0; pulseIndex < pulseCount; pulseIndex++ {
		delay := time.Second + time.Duration(pulseIndex)*scaldronSinkholePulseDuration
		pulse := campaignScaldronSinkholePulse{
			runtime: r, sessionKey: end.sessionKey, generation: end.generation,
			objectID: end.objectID, actionGeneration: end.actionGeneration,
			profile: end.profile, reductionExpiresAt: reductionExpiresAt,
			effectSlot: effectSlot, isEffectAllocated: isEffectAllocated,
			isFirst: pulseIndex == 0,
		}
		producers = append(producers, raknet.ScheduledPacketProducer{
			Delay: delay, Produce: pulse.produce,
		})
	}
	fizzle := campaignScaldronSinkholeFizzle{
		runtime: r, sessionKey: end.sessionKey, generation: end.generation,
		objectID: end.objectID, reductionExpiresAt: reductionExpiresAt,
		effectSlot: effectSlot, isEffectAllocated: isEffectAllocated,
	}
	producers = append(producers, raknet.ScheduledPacketProducer{
		Delay:   activeEndDelay,
		Produce: fizzle.produce,
	})
	producers = append(producers, raknet.ScheduledPacketProducer{
		Delay: end.profile.ReleaseDelay - 2*time.Second - end.profile.HitDelay, Produce: end.produce,
	})
	_, scheduleErr := scheduleNPCProducers(r.registry, end.packet, producers)
	if scheduleErr != nil {
		if isEffectAllocated {
			isReleased := r.effectPool.Release(end.objectID, effectSlot)
			if !isReleased && r.logger != nil {
				r.logger.Printf("Sinkhole effect slot unavailable for release object=%d", end.objectID)
			}
		}
		r.registry.mutex.Unlock()
		r.releaseActionGeneration(end.sessionKey, end.generation, end.objectID, end.actionGeneration)
		return nil, fmt.Errorf("sinkholeSchedule: %w", scheduleErr)
	}
	if isEffectAllocated {
		if member.campaignNPCSinkholeEffectSlots == nil {
			member.campaignNPCSinkholeEffectSlots = make(map[uint32]uint8)
		}
		member.campaignNPCSinkholeEffectSlots[end.objectID] = effectSlot
		r.registry.sessions[end.sessionKey] = member
	}
	r.registry.mutex.Unlock()
	return packets, nil
}

func (s *gameplayPeerSession) stopCampaignSinkholeEffect(
	objectID uint32, effectPool *attachedEffectPool,
) ([]byte, error) {
	if s == nil || objectID == 0 || effectPool == nil {
		return nil, nil
	}
	effectSlot, isFound := s.campaignNPCSinkholeEffectSlots[objectID]
	if !isFound {
		return nil, nil
	}
	delete(s.campaignNPCSinkholeEffectSlots, objectID)
	isEffectReleased := effectPool.Release(objectID, effectSlot)
	if !isEffectReleased {
		// The hard-stop packet is still required after slot ownership is reclaimed.
	}
	packet, err := npcraknet.ForcedMovementEffect(objectID, effectSlot, "", true)
	if err != nil {
		return nil, fmt.Errorf("sinkholeDeathRemove: %w", err)
	}
	return packet, nil
}
