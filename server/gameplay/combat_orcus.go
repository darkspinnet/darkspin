package gameplay

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	zone "github.com/darkspinnet/darkspin/server/zone"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonedifficulty "github.com/darkspinnet/darkspin/server/zone/difficulty"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
	zoneprojection "github.com/darkspinnet/darkspin/server/zone/projection"
)

type campaignOrcusServantStep struct {
	runtime          campaignNPCActionRuntime
	packet           raknet.Packet
	sessionKey       string
	generation       uint64
	actionGeneration uint64
	orcusObjectID    uint32
	objectID         uint32
	timestamp        uint64
	definition       zonenpc.OrcusSpawnDefinition
}

type campaignOrcusState struct {
	area                    orcusAttackArea
	nextSpawnTimestamp      uint64
	nextGroundSlamTimestamp uint64
	nextDiseaseTimestamp    uint64
}

type campaignOrcusRequest struct {
	runtime    campaignNPCActionRuntime
	packet     raknet.Packet
	sessionKey string
	generation uint64
	objectID   uint32
	timestamp  uint64
}

func (e campaignOrcusRequest) resume(timestamp uint64) ([][]byte, error) {
	return e.runtime.produceDronePunch(
		e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
	)
}

type campaignOrcusSpawnEnd struct {
	request          campaignOrcusRequest
	actionGeneration uint64
}

