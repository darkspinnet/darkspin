package gameplay

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

const campaignResurrectionWindup = time.Second

type campaignResurrectionSchedule struct {
	runtime          campaignNPCActionRuntime
	packet           raknet.Packet
	sessionKey       string
	generation       uint64
	actionGeneration uint64
	sourceObjectID   uint32
	targetObjectID   uint32
	timestamp        uint64
	profile          zonenpc.ActionProfile
}

type campaignRezzerFleeStep struct {
	runtime    campaignNPCActionRuntime
	packet     raknet.Packet
	sessionKey string
	generation uint64
	objectID   uint32
	timestamp  uint64
}

func (e campaignRezzerFleeStep) produce(
	timestamp uint64,
) ([][]byte, error) {
	profile, isFound := e.runtime.rezzerGhostlyBoltProfile(
		e.sessionKey, e.generation, e.objectID,
	)
	if !isFound {
		e.runtime.releaseAction(e.sessionKey, e.generation, e.objectID)
		return nil, nil
	}
	return e.runtime.produceZelemShotWithProfile(
		e.packet, e.sessionKey, e.generation, e.objectID, timestamp, profile,
	)
}

func (r campaignNPCActionRuntime) rezzerGhostlyBoltProfile(
	sessionKey string, generation uint64, objectID uint32,
) (zonenpc.ActionProfile, bool) {
	r.registry.mutex.RLock()
	defer r.registry.mutex.RUnlock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	if !isFound || !peerSession.isCampaignNPCSourceActive(generation, objectID) {
		return zonenpc.ActionProfile{}, false
	}
	source, isFound := peerSession.zone.NPCs().NPC(objectID)
	if !isFound {
		return zonenpc.ActionProfile{}, false
	}
	profile, isProfileFound := zonenpc.RezzerGhostlyBoltProfile(source.Plan.NounName)
	return campaignAffixActionProfile(source.Plan, profile, isProfileFound)
}

