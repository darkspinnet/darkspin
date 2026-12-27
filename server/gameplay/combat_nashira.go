package gameplay

import (
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sporenet"
	zonedifficulty "github.com/darkspinnet/darkspin/server/zone/difficulty"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
	zoneprojection "github.com/darkspinnet/darkspin/server/zone/projection"
)

// Build 103's toss continuation (chunk 630) resolves the blast before
// ShadowToss's callback (chunk 689) decides whether to summon a fiend.
func (e campaignNPCLobSchedule) shadowTossImpact(member *gameplayPeerSession) ([][]byte, sporenet.PlayerStatDelta, bool, error) {
	stats := sporenet.PlayerStatDelta{}
	var packets [][]byte
	world := member.zone
	source, isFound := world.NPCs().LiveNPC(e.objectID)
	if !isFound {
		return nil, stats, false, nil
	}
	now := e.runtime.now()
	targets := world.LiveNPCTargetsForAttack(e.objectID, e.plan.TargetObjectID)
	targets, err := e.runtime.registry.sampleNPCTargetsLocked(world, targets, now)
	if err != nil {
		return nil, stats, false, fmt.Errorf("shadowTossTargets: %w", err)
	}
	isHit := false
	for _, target := range campaignLobAreaTargets(world, targets, game.Vec3(e.toss.Destination), e.plan.Profile.Radius) {
		if e.runtime.isNPCTargetIntangibleLocked(member, target, now) {
			continue
		}
		isHit = true
		plan, err := zonenpc.PlanAreaAttackWithProfile(source, target.ObjectID, target.Position, e.plan.Profile)
		if err != nil {
			return packets, stats, isHit, fmt.Errorf("shadowTossPlan: %w", err)
		}
		result := e.result
		if target.ObjectID != e.plan.TargetObjectID {
			result, err = zonenpc.CommitAttack(world.NPCRandom(), plan, source.EffectiveCriticalRating(), e.runtime.program.Critical)
			if err != nil {
				return packets, stats, isHit, fmt.Errorf("shadowTossRoll: %w", err)
			}
		}
		hitPackets, hitStats, _, err := e.runtime.applyEnemyAreaAttackDamage(member, e.generation, plan, result, e.landingTimestamp())
		if err != nil {
			return packets, stats, isHit, fmt.Errorf("shadowTossDamage: %w", err)
		}
		packets = append(packets, hitPackets...)
		stats.PVEDamageTaken += hitStats.PVEDamageTaken
	}
	return packets, stats, isHit, nil
}

type campaignNashiraPanicStep struct {
	runtime          campaignNPCActionRuntime
	packet           raknet.Packet
	sessionKey       string
	generation       uint64
	objectID         uint32
	actionGeneration uint64
	timestamp        uint64
	isReleased       atomic.Bool
}

func (e *campaignNashiraPanicStep) produce() ([][]byte, error) {
	packets, err := e.resumeAt(e.timestamp)
	if err != nil {
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.objectID, e.actionGeneration)
		return packets, fmt.Errorf("panicRelease: %w", err)
	}
	return packets, nil
}

// Invalid contact and the scheduled release share one handoff to the next phase.
func (e *campaignNashiraPanicStep) resumeAt(timestamp uint64) ([][]byte, error) {
	if !e.isReleased.CompareAndSwap(false, true) {
		return nil, nil
	}
	step := campaignNPCFirstActionStep{
		runtime: e.runtime, packet: e.packet, sessionKey: e.sessionKey,
		generation: e.generation, objectID: e.objectID,
		actionGeneration: e.actionGeneration, timestamp: timestamp,
	}
	packets, err := step.produce()
	if err != nil {
		return packets, fmt.Errorf("panicNextAction: %w", err)
	}
	return packets, nil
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
	startedAt := r.now()
	isCorruptor := zonenpc.IsCorruptorNoun(nashira.Plan.NounName)
	profile, isProfileFound := zonenpc.NashiraPanicProfile(nashira.Plan.NounName)
	if !isProfileFound && isCorruptor {
		profile, isProfileFound = zonenpc.ActionProfileForPlan(nashira.Plan)
		isProfileFound = isProfileFound && profile.AbilityName == "ScaldronBoss_ShadowPanic"
	}
	target, isTargetFound := s.campaignNPCAttackTarget(
		generation, nashira.Plan.ObjectID, nashira.TargetObjectID,
	)
	isReady := nashira.IsNashiraPanicReady(startedAt)
	if isCorruptor {
		// Corruptor selection already owns the current phase's cooldown.
		isReady = true
	}
	if !isNashiraFound || !isProfileFound || !isReady || !isTargetFound {
		r.registry.mutex.Unlock()
		return nil, false, nil
	}
	target, targetErr := r.registry.sampleNPCTargetLocked(s.zone, target, startedAt)
	if targetErr != nil {
		r.registry.mutex.Unlock()
		return nil, false, fmt.Errorf("panicTarget: %w", targetErr)
	}
	distance := campaignNPCSurfaceDistance(nashira.Plan, target.Position, target.ActorFootprintRadius)
	if distance < profile.MinimumRange || distance > profile.Range {
		r.registry.mutex.Unlock()
		return nil, false, nil
	}
	r.registry.mutex.Unlock()

	plan := zonenpc.AttackPlan{
		ActionGeneration: nashira.ActionGeneration,
		SourceObjectID:   objectID, TargetObjectID: target.ObjectID,
		SourcePosition: nashira.Plan.Position, TargetPosition: target.Position,
		Profile: profile,
	}
	startPackets, err := r.startNPCAttack(sessionKey, generation, plan, timestamp)
	if err != nil {
		r.releaseActionGeneration(sessionKey, generation, objectID, nashira.ActionGeneration)
		return nil, true, fmt.Errorf("panicStart: %w", err)
	}
	next := &campaignNashiraPanicStep{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID,
		actionGeneration: nashira.ActionGeneration,
		timestamp:        timestamp + uint64(profile.ReleaseDelay/time.Millisecond),
	}
	hit := campaignNashiraFearStep{step: next, plan: plan, startedAt: startedAt,
		timestamp: timestamp + uint64(profile.HitDelay/time.Millisecond),
	}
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
