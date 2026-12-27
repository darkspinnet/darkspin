package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/zone"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

type campaignNPCHealSchedule struct {
	runtime          campaignNPCActionRuntime
	packet           raknet.Packet
	sessionKey       string
	generation       uint64
	sourceObjectID   uint32
	targetObjectID   uint32
	timestamp        uint64
	profile          zonenpc.ActionProfile
	actionGeneration uint64
}

type campaignNPCRootedHealSchedule struct {
	runtime          campaignNPCActionRuntime
	packet           raknet.Packet
	sessionKey       string
	generation       uint64
	sourceObjectID   uint32
	timestamp        uint64
	profile          zonenpc.ActionProfile
	instance         *zone.Zone
	center           game.Vec3
	owner            zonenpc.ActionOwner
	actionGeneration uint64
}

func (e campaignNPCProjectileSchedule) waitThornDart(delay time.Duration) error {
	e.nextDelay = delay
	err := scheduleNPCProducer(e.runtime.registry, e.packet, delay, e.resumeThornDartPhase)
	if err != nil {
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.sourceObjectID, e.plan.ActionGeneration)
		return fmt.Errorf("thornDartWait: %w", err)
	}
	return nil
}

func (e campaignNPCProjectileSchedule) resumeThornDartPhase() ([][]byte, error) {
	packets, err := e.resumeZelem(e.timestamp + uint64(e.nextDelay/time.Millisecond))
	if err != nil {
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.sourceObjectID, e.plan.ActionGeneration)
		return nil, fmt.Errorf("thornDartResume: %w", err)
	}
	return packets, nil
}

func (e campaignNPCRootedHealSchedule) schedule(
	delay time.Duration, produce func() ([][]byte, error),
) error {
	cancel, err := scheduleNPCProducers(e.runtime.registry, e.packet, []raknet.ScheduledPacketProducer{{
		Delay: delay, Produce: produce,
	}})
	if err == nil && cancel == nil {
		err = errors.New("nil cancellation")
	}
	if err != nil {
		return fmt.Errorf("rootedHealSchedule: %w", err)
	}
	return nil
}

func (e campaignNPCRootedHealSchedule) next() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation &&
		peerSession.zone == e.instance &&
		peerSession.isCampaignNPCSourceGenerationActive(e.generation, e.sourceObjectID, e.actionGeneration)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	timestamp := e.timestamp + uint64(e.profile.Cooldown/time.Millisecond)
	packets, err := e.runtime.produceZelemShot(
		e.packet, e.sessionKey, e.generation, e.sourceObjectID, timestamp,
	)
	if err != nil {
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.sourceObjectID, e.actionGeneration)
		return nil, fmt.Errorf("rootedHealNextAction: %w", err)
	}
	return packets, nil
}

func (e campaignNPCRootedHealSchedule) tick() ([][]byte, error) {
	// A stale tick must never defer or release the actor's replacement action.
	control := campaignNPCControlResume{
		runtime: e.runtime.pursuit, packet: e.packet, sessionKey: e.sessionKey,
		generation: e.generation, objectID: e.sourceObjectID, instance: e.instance,
		npc: e.instance.NPCs(), owner: e.owner, actionGeneration: e.actionGeneration, resumeCommit: e.tick,
	}
	isDeferred, err := control.deferControl()
	if err != nil {
		return nil, fmt.Errorf("rootedHealDefer: %w", err)
	}
	if isDeferred {
		return nil, nil
	}
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation &&
		peerSession.zone == e.instance && peerSession.zone != nil &&
		peerSession.zone.NPCs() != nil
	if !isCurrent {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	actor, isActorFound := e.instance.NPCs().NPC(e.sourceObjectID)
	if !isActorFound || actor.ActionGeneration != e.actionGeneration {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	if !peerSession.isCampaignNPCSourceGenerationActive(e.generation, e.sourceObjectID, e.actionGeneration) {
		e.runtime.registry.mutex.Unlock()
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.sourceObjectID, e.actionGeneration)
		packets, err := npcraknet.RootedHealStop(e.sourceObjectID)
		if err != nil {
			return nil, fmt.Errorf("rootedHealDeactivate: %w", err)
		}
		return packets, nil
	}
	// Build 103 captures the caster position once, before the first wait.
	// Later ticks still query live allies around that cast position.
	targets := e.instance.NPCs().OtherSpeciesAlliesInSphere(
		e.sourceObjectID, e.center, e.profile.Radius,
	)
	if len(targets) == 0 {
		e.runtime.registry.mutex.Unlock()
		packets, stopErr := npcraknet.RootedHealStop(e.sourceObjectID)
		if stopErr != nil {
			return nil, fmt.Errorf("rootedHealStop: %w", stopErr)
		}
		err := e.schedule(e.profile.Cooldown, e.next)
		if err != nil {
			e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.sourceObjectID, e.actionGeneration)
			return nil, fmt.Errorf("rootedHealNext: %w", err)
		}
		return packets, nil
	}
	type healing struct {
		target zonenpc.Snapshot
		amount float32
	}
	healed := make([]healing, 0, len(targets))
	for _, candidate := range targets {
		if candidate.HitPoint >= candidate.Plan.NPCProfile.HitPoint {
			continue
		}
		projected, err := e.runtime.projectNPCHealing(peerSession, e.sourceObjectID, e.profile)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.sourceObjectID, e.actionGeneration)
			return nil, fmt.Errorf("rootedHealProject: %w", err)
		}
		updated, amount, err := peerSession.zone.NPCs().Heal(
			candidate.Plan.ObjectID, projected,
		)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.sourceObjectID, e.actionGeneration)
			return nil, fmt.Errorf("rootedHealApply: %w", err)
		}
		if amount > 0 {
			healed = append(healed, healing{target: updated, amount: amount})
		}
	}
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()

	packets := make([][]byte, 0, len(healed)*2)
	for _, applied := range healed {
		deltaPackets, err := npcraknet.HealDelta(
			e.sourceObjectID, applied.target, applied.amount,
		)
		if err != nil {
			e.runtime.logger.Printf(
				"RakNet campaign rooted heal presentation omitted source=%d target=%d: %v",
				e.sourceObjectID, applied.target.Plan.ObjectID, err,
			)
			continue
		}
		packets = append(packets, deltaPackets...)
	}
	nextTick := e
	nextTick.timestamp += uint64(e.profile.TickDuration / time.Millisecond)
	err = nextTick.schedule(e.profile.TickDuration, nextTick.tick)
	if err != nil {
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.sourceObjectID, e.actionGeneration)
		return nil, fmt.Errorf("rootedHealTick: %w", err)
	}
	return packets, nil
}