func (r campaignNPCActionRuntime) produceRezzerFallback(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, error) {
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceActive(generation, objectID)
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	source, isSourceFound := peerSession.zone.NPCs().NPC(objectID)
	profile, isProfileFound := zonenpc.RezzerGhostlyBoltProfile(source.Plan.NounName)
	target, isTargetFound := peerSession.campaignNPCTarget(
		generation, source.TargetObjectID,
	)
	if !isSourceFound || !isProfileFound || !isTargetFound ||
		peerSession.zone.NPCRandom() == nil {
		r.registry.mutex.Unlock()
		r.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	profile = zonenpc.ApplyAffixTiming(profile, source.Plan)
	if movementProfile, isFound := zonenpc.ActionProfileForPlan(source.Plan); isFound {
		profile.MovementSpeed = movementProfile.MovementSpeed
	}
	action, err := zonenpc.PlanActionWithProfile(
		campaignNPCActionCommand(
			source.Plan, target.ObjectID, target.Position, target.ActorFootprintRadius,
		),
		profile,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		r.releaseAction(sessionKey, generation, objectID)
		return nil, fmt.Errorf("enemyRezzerFallbackPlan: %w", err)
	}
	if action.IsPursuitNeeded {
		r.registry.mutex.Unlock()
		pursuitPackets, marshalErr := npcraknet.Pursuit(action)
		if marshalErr != nil {
			r.releaseAction(sessionKey, generation, objectID)
			return nil, fmt.Errorf("enemyRezzerFallbackPursuit: %w", marshalErr)
		}
		step := campaignRezzerFleeStep{
			runtime: r, packet: packet, sessionKey: sessionKey,
			generation: generation, objectID: objectID, timestamp: timestamp,
		}
		scheduleErr := r.pursuit.schedule(
			packet, sessionKey, generation, objectID, timestamp,
			target.Position, action.Profile, step.produce,
		)
		if scheduleErr != nil {
			r.releaseAction(sessionKey, generation, objectID)
			return nil, fmt.Errorf("enemyRezzerFallbackSchedule: %w", scheduleErr)
		}
		return pursuitPackets, nil
	}
	if zonegeometry.Distance(source.Plan.Position, target.Position) > 10 {
		r.registry.mutex.Unlock()
		return r.produceZelemShotWithProfile(
			packet, sessionKey, generation, objectID, timestamp, profile,
		)
	}
	destination, isDestinationFound, err := campaignChronoStrikerFleeDestination(
		source.Plan.Position, target.Position,
		peerSession.zone.NPCRandom().Float64,
		func(candidate game.Vec3) (game.Vec3, bool, error) {
			return zoneaction.NPCFearDestination(
				peerSession.zone.Navigation(), source.Plan.Position, candidate,
				source.NavigationRadius(), source.Navigation,
			)
		},
	)
	r.registry.mutex.Unlock()
	if err != nil {
		return nil, fmt.Errorf("enemyRezzerFleeDestination: %w", err)
	}
	if !isDestinationFound || zonegeometry.Distance(
		source.Plan.Position, destination,
	) < source.Plan.NPCProfile.FootprintRadius {
		return r.produceZelemShotWithProfile(
			packet, sessionKey, generation, objectID, timestamp, profile,
		)
	}
	fleeProfile := zonenpc.ActionProfile{
		Family: zonenpc.ActionProjectile, AbilityName: "GhostlyBoltFlee",
		MovementSpeed: profile.MovementSpeed,
		Range:         source.Plan.NPCProfile.FootprintRadius,
	}
	fleeAction := zonenpc.FirstActionPlan{
		ObjectID: objectID, TargetObjectID: target.ObjectID,
		SourcePosition: source.Plan.Position, TargetPosition: destination,
		Profile: fleeProfile, IsPursuitNeeded: true,
	}
	pursuitPackets, err := npcraknet.Pursuit(fleeAction)
	if err != nil {
		return nil, fmt.Errorf("enemyRezzerFleeMarshal: %w", err)
	}
	step := campaignRezzerFleeStep{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, timestamp: timestamp,
	}
	err = r.pursuit.schedule(
		packet, sessionKey, generation, objectID, timestamp,
		destination, fleeProfile, step.produce,
	)
	if err != nil {
		return nil, fmt.Errorf("enemyRezzerFleeSchedule: %w", err)
	}
	return pursuitPackets, nil
}

func (e campaignResurrectionSchedule) fail(
	step string, err error,
) ([][]byte, error) {
	e.runtime.releaseAction(e.sessionKey, e.generation, e.sourceObjectID)
	return nil, fmt.Errorf("%s: %w", step, err)
}

func isRezzerCorpseEligible(member gameplayPeerSession, source, corpse zonenpc.Snapshot) bool {
	objectID := corpse.Plan.ObjectID
	if objectID == source.Plan.ObjectID || !corpse.CanRevive() ||
		corpse.Faction != source.Faction ||
		member.zone.NPCs().IsCorpseFading(objectID) {
		return false
	}
	return hasRetainedNoncriticalCorpse(member, objectID)
}

func (e campaignResurrectionSchedule) cast() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && member.isCampaignNPCSourceGenerationActive(e.generation, e.sourceObjectID, e.actionGeneration)
	isAbleToCast := isCurrent && member.isCampaignNPCActionActiveAt(e.generation, e.sourceObjectID, e.runtime.now())
	if isAbleToCast {
		corpse, isCorpseFound := member.zone.NPCs().NPC(e.targetObjectID)
		isAbleToCast = isCorpseFound && corpse.CanRevive()
	}
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	nextDelay := max(e.profile.HitDelay, e.profile.ReleaseDelay) - campaignResurrectionWindup
	if !isAbleToCast {
		err := scheduleNPCProducer(e.runtime.registry, e.packet, nextDelay, e.next)
		if err != nil {
			return e.fail("resurrectInterrupted", err)
		}
		return nil, nil
	}
	packets, err := npcraknet.ResurrectionCast(e.sourceObjectID, e.targetObjectID, e.profile,
		e.timestamp+uint64(campaignResurrectionWindup/time.Millisecond))
	if err != nil {
		return e.fail("enemyResurrectCast", err)
	}
	producers := []raknet.ScheduledPacketProducer{
		{Delay: e.profile.HitDelay - campaignResurrectionWindup, Produce: e.hit},
		{Delay: nextDelay, Produce: e.next},
	}
	cancel, err := scheduleNPCProducers(e.runtime.registry, e.packet, producers)
	if err == nil && cancel == nil {
		err = errors.New("nil cancellation")
	}
	if err != nil {
		return e.fail("resurrectHitSchedule", err)
	}
	return packets, nil
}

