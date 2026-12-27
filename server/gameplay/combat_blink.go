package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zonenavigation "github.com/darkspinnet/darkspin/server/zone/navigation"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

const (
	scaldronBlinkCloseRange  = 4
	scaldronBlinkOutDuration = 400 * time.Millisecond
	scaldronBlinkInDuration  = 250 * time.Millisecond
	scaldronBlinkRest        = 400 * time.Millisecond
	scaldronBlinkChance      = float32(0.05)
	scaldronBlinkRecheck     = 250 * time.Millisecond
)

// These are consecutive hits, not ranked timings. AttackBlink adds its
// timetoblinkin to each melee-template hit (Abilities/0x923BCCB3.lua).
var scaldronBlinkHitDelays = [...]time.Duration{
	133 * time.Millisecond, 266 * time.Millisecond, 400 * time.Millisecond,
	533 * time.Millisecond, 666 * time.Millisecond, 800 * time.Millisecond,
	933 * time.Millisecond, 1066 * time.Millisecond,
}

type campaignScaldronBlinkHitStep struct {
	attack campaignNPCAttackSchedule
	isLast bool
}

type campaignScaldronBlinkBurstRun struct {
	startedAt      time.Time
	isCooldownPaid bool
	isAborted      bool
}

func (e campaignScaldronBlinkHitStep) produce() ([][]byte, error) {
	// The shared melee template breaks only after its alternate target search fails.
	if e.attack.blink.isAborted {
		return nil, nil
	}
	packets, err := e.attack.hit()
	if err != nil {
		return nil, fmt.Errorf("blinkMeleeHit: %w", err)
	}
	if !e.isLast && !e.attack.blink.isAborted {
		return packets, nil
	}
	req := e.attack.request
	generation := e.attack.plan.ActionGeneration
	req.runtime.registry.mutex.RLock()
	member, isFound := req.runtime.registry.sessions[req.sessionKey]
	isCurrent := isFound && member.isCampaignNPCSourceGenerationActive(req.generation, req.objectID, generation)
	req.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return packets, nil
	}
	rest, err := npcraknet.AnimationState(req.objectID, e.attack.plan.Profile.EndAnimationName, req.timestamp)
	if err != nil {
		return e.attack.fail("blinkRestAnimation", err)
	}
	away := campaignScaldronBlinkAwayStep{
		runtime: req.runtime, packet: req.packet, sessionKey: req.sessionKey,
		generation: req.generation, objectID: req.objectID, actionGeneration: generation,
		timestamp: req.timestamp + uint64(scaldronBlinkRest/time.Millisecond),
	}
	releaseDelay := scaldronBlinkRest + scaldronBlinkOutDuration + scaldronBlinkInDuration
	next := campaignScaldronBlinkSelection{
		runtime: req.runtime, packet: req.packet, sessionKey: req.sessionKey,
		generation: req.generation, objectID: req.objectID, actionGeneration: generation,
		timestamp: req.timestamp + uint64(releaseDelay/time.Millisecond), isEndOfCast: true,
	}
	_, scheduleErr := scheduleNPCProducers(req.runtime.registry, req.packet, []raknet.ScheduledPacketProducer{
		{Delay: scaldronBlinkRest, Produce: away.produce},
		{Delay: releaseDelay, Produce: next.produce},
	})
	if scheduleErr != nil {
		return e.attack.fail("blinkRecovery", scheduleErr)
	}
	return append(packets, rest), nil
}

type campaignScaldronBlinkTeleportStep struct {
	runtime          campaignNPCActionRuntime
	packet           raknet.Packet
	sessionKey       string
	generation       uint64
	objectID         uint32
	actionGeneration uint64
	timestamp        uint64
	startedAt        time.Time
	isNear           bool
}

func (e campaignScaldronBlinkTeleportStep) fail(
	step string, err error,
) ([][]byte, error) {
	e.runtime.releaseAction(e.sessionKey, e.generation, e.objectID)
	return nil, fmt.Errorf("%s: %w", step, err)
}