func (e campaignOrcusSpawnEnd) produce() ([][]byte, error) {
	e.request.runtime.registry.mutex.RLock()
	peerSession, isFound := e.request.runtime.registry.sessions[e.request.sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceGenerationActive(
		e.request.generation, e.request.objectID, e.actionGeneration,
	)
	orcus, isOrcusFound := zonenpc.Snapshot{}, false
	if isCurrent {
		orcus, isOrcusFound = peerSession.zone.NPCs().NPC(e.request.objectID)
	}
	e.request.runtime.registry.mutex.RUnlock()
	if !isCurrent || !isOrcusFound || orcus.IsDefeated {
		return nil, nil
	}
	presentationPackets, err := npcraknet.CancelAction(
		e.request.objectID, orcus.Plan.Position, e.request.timestamp,
	)
	if err != nil {
		e.request.runtime.releaseAction(
			e.request.sessionKey, e.request.generation, e.request.objectID,
		)
		return nil, fmt.Errorf("orcusSpawnEndPresentation: %w", err)
	}
	followupPackets, err := e.request.resume(e.request.timestamp)
	if err != nil {
		e.request.runtime.releaseAction(
			e.request.sessionKey, e.request.generation, e.request.objectID,
		)
		return nil, fmt.Errorf("orcusSpawnEndFollowup: %w", err)
	}
	return append(presentationPackets, followupPackets...), nil
}

type campaignOrcusReductionEnd struct {
	request   campaignOrcusRequest
	expiresAt time.Time
}

func (e campaignOrcusReductionEnd) produce() ([][]byte, error) {
	e.request.runtime.registry.mutex.Lock()
	peerSession, isFound := e.request.runtime.registry.sessions[e.request.sessionKey]
	isCurrent := isFound && peerSession.generation == e.request.generation &&
		peerSession.zone != nil && peerSession.zone.NPCs() != nil
	if isCurrent {
		peerSession.zone.NPCs().ClearVerdanthShield(e.request.objectID, e.expiresAt)
		e.request.runtime.registry.sessions[e.request.sessionKey] = peerSession
	}
	e.request.runtime.registry.mutex.Unlock()
	if !isCurrent {
		return nil, nil
	}
	packet, err := npcraknet.ShieldEffectAsset(
		e.request.objectID, 0, "verdanth_boss_shield.ServerEventDef", true,
	)
	if err != nil {
		return nil, fmt.Errorf("orcusGroundSlamShieldRemove: %w", err)
	}
	return [][]byte{packet}, nil
}

type campaignOrcusConsumeSchedule struct {
	request          campaignOrcusRequest
	actionGeneration uint64
	profile          zonenpc.ActionProfile
	candidates       []zonenpc.Snapshot
}

func (e campaignOrcusConsumeSchedule) hit() ([][]byte, error) {
	e.request.runtime.registry.mutex.Lock()
	peerSession, isFound := e.request.runtime.registry.sessions[e.request.sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceGenerationActive(
		e.request.generation, e.request.objectID, e.actionGeneration,
	)
	if !isCurrent {
		e.request.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	candidates := e.candidates
	if len(candidates) == 0 {
		e.request.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	objectIDs := make([]uint32, 0, len(candidates))
	healedAmount := float32(0)
	healPackets := make([][]byte, 0, len(candidates)*2)
	for _, candidate := range candidates {
		liveServant, isFound := peerSession.zone.NPCs().NPC(candidate.Plan.ObjectID)
		if !isFound || liveServant.IsDefeated || liveServant.HitPoint <= 0 {
			continue
		}
		objectIDs = append(objectIDs, candidate.Plan.ObjectID)
		selectedHealing, err := e.request.runtime.projectNPCHealing(peerSession, e.request.objectID, e.profile)
		if err != nil {
			e.request.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("orcusConsumeHealProject: %w", err)
		}
		orcus, amount, healErr := peerSession.zone.NPCs().Heal(e.request.objectID, selectedHealing)
		if healErr != nil {
			e.request.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("orcusConsumeHeal: %w", healErr)
		}
		healedAmount += amount
		if amount > 0 {
			packets, marshalErr := npcraknet.HealDelta(e.request.objectID, orcus, amount)
			if marshalErr != nil {
				e.request.runtime.registry.mutex.Unlock()
				return nil, fmt.Errorf("orcusConsumeHealMarshal: %w", marshalErr)
			}
			healPackets = append(healPackets, packets...)
		}
	}
	if len(objectIDs) == 0 {
		e.request.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	err := peerSession.zone.NPCs().Despawn(objectIDs)
	if err != nil {
		e.request.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("orcusConsumeDespawn: %w", err)
	}
	deaths := make([]zonenpc.DeathEvent, 0, len(objectIDs))
	for _, objectID := range objectIDs {
		deaths = append(deaths, zonenpc.DeathEvent{
			Kind: zonenpc.DeathDelete, TargetObjectID: objectID,
		})
	}
	peerSession.zone.PublishNPCDeath(
		deaths, peerSession.binding.UserID, e.request.generation,
	)
	if healedAmount > 0 {
		objectiveErr := peerSession.zone.RecordNPCHeal(
			peerSession.zone.Context(), e.request.objectID,
			e.request.objectID, healedAmount,
		)
		if objectiveErr != nil {
			e.request.runtime.logger.Printf(
				"RakNet Orcus consume heal objective omitted source=%d: %v",
				e.request.objectID, objectiveErr,
			)
		}
	}
	e.request.runtime.registry.sessions[e.request.sessionKey] = peerSession
	e.request.runtime.registry.mutex.Unlock()

	deletePacket, err := raknet.MarshalApplication(raknet.ObjectDeleteMessage{
		ObjectID: objectIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("orcusConsumeDelete: %w", err)
	}
	return append(healPackets, deletePacket), nil
}

func (e campaignOrcusServantStep) spawn() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceGenerationActive(
		e.generation, e.orcusObjectID, e.actionGeneration,
	)
	if !isCurrent || peerSession.zone.NPCs().OwnedActiveCount(e.orcusObjectID) >=
		e.definition.MaximumServant {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	orcus, isOrcusFound := peerSession.zone.NPCs().NPC(e.orcusObjectID)
	if !isOrcusFound || orcus.IsDefeated {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	plan := zonenpc.SpawnPlan{
		ObjectID: e.objectID, OwnerObjectID: e.orcusObjectID,
		NounName: e.definition.ServantNoun, Position: orcus.Plan.Position,
		IsEncounterAuxiliary: true, NPCProfile: e.definition.ServantProfile,
		ActionProfile: e.definition.ServantAction, IsActionKnown: true,
	}
	angle := peerSession.zone.NPCRandom().Float64() * 2 * math.Pi
	desired := orcus.Plan.Position.Add(game.Vec3{
		X: e.definition.ServantDistance * float32(math.Cos(angle)),
		Y: e.definition.ServantDistance * float32(math.Sin(angle)),
	})
	position, isPlaced, err := zoneaction.NPCSpawnDestination(
		peerSession.zone.Navigation(), plan.Position, desired, plan.ActorFootprintRadius(),
	)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("orcusServantPlacement: %w", err)
	}
	if isPlaced {
		plan.Position = position
	}
	plan, err = peerSession.zone.NPCs().AdmitOne(plan, orcus.TargetObjectID)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("orcusServantAdd: %w", err)
	}
	packets, err := npcraknet.TargetedSpawn(plan, orcus.TargetObjectID)
	if err != nil {
		rollbackErr := peerSession.zone.NPCs().RollbackAdd([]zonenpc.SpawnPlan{plan})
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("orcusServantMarshal: %w", errors.Join(err, rollbackErr))
	}
	err = peerSession.zone.PublishNPCSpawn(zoneprojection.NPCSpawn{
		Plans: []zonenpc.SpawnPlan{plan}, TargetObjectID: orcus.TargetObjectID,
	}, peerSession.binding.UserID, e.generation)
	if err != nil {
		rollbackErr := peerSession.zone.NPCs().RollbackAdd([]zonenpc.SpawnPlan{plan})
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("orcusServantPublish: %w", errors.Join(err, rollbackErr))
	}
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	actionPackets, err := e.runtime.scheduleFirstActions(
		e.packet, e.sessionKey, e.generation,
		[]zonenpc.SpawnPlan{plan}, e.timestamp,
	)
	if err != nil {
		return nil, fmt.Errorf("orcusServantAction: %w", err)
	}
	return append(packets, actionPackets...), nil
}

func (r campaignNPCActionRuntime) produceOrcusSpawn(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, bool, error) {
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceActive(generation, objectID)
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, false, nil
	}
	orcus, isOrcusFound := peerSession.zone.NPCs().NPC(objectID)
	if !isOrcusFound || orcus.IsDefeated {
		r.registry.mutex.Unlock()
		return nil, false, nil
	}
	definition, isDefinitionFound := zonenpc.OrcusSpawnProfile(orcus.Plan.NounName)
	if !isDefinitionFound {
		r.registry.mutex.Unlock()
		return nil, false, nil
	}
	director := peerSession.zone.DirectorDefinition()
	authoredProfile, profileErr := zonedifficulty.ProjectOwnedSummon(director, definition.ServantNoun)
	if profileErr != nil {
		r.registry.mutex.Unlock()
		return nil, true, fmt.Errorf("orcusServantClass: %w", profileErr)
	}
	// Health is resolved once from this child and the mission’s owned-summon policy.
	definition.ServantProfile = authoredProfile
	isAbilityAvailable := peerSession.isCampaignNPCActionActiveAt(
		generation, objectID, r.now(),
	) && peerSession.zone.NPCs().SilenceRemaining(objectID, r.now()) == 0
	if !isAbilityAvailable {
		r.registry.mutex.Unlock()
		return nil, false, nil
	}
	if peerSession.campaignNPCOrcusStates == nil {
		peerSession.campaignNPCOrcusStates = make(map[uint32]campaignOrcusState)
	}
	previousState := peerSession.campaignNPCOrcusStates[objectID]
	if previousState.nextSpawnTimestamp > timestamp {
		r.registry.mutex.Unlock()
		return nil, false, nil
	}
	ownedCount := peerSession.zone.NPCs().OwnedActiveCount(objectID)
	spawnCount := min(definition.ServantCountPerCast, definition.MaximumServant-ownedCount)
	if spawnCount <= 0 {
		r.registry.mutex.Unlock()
		return nil, false, nil
	}
	firstObjectID, err := peerSession.zone.ReserveObjectIDs(uint32(spawnCount))
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, true, fmt.Errorf("orcusServantReserve: %w", err)
	}
	castPlan := zonenpc.AttackPlan{
		SourceObjectID: objectID, SourcePosition: orcus.Plan.Position,
		Profile: zonenpc.ActionProfile{AnimationName: definition.AnimationName},
	}
	startPackets, err := npcraknet.StationaryCastStart(castPlan, timestamp)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, true, fmt.Errorf("orcusSpawnStart: %w", err)
	}
	steps := make([]raknet.ScheduledPacketProducer, 0, spawnCount+1)
	for index := 0; index < spawnCount; index++ {
		// Spawn creates the batch at its contact frame, then waits once (chunk 725).
		delay := definition.FirstSpawnDelay
		step := campaignOrcusServantStep{
			runtime: r, packet: packet, sessionKey: sessionKey, generation: generation,
			actionGeneration: orcus.ActionGeneration,
			orcusObjectID:    objectID, objectID: firstObjectID + uint32(index),
			timestamp: timestamp + uint64(delay/time.Millisecond), definition: definition,
		}
		steps = append(steps, raknet.ScheduledPacketProducer{Delay: delay, Produce: step.spawn})
	}
	castDuration := definition.FirstSpawnDelay + definition.SpawnInterval
	end := campaignOrcusSpawnEnd{
		request: campaignOrcusRequest{
			runtime: r, packet: packet, sessionKey: sessionKey, generation: generation,
			objectID: objectID, timestamp: timestamp + uint64(castDuration/time.Millisecond),
		},
		actionGeneration: orcus.ActionGeneration,
	}
	steps = append(steps, raknet.ScheduledPacketProducer{
		Delay: castDuration, Produce: end.produce,
	})
	state := previousState
	state.nextSpawnTimestamp = timestamp + uint64(definition.Cooldown/time.Millisecond)
	peerSession.campaignNPCOrcusStates[objectID] = state
	r.registry.sessions[sessionKey] = peerSession
	cancel, err := scheduleNPCProducers(r.registry, packet, steps)
	if err == nil && cancel == nil {
		err = errors.New("nil cancellation")
	}
	r.registry.mutex.Unlock()
	if err != nil {
		r.restoreOrcusState(sessionKey, generation, objectID, state, previousState)
		r.releaseAction(sessionKey, generation, objectID)
		return nil, true, fmt.Errorf("orcusServantSchedule: %w", err)
	}
	return startPackets, true, nil
}

// Build 103 phase 4528 uses condition 733 for Ground Slam and melee.
func (e campaignNPCActionRuntime) closestOrcusTargetLocked(world *zone.Zone, actor zonenpc.Snapshot, radius float32) (zone.NPCTarget, error) {
	at := e.now()
	var closest zone.NPCTarget
	limit := radius * radius
	for _, candidate := range world.LiveNPCTargetsForNPC(actor.Plan.ObjectID) {
		target, err := e.registry.sampleNPCTargetLocked(world, candidate, at)
		if err != nil {
			return zone.NPCTarget{}, fmt.Errorf("orcusSample: %w", err)
		}
		distance := target.Position.Sub(actor.Plan.Position).LengthSquared()
		if distance > limit || (distance == limit && closest.ObjectID != 0) {
			continue
		}
		closest, limit = target, distance
	}
	return closest, nil
}

func (r campaignNPCActionRuntime) produceOrcusAbility(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, bool, error) {
	request := campaignOrcusRequest{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, timestamp: timestamp,
	}
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceActive(generation, objectID)
	if !isCurrent {
		r.registry.mutex.RUnlock()
		return nil, false, nil
	}
	orcus, isOrcusFound := peerSession.zone.NPCs().NPC(objectID)
	_, isOrcus := zonenpc.OrcusGroundSlamProfile(orcus.Plan.NounName)
	isSilenced := isOrcusFound &&
		peerSession.zone.NPCs().SilenceRemaining(objectID, r.now()) > 0
	r.registry.mutex.RUnlock()
	if !isOrcusFound || !isOrcus || isSilenced {
		return nil, false, nil
	}
	isDeferred, err := r.pursuit.deferAction(
		packet, sessionKey, generation, objectID, timestamp, request.resume,
	)
	if err != nil {
		return nil, true, fmt.Errorf("orcusAbilityStun: %w", err)
	}
	if isDeferred {
		return nil, true, nil
	}

	r.registry.mutex.Lock()
	peerSession, isFound = r.registry.sessions[sessionKey]
	isCurrent = isFound && peerSession.isCampaignNPCSourceActive(generation, objectID)
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, true, nil
	}
	orcus, isOrcusFound = peerSession.zone.NPCs().NPC(objectID)
	if !isOrcusFound || orcus.IsDefeated {
		r.registry.mutex.Unlock()
		r.releaseAction(sessionKey, generation, objectID)
		return nil, true, nil
	}
	if peerSession.campaignNPCOrcusStates == nil {
		peerSession.campaignNPCOrcusStates = make(map[uint32]campaignOrcusState)
	}
	state := peerSession.campaignNPCOrcusStates[objectID]
	var target zone.NPCTarget
	if timestamp >= state.nextGroundSlamTimestamp {
		target, err = r.closestOrcusTargetLocked(peerSession.zone, orcus, 5)
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, true, fmt.Errorf("slamTarget: %w", err)
		}
	}
	isGroundSlam := target.ObjectID != 0
	profile, isProfileFound := zonenpc.OrcusGroundSlamProfile(orcus.Plan.NounName)
	if !isGroundSlam {
		if timestamp < state.nextDiseaseTimestamp {
			r.registry.mutex.Unlock()
			return nil, false, nil
		}
		target, isFound = peerSession.campaignNPCAttackTarget(generation, objectID, orcus.TargetObjectID)
		if !isFound {
			r.registry.mutex.Unlock()
			return nil, false, nil
		}
		profile, isProfileFound = zonenpc.OrcusDiseaseConeProfile(orcus.Plan.NounName)
	}
	if !isProfileFound {
		r.registry.mutex.Unlock()
		return nil, false, nil
	}
	orcus.TargetObjectID = target.ObjectID
	profile = zonenpc.RankedActionProfile(profile, orcus.Plan)
	plan, planErr := r.planOrcusAbility(orcus, target, profile, isGroundSlam)
	if planErr != nil {
		r.registry.mutex.Unlock()
		return r.pursueOrcusAbility(request, orcus, target, profile)
	}
	previousState := state
	state.area = orcusAttackArea{
		actionGeneration: plan.ActionGeneration, until: r.now().Add(profile.ReleaseDelay),
		origin: plan.SourcePosition, radius: profile.Radius, angle: profile.Angle,
	}
	if isGroundSlam {
		state.nextGroundSlamTimestamp = timestamp +
			uint64(profile.Cooldown/time.Millisecond)
	} else {
		state.nextDiseaseTimestamp = timestamp +
			uint64(profile.Cooldown/time.Millisecond)
	}
	peerSession.campaignNPCOrcusStates[objectID] = state
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()

	packets, err := r.startOrcusAbility(request, plan, isGroundSlam)
	if err != nil {
		r.restoreOrcusState(sessionKey, generation, objectID, state, previousState)
		r.releaseAction(sessionKey, generation, objectID)
		return nil, true, fmt.Errorf("orcusAbilityStart: %w", err)
	}
	return packets, true, nil
}