func (e campaignResurrectionSchedule) hit() ([][]byte, error) {
	isDeferred, err := e.runtime.pursuit.deferCommit(
		e.packet, e.sessionKey, e.generation, e.sourceObjectID, e.hit,
	)
	if err != nil {
		return e.fail("enemyResurrectDefer", err)
	}
	if isDeferred {
		return nil, nil
	}
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceGenerationActive(
		e.generation, e.sourceObjectID, e.actionGeneration,
	)
	if !isCurrent {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	source, isSourceFound := peerSession.zone.NPCs().NPC(e.sourceObjectID)
	corpse, isCorpseFound := peerSession.zone.NPCs().NPC(e.targetObjectID)
	if !isSourceFound || !isCorpseFound || !isRezzerCorpseEligible(peerSession, source, corpse) ||
		zonegeometry.Distance(source.Plan.Position, corpse.Plan.Position) > e.profile.Range {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	revived, isRevived, err := peerSession.zone.ResurrectNPCWithoutLoot(
		context.Background(), e.targetObjectID, e.profile.HealFraction,
	)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return e.fail("enemyResurrectApply", err)
	}
	if !isRevived {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	if zonenpc.HasStalkerResurrection(revived.Plan) {
		hunter, isTargeted, targetErr := peerSession.zone.NPCs().Retarget(revived.Plan.ObjectID, zonenpc.Target{
			ObjectID: peerSession.deployedObjectID, Position: game.Vec3(peerSession.playerPosition),
			FootprintRadius: peerSession.deployedCampaignFootprintRadius(),
			Faction:         zonenpc.FactionPlayerAligned, IsAlive: true,
			Owner: zonenpc.ActionOwner{UserID: peerSession.binding.UserID, PeerGeneration: e.generation},
		})
		e.runtime.registry.mutex.Unlock()
		if targetErr != nil {
			e.runtime.logger.Printf("RakNet revived hunter target unavailable object=%d: %v", revived.Plan.ObjectID, targetErr)
		}
		if !isTargeted {
			hunter = revived
		}
		packets, hitErr := npcraknet.ResurrectionHit(e.sourceObjectID, hunter, e.profile)
		if hitErr != nil {
			return e.fail("hunterHit", hitErr)
		}
		timestamp := e.timestamp + uint64(e.profile.HitDelay/time.Millisecond)
		animation, animationErr := npcraknet.AnimationState(hunter.Plan.ObjectID, campaignSelfResurrectionAnimation, timestamp)
		if animationErr != nil {
			return e.fail("hunterAnimation", animationErr)
		}
		return append(packets, animation), nil
	}
	_, _, err = peerSession.zone.NPCs().AcquireTarget(
		revived.Plan.ObjectID, peerSession.deployedObjectID,
	)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return e.fail("enemyResurrectTarget", err)
	}
	isStarted := false
	revived, isStarted, _, err = peerSession.zone.NPCs().StartAction(
		revived.Plan.ObjectID,
		zonenpc.ActionOwner{
			UserID:         peerSession.binding.UserID,
			PeerGeneration: e.generation,
		},
		peerSession.deployedObjectID,
	)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return e.fail("enemyResurrectAction", err)
	}
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	packets, err := npcraknet.ResurrectionHit(
		e.sourceObjectID, revived, e.profile,
	)
	if err != nil {
		e.runtime.logger.Printf(
			"RakNet resurrection presentation omitted source=%d target=%d: %v",
			e.sourceObjectID, revived.Plan.ObjectID, err,
		)
		packets = nil
	}
	if isStarted && e.packet.ScheduleFunc != nil {
		step := campaignNPCFirstActionStep{
			runtime: e.runtime, packet: e.packet, sessionKey: e.sessionKey,
			generation: e.generation, objectID: revived.Plan.ObjectID,
			actionGeneration: revived.ActionGeneration,
			timestamp:        e.timestamp + uint64(e.profile.HitDelay/time.Millisecond),
		}
		scheduleErr := scheduleNPCProducer(e.runtime.registry, e.packet, 0, step.produce)
		if scheduleErr != nil {
			e.runtime.releaseAction(
				e.sessionKey, e.generation, revived.Plan.ObjectID,
			)
			e.runtime.logger.Printf(
				"RakNet resurrected enemy action not scheduled object=%d: %v",
				revived.Plan.ObjectID, scheduleErr,
			)
		}
	}
	return packets, nil
}

func (e campaignResurrectionSchedule) next() ([][]byte, error) {
	if !e.runtime.isActionCurrent(e.sessionKey, e.generation, e.sourceObjectID, e.actionGeneration) {
		return nil, nil
	}
	nextDelay := max(e.profile.HitDelay, e.profile.ReleaseDelay)
	timestamp := e.timestamp + uint64(nextDelay/time.Millisecond)
	packets, err := e.runtime.produceRezzerFallback(
		e.packet, e.sessionKey, e.generation, e.sourceObjectID, timestamp,
	)
	if err != nil {
		return e.fail("enemyResurrectFallback", err)
	}
	return packets, nil
}

func (e campaignResurrectionSchedule) retry() ([][]byte, error) {
	packets, err := e.runtime.produceResurrection(
		e.packet, e.sessionKey, e.generation, e.sourceObjectID, e.timestamp,
	)
	if err != nil {
		return e.fail("enemyResurrectRetry", err)
	}
	return packets, nil
}

