package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	zonedifficulty "github.com/darkspinnet/darkspin/server/zone/difficulty"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
	zoneprojection "github.com/darkspinnet/darkspin/server/zone/projection"
)

type campaignNashiraPanicStep struct {
	runtime          campaignNPCActionRuntime
	packet           raknet.Packet
	sessionKey       string
	generation       uint64
	objectID         uint32
	actionGeneration uint64
	timestamp        uint64
}

func (e campaignNashiraPanicStep) produce() ([][]byte, error) {
	step := campaignNPCFirstActionStep{
		runtime: e.runtime, packet: e.packet, sessionKey: e.sessionKey,
		generation: e.generation, objectID: e.objectID,
		actionGeneration: e.actionGeneration, timestamp: e.timestamp,
	}
	return step.produce()
}

func (r campaignNPCActionRuntime) produceNashiraPanic(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, bool, error) {
	r.registry.mutex.Lock()
	s, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && s.isCampaignNPCSourceActive(generation, objectID)
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, false, nil
	}
	nashira, isNashiraFound := s.zone.NPCs().NPC(objectID)
	isCorruptor := zonenpc.IsCorruptorNoun(nashira.Plan.NounName)
	profile, isProfileFound := zonenpc.NashiraPanicProfile(nashira.Plan.NounName)
	if !isProfileFound && isCorruptor {
		profile, isProfileFound = zonenpc.ActionProfileForPlan(nashira.Plan)
		isProfileFound = isProfileFound && profile.AbilityName == "ScaldronBoss_ShadowPanic"
	}
	target, isTargetFound := s.campaignNPCTarget(
		generation, nashira.TargetObjectID,
	)
	isReady := s.campaignNashiraPanicReadiness[objectID] <= timestamp
	if isCorruptor {
		// Corruptor selection already owns the current phase's cooldown.
		isReady = true
	}
	if !isNashiraFound || !isProfileFound || !isReady || !isTargetFound {
		r.registry.mutex.Unlock()
		return nil, false, nil
	}
	target, targetErr := r.registry.sampleNPCTargetLocked(s.zone, target, r.now())
	if targetErr != nil {
		r.registry.mutex.Unlock()
		return nil, false, fmt.Errorf("panicTarget: %w", targetErr)
	}
	distance := campaignNPCSurfaceDistance(nashira.Plan, target.Position, target.ActorFootprintRadius)
	if distance < profile.MinimumRange || distance > profile.Range {
		r.registry.mutex.Unlock()
		return nil, false, nil
	}
	if s.campaignNashiraPanicReadiness == nil {
		s.campaignNashiraPanicReadiness = make(map[uint32]uint64)
	}
	s.campaignNashiraPanicReadiness[objectID] = timestamp +
		uint64(profile.Cooldown/time.Millisecond)
	r.registry.sessions[sessionKey] = s
	r.registry.mutex.Unlock()

	startPackets, err := r.startNPCAttack(sessionKey, generation, zonenpc.AttackPlan{
		ActionGeneration: nashira.ActionGeneration,
		SourceObjectID:   objectID, TargetObjectID: target.ObjectID,
		SourcePosition: nashira.Plan.Position, TargetPosition: target.Position,
		Profile: profile,
	}, timestamp)
	if err != nil {
		return nil, true, fmt.Errorf("panicStart: %w", err)
	}
	next := campaignNashiraPanicStep{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID,
		actionGeneration: nashira.ActionGeneration,
		timestamp:        timestamp + uint64(profile.ReleaseDelay/time.Millisecond),
	}
	hit := campaignNashiraFearStep{step: next, profile: profile, targetObjectID: target.ObjectID}
	hit.step.timestamp = timestamp + uint64(profile.HitDelay/time.Millisecond)
	cancel, err := scheduleNPCProducers(r.registry, packet, []raknet.ScheduledPacketProducer{
		{Delay: profile.HitDelay, Produce: hit.produce},
		{Delay: profile.ReleaseDelay, Produce: next.produce},
	})
	if err == nil && cancel == nil {
		err = errors.New("panic cancellation unavailable")
	}
	if err != nil {
		r.releaseActionGeneration(
			sessionKey, generation, objectID, nashira.ActionGeneration,
		)
		return nil, true, fmt.Errorf("panicSchedule: %w", err)
	}
	return startPackets, true, nil
}

func (r campaignNPCActionRuntime) planCampaignNashiraFiend(
	s *gameplayPeerSession, casterObjectID uint32, position game.Vec3,
) ([]zonenpc.SpawnPlan, [][]byte, error) {
	if s == nil || s.zone == nil || s.zone.NPCs() == nil || casterObjectID == 0 {
		return nil, nil, errors.New("fiend spawn unavailable")
	}
	caster, isFound := s.zone.NPCs().NPC(casterObjectID)
	if !isFound || caster.IsDefeated {
		return nil, nil, nil
	}
	ownerObjectID := caster.Plan.OwnerObjectID
	if ownerObjectID == 0 {
		ownerObjectID = casterObjectID
	}
	nounName, isNounFound := zonenpc.NashiraFiendNoun(caster.Plan.NounName)
	profile, isProfileFound := zonenpc.NashiraFiendProfile(nounName)
	if !isNounFound || !isProfileFound {
		return nil, nil, nil
	}
	director := s.zone.DirectorDefinition()
	npcProfile, profileErr := zonedifficulty.ProjectOwnedSummon(director, nounName)
	if profileErr != nil {
		return nil, nil, fmt.Errorf("fiendDefinition: %w", profileErr)
	}
	// ProjectDirector already applies run difficulty and party health scaling
	// to the child profile, including its DifficultyDamageMultiplier. Retain
	// that projection rather than inheriting any caster stats or loot metadata.
	objectID, err := s.reserveCampaignObjectID()
	if err != nil {
		return nil, nil, fmt.Errorf("fiendReserve: %w", err)
	}
	position.X += 0.1
	plan := zonenpc.SpawnPlan{
		ObjectID: objectID, OwnerObjectID: ownerObjectID,
		NounName: nounName, Position: position,
		IsEncounterAuxiliary: true, NPCProfile: npcProfile,
		ActionProfile: profile, IsActionKnown: true,
	}
	targetObjectID := caster.TargetObjectID
	if targetObjectID == 0 {
		targetObjectID = s.deployedObjectID
	}
	if targetObjectID == 0 {
		return nil, nil, errors.New("fiend target unavailable")
	}
	plan, isAdded, err := s.zone.NPCs().AdmitNashiraFiend(plan, casterObjectID, targetObjectID)
	if err != nil {
		return nil, nil, fmt.Errorf("fiendAdd: %w", err)
	}
	if !isAdded {
		return nil, nil, nil
	}
	packets, err := npcraknet.TargetedSpawn(plan, targetObjectID)
	if err != nil {
		rollbackErr := s.zone.NPCs().RollbackAdd([]zonenpc.SpawnPlan{plan})
		return nil, nil, fmt.Errorf("fiendMarshal: %w", errors.Join(err, rollbackErr))
	}
	err = s.zone.PublishNPCSpawn(zoneprojection.NPCSpawn{
		Plans: []zonenpc.SpawnPlan{plan}, TargetObjectID: targetObjectID,
	}, s.binding.UserID, s.generation)
	if err != nil {
		rollbackErr := s.zone.NPCs().RollbackAdd([]zonenpc.SpawnPlan{plan})
		return nil, nil, fmt.Errorf(
			"fiendPublish: %w", errors.Join(err, rollbackErr),
		)
	}
	return []zonenpc.SpawnPlan{plan}, packets, nil
}