func (e campaignScaldronBlinkTeleportStep) produce() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceGenerationActive(
		e.generation, e.objectID, e.actionGeneration,
	)
	if !isCurrent {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	if peerSession.zone.NPCRandom() == nil {
		e.runtime.registry.mutex.Unlock()
		return e.fail("scaldronBlinkRandom", errors.New("random unavailable"))
	}
	enemy, isEnemyFound := peerSession.zone.NPCs().NPC(e.objectID)
	target, isTargetFound := peerSession.campaignNPCAttackTarget(
		e.generation, e.objectID, enemy.TargetObjectID,
	)
	profile, isProfileFound := zonenpc.ActionProfileForNoun(enemy.Plan.NounName)
	if !isEnemyFound || !isTargetFound || !isProfileFound ||
		profile.AbilityName != "ScaldronBasicBlink_AttackBlink" {
		e.runtime.registry.mutex.Unlock()
		e.runtime.releaseAction(e.sessionKey, e.generation, e.objectID)
		return nil, nil
	}
	target, err := e.runtime.registry.sampleNPCTargetLocked(peerSession.zone, target, e.runtime.now())
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return e.fail("scaldronBlinkTarget", err)
	}
	minimumDistance := profile.TeleportMinimumDistance
	maximumDistance := profile.TeleportMaximumDistance
	if e.isNear {
		minimumDistance = 3
		maximumDistance = scaldronBlinkCloseRange
	}
	destination, isDestinationFound, err :=
		zonenavigation.RandomTeleportDestination(
			peerSession.zone.Navigation(), peerSession.zone.NPCRandom(),
			zonenavigation.RandomTeleportRequest{
				SourcePosition: target.Position,
				// Chunk 922 passes GetTargetID to both FindRandomPosition calls.
				FootprintRadius: target.ActorFootprintRadius,
				MinimumDistance: minimumDistance,
				MaximumDistance: maximumDistance,
			},
		)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return e.fail("scaldronBlinkDestination", err)
	}
	if !isDestinationFound {
		e.runtime.registry.mutex.Unlock()
		e.runtime.releaseAction(e.sessionKey, e.generation, e.objectID)
		return nil, nil
	}
	err = peerSession.zone.NPCs().SetPosition(e.objectID, destination)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return e.fail("scaldronBlinkPosition", err)
	}
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	plan := zonenpc.AttackPlan{
		SourceObjectID: e.objectID, TargetObjectID: target.ObjectID,
		SourcePosition: enemy.Plan.Position, TargetPosition: target.Position,
		Profile: profile,
	}
	packets, err := npcraknet.Blink(plan, destination, e.timestamp)
	if err != nil {
		return e.fail("scaldronBlinkTeleport", err)
	}
	if !e.isNear {
		return packets, nil
	}
	resume := campaignScaldronBlinkResumeStep{
		runtime: e.runtime, packet: e.packet, sessionKey: e.sessionKey,
		generation: e.generation, objectID: e.objectID,
		actionGeneration: e.actionGeneration,
		timestamp:        e.timestamp + uint64(profile.TeleportAnimationDelay/time.Millisecond),
		startedAt:        e.startedAt,
	}
	_, scheduleErr := scheduleNPCProducers(e.runtime.registry, e.packet, []raknet.ScheduledPacketProducer{{
		Delay: profile.TeleportAnimationDelay, Produce: resume.produce,
	}})
	if scheduleErr != nil {
		return e.fail("scaldronBlinkResumeSchedule", scheduleErr)
	}
	return packets, nil
}

type campaignScaldronBlinkResumeStep struct {
	runtime          campaignNPCActionRuntime
	packet           raknet.Packet
	sessionKey       string
	generation       uint64
	objectID         uint32
	actionGeneration uint64
	timestamp        uint64
	startedAt        time.Time
}

func (e campaignScaldronBlinkResumeStep) produce() ([][]byte, error) {
	packets, err := e.runtime.produceScaldronBlinkBurst(
		e.packet, e.sessionKey, e.generation, e.objectID, e.actionGeneration, e.timestamp, e.startedAt, false,
	)
	if err != nil {
		e.runtime.releaseAction(e.sessionKey, e.generation, e.objectID)
		return nil, fmt.Errorf("scaldronBlinkResume: %w", err)
	}
	return packets, nil
}

type campaignScaldronBlinkAwayStep struct {
	runtime          campaignNPCActionRuntime
	packet           raknet.Packet
	sessionKey       string
	generation       uint64
	objectID         uint32
	actionGeneration uint64
	timestamp        uint64
}