func (r campaignNPCActionRuntime) produceVerdanthBasicHealerRootedHeal(
	packet raknet.Packet, sessionKey string, generation uint64,
	source zonenpc.Snapshot, timestamp uint64,
) ([][]byte, bool, error) {
	profile, isProfileFound := zonenpc.VerdanthBasicHealerRootedHealProfile(
		source.Plan.NounName,
	)
	if !isProfileFound {
		return nil, false, nil
	}
	profile = zonenpc.ApplyAffixTiming(profile, source.Plan)
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		peerSession.isCampaignNPCSourceGenerationActive(generation, source.Plan.ObjectID, source.ActionGeneration) &&
		peerSession.zone != nil && peerSession.zone.NPCs() != nil
	if !isCurrent {
		r.registry.mutex.RUnlock()
		return nil, true, nil
	}
	if peerSession.zone.NPCs().SilenceRemaining(source.Plan.ObjectID, r.now()) > 0 {
		r.registry.mutex.RUnlock()
		return nil, false, nil
	}
	allies := peerSession.zone.NPCs().OtherSpeciesAlliesInSphere(
		source.Plan.ObjectID, source.Plan.Position, 12,
	)
	r.registry.mutex.RUnlock()
	if len(allies) == 0 {
		return nil, false, nil
	}
	startPackets, err := npcraknet.RootedHealStart(
		source.Plan.ObjectID, profile, timestamp,
	)
	if err != nil {
		r.releaseActionGeneration(sessionKey, generation, source.Plan.ObjectID, source.ActionGeneration)
		return nil, true, fmt.Errorf("rootedHealStartMarshal: %w", err)
	}
	schedule := campaignNPCRootedHealSchedule{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, sourceObjectID: source.Plan.ObjectID,
		timestamp: timestamp + uint64(profile.TickDuration/time.Millisecond), profile: profile,
		instance: peerSession.zone, center: source.Plan.Position,
		owner: source.ActionOwner, actionGeneration: source.ActionGeneration,
	}
	err = schedule.schedule(profile.TickDuration, schedule.tick)
	if err != nil {
		r.releaseActionGeneration(sessionKey, generation, source.Plan.ObjectID, source.ActionGeneration)
		return nil, true, fmt.Errorf("rootedHealStartSchedule: %w", err)
	}
	return startPackets, true, nil
}

func (e campaignNPCHealSchedule) hit() ([][]byte, error) {
	isDeferred, err := e.runtime.pursuit.deferCommit(
		e.packet, e.sessionKey, e.generation, e.sourceObjectID, e.hit,
	)
	if err != nil {
		return nil, fmt.Errorf("enemyHealDefer: %w", err)
	}
	if isDeferred {
		return nil, nil
	}
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation &&
		peerSession.isCampaignNPCSourceGenerationActive(e.generation, e.sourceObjectID, e.actionGeneration)
	if !isCurrent {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	target, isTargetFound := peerSession.zone.NPCs().NPC(e.targetObjectID)
	if !isTargetFound || target.IsDefeated || target.HitPoint <= 0 {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	projected, err := e.runtime.projectNPCHealing(peerSession, e.sourceObjectID, e.profile)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		e.runtime.releaseAction(e.sessionKey, e.generation, e.sourceObjectID)
		return nil, fmt.Errorf("enemyHealProject: %w", err)
	}
	healed, healedAmount, err := peerSession.zone.NPCs().Heal(
		e.targetObjectID, projected,
	)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		e.runtime.releaseAction(e.sessionKey, e.generation, e.sourceObjectID)
		return nil, fmt.Errorf("enemyHealApply: %w", err)
	}
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	if healedAmount <= 0 {
		return nil, nil
	}
	objectiveErr := peerSession.zone.RecordNPCHeal(
		peerSession.zone.Context(), e.sourceObjectID, e.targetObjectID,
		healedAmount,
	)
	if objectiveErr != nil {
		e.runtime.logger.Printf(
			"RakNet campaign NPC heal objective omitted source=%d target=%d: %v",
			e.sourceObjectID, e.targetObjectID, objectiveErr,
		)
	}
	packets, err := npcraknet.HealHit(
		e.sourceObjectID, healed, healedAmount, e.profile,
	)
	if err != nil {
		e.runtime.logger.Printf(
			"RakNet campaign NPC heal presentation omitted source=%d target=%d: %v",
			e.sourceObjectID, e.targetObjectID, err,
		)
		return nil, nil
	}
	return packets, nil
}