func (r campaignNPCActionRuntime) produceResurrection(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, error) {
	step := campaignResurrectionSchedule{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, sourceObjectID: objectID,
	}
	packets, err := step.approach(timestamp)
	if err != nil {
		return nil, fmt.Errorf("resurrectApproach: %w", err)
	}
	return packets, nil
}

func (e campaignResurrectionSchedule) approach(timestamp uint64) ([][]byte, error) {
	r, packet, sessionKey := e.runtime, e.packet, e.sessionKey
	generation, objectID := e.generation, e.sourceObjectID
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		peerSession.isCampaignNPCSourceActive(generation, objectID)
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	source, isSourceFound := peerSession.zone.NPCs().NPC(objectID)
	if e.actionGeneration != 0 && source.ActionGeneration != e.actionGeneration {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	profile, isProfileFound := zonenpc.ActionProfileForPlan(source.Plan)
	if !isSourceFound || !isProfileFound || profile.Family != zonenpc.ActionResurrect {
		r.registry.mutex.Unlock()
		r.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	silenceRemaining := peerSession.zone.NPCs().SilenceRemaining(objectID, r.now())
	if silenceRemaining > 0 {
		r.registry.mutex.Unlock()
		schedule := campaignResurrectionSchedule{
			runtime: r, packet: packet, sessionKey: sessionKey,
			generation: generation, sourceObjectID: objectID,
			timestamp: timestamp, profile: profile,
		}
		cancel, err := scheduleNPCProducers(r.registry, packet, []raknet.ScheduledPacketProducer{{
			Delay: silenceRemaining, Produce: schedule.retry,
		}})
		if err == nil && cancel == nil {
			err = errors.New("nil cancellation")
		}
		if err != nil {
			r.releaseAction(sessionKey, generation, objectID)
			return nil, fmt.Errorf("enemyResurrectSilenceSchedule: %w", err)
		}
		return nil, nil
	}
	if peerSession.campaignNPCResurrectionReadiness == nil {
		peerSession.campaignNPCResurrectionReadiness = make(map[uint32]uint64)
	}
	readyTimestamp := peerSession.campaignNPCResurrectionReadiness[objectID]
	if readyTimestamp > timestamp {
		r.registry.mutex.Unlock()
		return r.produceRezzerFallback(
			packet, sessionKey, generation, objectID, timestamp,
		)
	}
	const rezzerCorpseSearchRadius = 20
	candidates := peerSession.zone.NPCs().DefeatedCandidates(
		source.Plan.Position, rezzerCorpseSearchRadius,
	)
	var selectedCorpse zonenpc.Snapshot
	for _, corpse := range candidates {
		if e.targetObjectID != 0 && corpse.Plan.ObjectID != e.targetObjectID {
			continue
		}
		if isRezzerCorpseEligible(peerSession, source, corpse) {
			selectedCorpse = corpse
			break
		}
	}
	corpseID := selectedCorpse.Plan.ObjectID
	if corpseID != 0 && selectedCorpse.Plan.Position.Sub(source.Plan.Position).Length() > profile.Range {
		r.registry.mutex.Unlock()
		e.targetObjectID, e.actionGeneration = corpseID, source.ActionGeneration
		plan := zonenpc.AttackPlan{
			SourceObjectID: objectID, TargetObjectID: corpseID, ActionGeneration: source.ActionGeneration,
			SourcePosition: source.Plan.Position, TargetPosition: selectedCorpse.Plan.Position, Profile: profile,
		}
		packets, err := r.pursuit.approachSpell(packet, sessionKey, generation, timestamp, plan, e.approach)
		if err != nil {
			r.releaseActionGeneration(sessionKey, generation, objectID, source.ActionGeneration)
			return nil, fmt.Errorf("resurrectMove: %w", err)
		}
		return packets, nil
	}
	if corpseID != 0 {
		peerSession.campaignNPCResurrectionReadiness[objectID] =
			timestamp + uint64(profile.RollCooldown(peerSession.zone.NPCRandom())/time.Millisecond)
		r.registry.sessions[sessionKey] = peerSession
	}
	r.registry.mutex.Unlock()
	schedule := campaignResurrectionSchedule{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, sourceObjectID: objectID,
		actionGeneration: source.ActionGeneration, timestamp: timestamp, profile: profile,
	}
	if corpseID == 0 {
		return r.produceRezzerFallback(
			packet, sessionKey, generation, objectID, timestamp,
		)
	}
	schedule.targetObjectID = corpseID
	err := scheduleNPCProducer(r.registry, packet, campaignResurrectionWindup, schedule.cast)
	if err != nil {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, fmt.Errorf("enemyResurrectSchedule: %w", err)
	}
	return nil, nil
}