func (r campaignNPCActionRuntime) planOrcusAbility(
	orcus zonenpc.Snapshot, target zone.NPCTarget,
	profile zonenpc.ActionProfile, isGroundSlam bool,
) (zonenpc.AttackPlan, error) {
	if isGroundSlam {
		plan, err := zonenpc.PlanAttackWithProfile(
			orcus, target.ObjectID, target.Position, profile, target.ActorFootprintRadius,
		)
		if err != nil {
			return zonenpc.AttackPlan{}, fmt.Errorf("orcusGroundSlamPlan: %w", err)
		}
		return plan, nil
	}
	plan, err := zonenpc.PlanControlWithProfile(
		orcus, target.ObjectID, target.Position, profile, target.ActorFootprintRadius,
	)
	if err != nil {
		return zonenpc.AttackPlan{}, fmt.Errorf("orcusDiseasePlan: %w", err)
	}
	return plan, nil
}

func (r campaignNPCActionRuntime) pursueOrcusAbility(
	request campaignOrcusRequest, orcus zonenpc.Snapshot,
	target zone.NPCTarget, profile zonenpc.ActionProfile,
) ([][]byte, bool, error) {
	action, err := campaignNPCActionWithProfile(
		orcus.Plan, target.ObjectID, target.Position, profile,
		target.ActorFootprintRadius,
	)
	if err != nil || !action.IsPursuitNeeded {
		r.releaseAction(request.sessionKey, request.generation, request.objectID)
		return nil, true, nil
	}
	packets, err := npcraknet.Pursuit(action)
	if err != nil {
		return nil, true, fmt.Errorf("orcusAbilityPursuitMarshal: %w", err)
	}
	err = r.pursuit.schedule(
		request.packet, request.sessionKey, request.generation, request.objectID,
		request.timestamp, action.TargetPosition, action.Profile, request.resume,
	)
	if err != nil {
		r.releaseAction(request.sessionKey, request.generation, request.objectID)
		return nil, true, fmt.Errorf("orcusAbilityPursuitSchedule: %w", err)
	}
	return packets, true, nil
}