func (e campaignNPCHealSchedule) next() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && member.isCampaignNPCSourceGenerationActive(e.generation, e.sourceObjectID, e.actionGeneration)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	timestamp := e.timestamp + uint64(e.profile.ReleaseDelay/time.Millisecond)
	packets, err := e.runtime.produceEnemyMelee(
		e.packet, e.sessionKey, e.generation, e.sourceObjectID, timestamp,
	)
	if err != nil {
		e.runtime.releaseAction(e.sessionKey, e.generation, e.sourceObjectID)
		return nil, fmt.Errorf("enemyHealNext: %w", err)
	}
	return packets, nil
}

func (r campaignNPCActionRuntime) produceVerdanthSpecialTwoHeal(
	packet raknet.Packet, sessionKey string, generation uint64,
	source zonenpc.Snapshot, timestamp uint64,
) ([][]byte, bool, error) {
	profile, isProfileFound := zonenpc.VerdanthSpecialTwoDirectHealProfile(
		source.Plan.NounName,
	)
	castAt := r.now()
	if !isProfileFound || !source.IsMendingHealReady(castAt) {
		return nil, false, nil
	}
	profile = zonenpc.ApplyAffixTiming(profile, source.Plan)
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceGenerationActive(generation, source.Plan.ObjectID, source.ActionGeneration)
	if !isCurrent {
		r.registry.mutex.RUnlock()
		return nil, true, nil
	}
	if !peerSession.isCampaignNPCActionActiveAt(generation, source.Plan.ObjectID, castAt) ||
		peerSession.zone.NPCs().SilenceRemaining(source.Plan.ObjectID, castAt) > 0 {
		r.registry.mutex.RUnlock()
		return nil, false, nil
	}
	radius, healthFraction := source.MendingHealCondition()
	target, isTargetFound := peerSession.zone.NPCs().FirstLowHealthAlly(
		source, radius, healthFraction, castAt,
	)
	r.registry.mutex.RUnlock()
	if !isTargetFound || target.Plan.Position.Sub(source.Plan.Position).Length() >
		profile.Range+source.Plan.ActorFootprintRadius()+target.Plan.ActorFootprintRadius() {
		return nil, false, nil
	}
	castPackets, err := npcraknet.HealCast(
		source.Plan.ObjectID, target, profile, timestamp,
	)
	if err != nil {
		return nil, true, fmt.Errorf("enemyHealCastMarshal: %w", err)
	}
	npcSession := peerSession.zone.NPCs()
	remaining, isOpen := npcSession.CombatIdleWindow(source.Plan.ObjectID, source.ActionOwner, source.ActionGeneration, castAt)
	if isOpen {
		stops, isWindowSet, idleErr := prepareNPCIdleWindow(npcSession, source, castAt, profile.ReleaseDelay, remaining)
		if idleErr != nil {
			return nil, true, fmt.Errorf("mendingHealIdle: %w", idleErr)
		}
		if !isWindowSet {
			return nil, true, nil
		}
		castPackets = append(stops, castPackets...)
	}
	schedule := campaignNPCHealSchedule{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, sourceObjectID: source.Plan.ObjectID,
		targetObjectID: target.Plan.ObjectID, timestamp: timestamp,
		profile: profile, actionGeneration: source.ActionGeneration,
	}
	cancel, scheduleErr := scheduleNPCProducers(r.registry, packet, []raknet.ScheduledPacketProducer{
		{Delay: profile.HitDelay, Produce: schedule.hit},
		{Delay: profile.ReleaseDelay, Produce: schedule.next},
	})
	if scheduleErr == nil && cancel == nil {
		scheduleErr = errors.New("nil cancellation")
	}
	if scheduleErr != nil {
		r.releaseAction(sessionKey, generation, source.Plan.ObjectID)
		return nil, true, fmt.Errorf("enemyHealSchedule: %w", scheduleErr)
	}
	peerSession.zone.NPCs().PayMendingCooldown(source.Plan.ObjectID, source.ActionGeneration, profile, castAt)
	return castPackets, true, nil
}