func (e campaignScaldronBlinkAwayStep) produce() ([][]byte, error) {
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
		e.objectID, "sca_minn_sp_02_blink_out", e.timestamp,
	)
	if err != nil {
		e.runtime.releaseAction(e.sessionKey, e.generation, e.objectID)
		return nil, fmt.Errorf("scaldronBlinkOut: %w", err)
	}
	teleport := campaignScaldronBlinkTeleportStep{
		runtime: e.runtime, packet: e.packet, sessionKey: e.sessionKey,
		generation: e.generation, objectID: e.objectID,
		actionGeneration: e.actionGeneration,
		timestamp:        e.timestamp + uint64(scaldronBlinkOutDuration/time.Millisecond),
	}
	_, scheduleErr := scheduleNPCProducers(e.runtime.registry, e.packet, []raknet.ScheduledPacketProducer{{
		Delay: scaldronBlinkOutDuration, Produce: teleport.produce,
	}})
	if scheduleErr != nil {
		e.runtime.releaseAction(e.sessionKey, e.generation, e.objectID)
		return nil, fmt.Errorf("scaldronBlinkAwaySchedule: %w", scheduleErr)
	}
	return [][]byte{animationPacket}, nil
}

func (r campaignNPCActionRuntime) produceScaldronBasicBlink(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, error) {
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceActive(
		generation, objectID,
	)
	if !isCurrent {
		r.registry.mutex.RUnlock()
		return nil, nil
	}
	enemy, isEnemyFound := peerSession.zone.NPCs().NPC(objectID)
	target, isTargetFound := peerSession.campaignNPCAttackTarget(
		generation, objectID, enemy.TargetObjectID,
	)
	profile, isProfileFound := zonenpc.ActionProfileForNoun(enemy.Plan.NounName)
	if !isEnemyFound || !isTargetFound || !isProfileFound ||
		profile.AbilityName != "ScaldronBasicBlink_AttackBlink" {
		r.registry.mutex.RUnlock()
		r.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	now := r.now()
	target, err := r.registry.sampleNPCTargetLocked(peerSession.zone, target, now)
	r.registry.mutex.RUnlock()
	if err != nil {
		return nil, fmt.Errorf("scaldronBlinkTarget: %w", err)
	}
	step := campaignScaldronBlinkSelection{
		runtime: r, packet: packet, sessionKey: sessionKey, generation: generation,
		objectID: objectID, actionGeneration: enemy.ActionGeneration, timestamp: timestamp,
	}
	distance := campaignNPCSurfaceDistance(enemy.Plan, target.Position, target.ActorFootprintRadius)
	if !enemy.IsScenarioAIEnabled() {
		packets, err := step.startBlink(distance)
		if err != nil {
			return nil, fmt.Errorf("scaldronManualBlink: %w", err)
		}
		return packets, nil
	}
	if !peerSession.isCampaignNPCActionActiveAt(generation, objectID, now) {
		err := step.retry(scaldronBlinkRecheck)
		if err != nil {
			return nil, fmt.Errorf("scaldronBlinkControl: %w", err)
		}
		return nil, nil
	}
	if distance <= profile.Range && peerSession.zone.NPCs().SilenceRemaining(objectID, now) == 0 &&
		enemy.IsScaldronBlinkReady(profile.AbilityName, now) {
		roll, err := sim.ScriptRandom(peerSession.zone.NPCRandom())
		if err != nil {
			return nil, fmt.Errorf("scaldronBlinkChance: %w", err)
		}
		if roll < float64(scaldronBlinkChance) {
			packets, err := step.startBlink(distance)
			if err != nil {
				return nil, fmt.Errorf("scaldronBlinkStart: %w", err)
			}
			return packets, nil
		}
	}
	if distance <= 3 && enemy.IsScaldronBlinkReady("ScaldronBasicBlink_Attack", now) {
		packets, err := r.produceScaldronBlinkBurst(packet, sessionKey, generation, objectID, enemy.ActionGeneration, timestamp, now, true)
		if err != nil {
			return nil, fmt.Errorf("scaldronCloseAttack: %w", err)
		}
		return packets, nil
	}
	packets, err := step.strafe(peerSession.zone.NPCs(), enemy, now)
	if err != nil {
		return nil, fmt.Errorf("scaldronBlinkStrafe: %w", err)
	}
	return packets, nil
}

func (r campaignNPCActionRuntime) produceScaldronBlinkBurst(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, actionGeneration uint64, timestamp uint64, startedAt time.Time, isMelee bool,
) ([][]byte, error) {
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	if !isFound || !peerSession.isCampaignNPCSourceGenerationActive(
		generation, objectID, actionGeneration,
	) {
		r.registry.mutex.RUnlock()
		return nil, nil
	}
	enemy, isEnemyFound := peerSession.zone.NPCs().NPC(objectID)
	target, isTargetFound := peerSession.campaignNPCAttackTarget(generation, objectID, enemy.TargetObjectID)
	profile, isProfileFound := zonenpc.ActionProfileForNoun(enemy.Plan.NounName)
	r.registry.mutex.RUnlock()
	if !isEnemyFound || !isTargetFound || !isProfileFound {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	var hitOffset time.Duration
	if isMelee {
		profile = zonenpc.ScaldronBlinkMeleeProfile(enemy.Plan, profile)
	} else {
		hitOffset = scaldronBlinkInDuration
	}
	profile = zonenpc.ApplyAffixTiming(profile, enemy.Plan)
	// The 15/18/21 range admits the blink ability, not its melee hits.
	// Resume the accepted burst directly after arrival, even if the target has
	// moved away; the client does not recursively blink again before tick().
	profile.Range = 3
	// Chunk 832 waits until each cast-relative deadline, including time spent blinking in.
	hitOffset -= max(0, r.now().Sub(startedAt).Truncate(time.Millisecond))
	lastHit := max(0, hitOffset+scaldronBlinkHitDelays[len(scaldronBlinkHitDelays)-1])
	profile.HitDelay = max(0, hitOffset+scaldronBlinkHitDelays[0])
	profile.ReleaseDelay = lastHit + scaldronBlinkRest + scaldronBlinkOutDuration + scaldronBlinkInDuration
	plan, err := zonenpc.PlanAreaAttackWithProfile(
		enemy, target.ObjectID, target.Position, profile,
	)
	if err != nil {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, fmt.Errorf("scaldronBlinkAttackPlan: %w", err)
	}
	startPackets, err := r.startNPCAttack(sessionKey, generation, plan, timestamp)
	if err != nil {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, fmt.Errorf("scaldronBlinkAttackStart: %w", err)
	}
	request := campaignNPCAttackRequest{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, timestamp: timestamp,
		kind: campaignNPCAttackMelee,
	}
	attack := campaignNPCAttackSchedule{
		request: request, plan: plan, blink: &campaignScaldronBlinkBurstRun{startedAt: startedAt},
	}
	producers := make([]raknet.ScheduledPacketProducer, 0, len(scaldronBlinkHitDelays))
	for index, hitDelay := range scaldronBlinkHitDelays {
		delay := max(0, hitOffset+hitDelay)
		hit := campaignScaldronBlinkHitStep{attack: attack, isLast: index == len(scaldronBlinkHitDelays)-1}
		hit.attack.request.timestamp += uint64(delay / time.Millisecond)
		// Keep overdue contacts in order behind the arrival animation.
		if delay == 0 {
			contacts, hitErr := hit.produce()
			if hitErr != nil {
				return nil, fmt.Errorf("blinkArrivalHit: %w", hitErr)
			}
			startPackets = append(startPackets, contacts...)
			if attack.blink.isAborted || hit.isLast {
				return startPackets, nil
			}
			continue
		}
		producers = append(producers, raknet.ScheduledPacketProducer{
			Delay: delay, Produce: hit.produce,
		})
	}
	_, scheduleErr := scheduleNPCProducers(r.registry, packet, producers)
	if scheduleErr != nil {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, fmt.Errorf("scaldronBlinkAttackSchedule: %w", scheduleErr)
	}
	return startPackets, nil
}

func (r campaignNPCActionRuntime) startScaldronBlinkNearTeleport(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, actionGeneration uint64, timestamp uint64,
) ([][]byte, error) {
	if sessionKey == "" || generation == 0 || objectID == 0 {
		return nil, errors.New("scaldron blink request invalid")
	}
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	if !isFound || !peerSession.isCampaignNPCSourceGenerationActive(generation, objectID, actionGeneration) {
		r.registry.mutex.RUnlock()
		return nil, nil
	}
	enemy, isEnemyFound := peerSession.zone.NPCs().NPC(objectID)
	r.registry.mutex.RUnlock()
	if !isEnemyFound {
		return nil, nil
	}
	leadTime := scaldronBlinkOutDuration + scaldronBlinkInDuration
	startedAt := r.now()
	idlePackets, isWindowSet, err := prepareNPCIdleWindow(peerSession.zone.NPCs(), enemy, startedAt, leadTime, leadTime)
	if err != nil {
		return nil, fmt.Errorf("scaldronBlinkNearIdle: %w", err)
	}
	if !isWindowSet {
		return nil, nil
	}
	animationPacket, err := npcraknet.AnimationState(
		objectID, "sca_minn_sp_02_blink_out", timestamp,
	)
	if err != nil {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, fmt.Errorf("scaldronBlinkNearOut: %w", err)
	}
	teleport := campaignScaldronBlinkTeleportStep{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID,
		actionGeneration: actionGeneration,
		timestamp:        timestamp + uint64(scaldronBlinkOutDuration/time.Millisecond),
		startedAt:        startedAt,
		isNear:           true,
	}
	_, scheduleErr := scheduleNPCProducers(r.registry, packet, []raknet.ScheduledPacketProducer{{
		Delay: scaldronBlinkOutDuration, Produce: teleport.produce,
	}})
	if scheduleErr != nil {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, fmt.Errorf("scaldronBlinkNearSchedule: %w", scheduleErr)
	}
	return append(idlePackets, animationPacket), nil
}

type campaignScaldronBlinkSelection struct {
	runtime          campaignNPCActionRuntime
	packet           raknet.Packet
	sessionKey       string
	generation       uint64
	objectID         uint32
	actionGeneration uint64
	timestamp        uint64
	isEndOfCast      bool
}

func (e campaignScaldronBlinkSelection) produce() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && member.isCampaignNPCSourceGenerationActive(e.generation, e.objectID, e.actionGeneration)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent || e.isEndOfCast &&
		e.runtime.finishScenarioNPCManualAction(e.sessionKey, e.generation, e.objectID, e.actionGeneration) {
		return nil, nil
	}
	packets, err := e.runtime.produceScaldronBasicBlink(e.packet, e.sessionKey, e.generation, e.objectID, e.timestamp)
	if err != nil {
		return packets, fmt.Errorf("scaldronBlinkSelection: %w", err)
	}
	return packets, nil
}

func (e campaignScaldronBlinkSelection) startBlink(distance float32) ([][]byte, error) {
	if distance > scaldronBlinkCloseRange {
		packets, err := e.runtime.startScaldronBlinkNearTeleport(
			e.packet, e.sessionKey, e.generation, e.objectID, e.actionGeneration, e.timestamp)
		if err != nil {
			return nil, fmt.Errorf("scaldronBlinkNear: %w", err)
		}
		return packets, nil
	}
	packets, err := e.runtime.produceScaldronBlinkBurst(
		e.packet, e.sessionKey, e.generation, e.objectID, e.actionGeneration, e.timestamp, e.runtime.now(), false)
	if err != nil {
		return nil, fmt.Errorf("scaldronBlinkBurst: %w", err)
	}
	return packets, nil
}

func (e campaignScaldronBlinkSelection) retry(delay time.Duration) error {
	e.timestamp += uint64(delay / time.Millisecond)
	err := scheduleNPCProducer(e.runtime.registry, e.packet, delay, e.produce)
	if err != nil {
		return fmt.Errorf("scaldronBlinkRetry: %w", err)
	}
	return nil
}

func (e campaignScaldronBlinkSelection) strafe(npc *zonenpc.Session, source zonenpc.Snapshot, now time.Time) ([][]byte, error) {
	var packets [][]byte
	_, isWindowOpen := npc.CombatIdleWindow(e.objectID, source.ActionOwner, e.actionGeneration, now)
	if !isWindowOpen {
		var isWindowSet bool
		var err error
		packets, isWindowSet, err = prepareNPCIdleWindow(npc, source, now, 0, time.Second)
		if err != nil {
			return nil, fmt.Errorf("scaldronStrafeWindow: %w", err)
		}
		if !isWindowSet {
			return nil, nil
		}
	}
	err := e.retry(scaldronBlinkRecheck)
	if err != nil {
		return packets, fmt.Errorf("scaldronStrafeRetry: %w", err)
	}
	return packets, nil
}