func (r campaignNPCActionRuntime) startOrcusAbility(
	request campaignOrcusRequest, plan zonenpc.AttackPlan, isGroundSlam bool,
) ([][]byte, error) {
	packets, err := r.startNPCAttack(request.sessionKey, request.generation, plan, request.timestamp)
	if err != nil {
		return nil, fmt.Errorf("orcusAttackStart: %w", err)
	}
	schedule := campaignConeSchedule{
		runtime: r, packet: request.packet, sessionKey: request.sessionKey,
		generation: request.generation, objectID: request.objectID,
		actionGeneration: plan.ActionGeneration,
		timestamp:        request.timestamp, nextDelay: plan.Profile.ReleaseDelay,
		plan: plan,
	}
	producers := make([]raknet.ScheduledPacketProducer, 0, 8)
	reductionExpiresAt := time.Time{}
	if isGroundSlam {
		reductionExpiresAt = r.now().Add(plan.Profile.ReleaseDelay)
		r.registry.mutex.Lock()
		peerSession, isFound := r.registry.sessions[request.sessionKey]
		isCurrent := isFound && peerSession.isCampaignNPCSourceActive(
			request.generation, request.objectID,
		)
		if !isCurrent {
			r.registry.mutex.Unlock()
			return nil, errors.New("Orcus ground slam source unavailable")
		}
		err = peerSession.zone.NPCs().ApplyVerdanthShield(
			request.objectID, plan.Profile.SelfDamageReduction, reductionExpiresAt,
		)
		if err == nil {
			r.registry.sessions[request.sessionKey] = peerSession
		}
		r.registry.mutex.Unlock()
		if err != nil {
			return nil, fmt.Errorf("orcusGroundSlamReduction: %w", err)
		}
		shieldPacket, shieldErr := npcraknet.ShieldEffectAsset(
			request.objectID, 0, "verdanth_boss_shield.ServerEventDef", false,
		)
		if shieldErr != nil {
			r.clearOrcusDamageReduction(request, reductionExpiresAt)
			return nil, fmt.Errorf("orcusGroundSlamShield: %w", shieldErr)
		}
		castPacket, castErr := raknet.MarshalApplication(raknet.ObjectPresentationMessage{
			Asset: util.HashID("verdanth_bosspit_effect.ServerEventDef"), ObjectID: plan.SourceObjectID,
		})
		if castErr != nil {
			r.clearOrcusDamageReduction(request, reductionExpiresAt)
			return nil, fmt.Errorf("orcusGroundSlamCast: %w", castErr)
		}
		packets = append(packets, shieldPacket, castPacket)
		end := campaignOrcusReductionEnd{
			request: request, expiresAt: reductionExpiresAt,
		}
		for _, delay := range [...]time.Duration{plan.Profile.HitDelay, 3250 * time.Millisecond, 4300 * time.Millisecond, 5200 * time.Millisecond} {
			pulse := schedule
			pulse.hitDelay = delay
			producers = append(producers, raknet.ScheduledPacketProducer{Delay: delay, Produce: pulse.hit})
		}
		producers = append(producers, raknet.ScheduledPacketProducer{Delay: plan.Profile.ReleaseDelay, Produce: end.produce})
	} else {
		producers = append(producers, schedule.diseasePulses()...)
	}
	producers = append(producers, raknet.ScheduledPacketProducer{
		Delay: plan.Profile.ReleaseDelay, Produce: schedule.next,
	})
	cancel, err := scheduleNPCProducers(r.registry, request.packet, producers)
	if err == nil && cancel == nil {
		err = errors.New("nil cancellation")
	}
	if err != nil {
		if isGroundSlam {
			r.clearOrcusDamageReduction(request, reductionExpiresAt)
		}
		return nil, fmt.Errorf("orcusAbilitySchedule: %w", err)
	}
	return packets, nil
}

func (r campaignNPCActionRuntime) clearOrcusDamageReduction(
	request campaignOrcusRequest, expiresAt time.Time,
) {
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[request.sessionKey]
	if isFound && peerSession.generation == request.generation &&
		peerSession.zone != nil && peerSession.zone.NPCs() != nil {
		peerSession.zone.NPCs().ClearVerdanthShield(request.objectID, expiresAt)
		r.registry.sessions[request.sessionKey] = peerSession
	}
	r.registry.mutex.Unlock()
}

func (r campaignNPCActionRuntime) restoreOrcusState(
	sessionKey string, generation uint64, objectID uint32,
	expected campaignOrcusState, previous campaignOrcusState,
) {
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	if isFound && peerSession.generation == generation &&
		peerSession.campaignNPCOrcusStates[objectID] == expected {
		peerSession.campaignNPCOrcusStates[objectID] = previous
		r.registry.sessions[sessionKey] = peerSession
	}
	r.registry.mutex.Unlock()
}
