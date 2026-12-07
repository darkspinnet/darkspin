package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	zonenavigation "github.com/darkspinnet/darkspin/server/zone/navigation"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

const spacetimeBlinkMovementTimeout = 5 * time.Second
const spacetimeBlinkArrivalTolerance = float32(0.001)

type spacetimeBlinkStep struct {
	intangibleEnd time.Time
	cooldownEnd   time.Time
	movementEnd   time.Time
	isArrived     bool
	runtime       campaignNPCActionRuntime
	packet        raknet.Packet
	sessionKey    string
	generation    uint64
	plan          zonenpc.AttackPlan
	timestamp     uint64
}

func (e campaignNPCActionRuntime) produceSpacetimeBlinkIfReady(packet raknet.Packet, sessionKey string, generation uint64, objectID uint32, timestamp uint64) ([][]byte, bool, error) {
	e.registry.mutex.Lock()
	member, isFound := e.registry.sessions[sessionKey]
	now := e.now()
	if !isFound || !member.isCampaignNPCActionActiveAt(generation, objectID, now) ||
		member.zone.NPCs().SilenceRemaining(objectID, now) > 0 {
		e.registry.mutex.Unlock()
		return nil, false, nil
	}
	enemy, isEnemyFound := member.zone.NPCs().NPC(objectID)
	profile, isProfileFound := zonenpc.SpacetimeBlinkProfile(enemy.Plan.NounName)
	if !isEnemyFound || !isProfileFound || enemy.HitPoint*2 > enemy.Plan.NPCProfile.HitPoint || now.Before(enemy.SpacetimeBlinkReadyAt) {
		e.registry.mutex.Unlock()
		return nil, false, nil
	}
	target, isTargetFound := member.campaignNPCTarget(generation, enemy.TargetObjectID)
	if !isTargetFound || target.HitPoint <= 0 {
		e.registry.mutex.Unlock()
		return nil, false, nil
	}
	target, err := e.registry.sampleNPCTargetLocked(member.zone, target, now)
	if err != nil {
		e.registry.mutex.Unlock()
		return nil, false, fmt.Errorf("agentBlinkTarget: %w", err)
	}
	if enemy.Plan.Position.Sub(target.Position).Length() > profile.Range+enemy.Plan.ActorFootprintRadius()+target.ActorFootprintRadius {
		e.registry.mutex.Unlock()
		return nil, false, nil
	}
	profile = zonenpc.ApplyAffixTiming(profile, enemy.Plan)
	plan := zonenpc.AttackPlan{SourceObjectID: objectID, TargetObjectID: target.ObjectID, ActionGeneration: enemy.ActionGeneration, SourcePosition: enemy.Plan.Position, TargetPosition: target.Position, Profile: profile}
	npcSession := member.zone.NPCs()
	cooldownEnd, isPaid := npcSession.PaySpacetimeBlinkCooldown(plan, now)
	e.registry.mutex.Unlock()
	if !isPaid {
		return nil, false, nil
	}
	packets, err := e.startNPCAttack(sessionKey, generation, plan, timestamp)
	if err != nil {
		npcSession.RollbackSpacetimeBlinkCooldown(objectID, cooldownEnd)
		e.releaseActionGeneration(sessionKey, generation, objectID, plan.ActionGeneration)
		return nil, true, fmt.Errorf("agentBlinkStart: %w", err)
	}
	if len(packets) == 0 {
		npcSession.RollbackSpacetimeBlinkCooldown(objectID, cooldownEnd)
		return nil, true, nil
	}
	step := spacetimeBlinkStep{intangibleEnd: now.Add(10 * time.Second), cooldownEnd: cooldownEnd, runtime: e, packet: packet, sessionKey: sessionKey, generation: generation, plan: plan, timestamp: timestamp}
	e.registry.mutex.Lock()
	member, isFound = e.registry.sessions[sessionKey]
	if !isFound || !member.isCampaignNPCSourceGenerationActive(generation, objectID, plan.ActionGeneration) || member.zone.NPCs() != npcSession {
		e.registry.mutex.Unlock()
		npcSession.RollbackSpacetimeBlinkCooldown(objectID, cooldownEnd)
		return nil, true, nil
	}
	if member.agentBlinkStates == nil {
		member.agentBlinkStates = make(map[uint32]*spacetimeBlinkStep)
	}
	member.agentBlinkStates[objectID] = &step
	e.registry.sessions[sessionKey] = member
	e.registry.mutex.Unlock()
	err = member.zone.NPCs().ApplyIntangible(objectID, step.intangibleEnd)
	if err != nil {
		return step.failAdmission("agentBlinkIntangible", err)
	}
	err = member.zone.NPCs().SetNavigationCollision(objectID, false)
	if err != nil {
		return step.failAdmission("agentBlinkCollisionDisable", err)
	}
	statePackets, stateErr := npcraknet.ChargeMovementState(objectID, zonenpc.EffectiveMovementSpeedBuff(enemy.Plan), 0, true)
	if stateErr != nil {
		return step.failAdmission("agentBlinkCollision", stateErr)
	}
	packets = append(packets, statePackets...)
	cancel, err := scheduleNPCProducers(e.registry, packet, []raknet.ScheduledPacketProducer{{Delay: profile.HitDelay, Produce: step.land}, {Delay: 10 * time.Second, Produce: step.restore}})
	if err == nil && cancel == nil {
		err = errors.New("blink cancellation unavailable")
	}
	if err != nil {
		return step.failAdmission("agentBlinkSchedule", err)
	}
	return packets, true, nil
}

func (e spacetimeBlinkStep) land() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !isFound || !member.isCampaignNPCSourceGenerationActive(e.generation, e.plan.SourceObjectID, e.plan.ActionGeneration) {
		e.runtime.registry.mutex.RUnlock()
		return nil, nil
	}
	enemy, isEnemyFound := member.zone.NPCs().NPC(e.plan.SourceObjectID)
	target, isTargetFound := member.campaignNPCTarget(e.generation, e.plan.TargetObjectID)
	if !isEnemyFound || !isTargetFound || target.HitPoint <= 0 {
		e.runtime.registry.mutex.RUnlock()
		return e.retire()
	}
	target, err := e.runtime.registry.sampleNPCTargetLocked(member.zone, target, e.runtime.now())
	if err != nil {
		e.runtime.registry.mutex.RUnlock()
		return e.fail("agentBlinkLandingTarget", err)
	}
	destination, isDestinationFound, err := zonenavigation.RandomTargetTeleportDestination(member.zone.Navigation(), member.zone.NPCRandom(), enemy.Plan.Position, zonenavigation.RandomTeleportRequest{SourcePosition: target.Position, FootprintRadius: enemy.Plan.ActorFootprintRadius(), MinimumDistance: e.plan.Profile.TeleportMinimumDistance, NormalDistance: e.plan.Profile.TeleportNormalDistance, MaximumDistance: e.plan.Profile.TeleportMaximumDistance})
	e.runtime.registry.mutex.RUnlock()
	if err != nil {
		return e.fail("agentBlinkLanding", err)
	}
	if !isDestinationFound {
		return e.arrive(e.timestamp + uint64(e.plan.Profile.HitDelay/time.Millisecond))
	}
	profile := e.plan.Profile
	profile.Range = spacetimeBlinkArrivalTolerance
	profile.Family = zonenpc.ActionCharge
	baseSpeed := enemy.Plan.NPCProfile.BaseCombatSpeed
	if baseSpeed <= 0 {
		baseSpeed = 5
	}
	profile.MovementSpeed = baseSpeed * (31 + zonenpc.EffectiveMovementSpeedBuff(enemy.Plan))
	move, err := npcraknet.PursuitWaypoint(e.plan.SourceObjectID, destination)
	if err != nil {
		return e.fail("agentBlinkMoveMarshal", err)
	}
	statePackets, err := npcraknet.ChargeMovementState(e.plan.SourceObjectID, 30+zonenpc.EffectiveMovementSpeedBuff(enemy.Plan), 0, true)
	if err != nil {
		return e.fail("agentBlinkSpeed", err)
	}
	e.runtime.registry.mutex.Lock()
	current, isCurrent := e.runtime.registry.sessions[e.sessionKey]
	if !isCurrent || !current.isCampaignNPCSourceGenerationActive(e.generation, e.plan.SourceObjectID, e.plan.ActionGeneration) {
		e.runtime.registry.mutex.Unlock()
		return e.restore()
	}
	state := current.agentBlinkStates[e.plan.SourceObjectID]
	if state == nil || state.intangibleEnd != e.intangibleEnd {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	state.movementEnd = e.runtime.now().Add(spacetimeBlinkMovementTimeout)
	e.runtime.registry.mutex.Unlock()
	err = e.runtime.pursuit.schedule(e.packet, e.sessionKey, e.generation, e.plan.SourceObjectID, e.timestamp+uint64(profile.HitDelay/time.Millisecond), destination, profile, e.arrive)
	if err != nil {
		return e.fail("agentBlinkMove", err)
	}
	return append(statePackets, move...), nil
}

func finishSpacetimeBlinkMovement(source zonenpc.Snapshot, timestamp uint64, onArrival campaignNPCArrival) ([][]byte, error) {
	stops, err := npcraknet.StopAtPose(source.Plan.ObjectID, source.Plan.Position, source.Facing)
	if err != nil {
		return nil, fmt.Errorf("agentBlinkMovementStop: %w", err)
	}
	packets, err := onArrival(timestamp)
	if err != nil {
		return stops, fmt.Errorf("agentBlinkMovementArrival: %w", err)
	}
	return append(stops, packets...), nil
}

func (e spacetimeBlinkStep) arrive(timestamp uint64) ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !isFound || member.generation != e.generation {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	state := member.agentBlinkStates[e.plan.SourceObjectID]
	if state == nil || state.intangibleEnd != e.intangibleEnd || state.isArrived {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	state.isArrived = true
	e.runtime.registry.mutex.Unlock()
	e.timestamp = timestamp - uint64(e.plan.Profile.HitDelay/time.Millisecond)
	cancel, err := scheduleNPCProducers(e.runtime.registry, e.packet, []raknet.ScheduledPacketProducer{{Delay: 500 * time.Millisecond, Produce: e.turn}})
	if err == nil && cancel == nil {
		err = errors.New("blink turn continuation unavailable")
	}
	if err != nil {
		return e.fail("agentBlinkTurnSchedule", err)
	}
	return nil, nil
}

func (e spacetimeBlinkStep) turn() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !isFound || !member.isCampaignNPCSourceGenerationActive(e.generation, e.plan.SourceObjectID, e.plan.ActionGeneration) {
		e.runtime.registry.mutex.RUnlock()
		return e.restore()
	}
	target, isTargetFound := member.campaignNPCTarget(e.generation, e.plan.TargetObjectID)
	enemy, isEnemyFound := member.zone.NPCs().NPC(e.plan.SourceObjectID)
	if !isTargetFound || !isEnemyFound || target.HitPoint <= 0 {
		e.runtime.registry.mutex.RUnlock()
		return e.retire()
	}
	err := member.zone.NPCs().FacePosition(e.plan.SourceObjectID, target.Position)
	e.runtime.registry.mutex.RUnlock()
	if err != nil {
		return e.fail("agentBlinkFace", err)
	}
	facing := target.Position.Sub(enemy.Plan.Position)
	if facing.Length() <= 0 {
		facing = enemy.Facing
	}
	posePacket, err := npcraknet.RestorePose(e.plan.SourceObjectID, enemy.Plan.Position, facing)
	if err != nil {
		return e.fail("agentBlinkFaceMarshal", err)
	}
	cancel, err := scheduleNPCProducers(e.runtime.registry, e.packet, []raknet.ScheduledPacketProducer{{Delay: time.Second, Produce: e.emerge}})
	if err == nil && cancel == nil {
		err = errors.New("blink emerge continuation unavailable")
	}
	if err != nil {
		return e.fail("agentBlinkEmergeSchedule", err)
	}
	return [][]byte{posePacket}, nil
}

func (e spacetimeBlinkStep) emerge() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && member.isCampaignNPCSourceGenerationActive(e.generation, e.plan.SourceObjectID, e.plan.ActionGeneration)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return e.restore()
	}
	animation, err := npcraknet.AnimationState(e.plan.SourceObjectID, e.plan.Profile.TeleportAnimationName, e.timestamp+uint64(e.plan.Profile.HitDelay/time.Millisecond)+1500)
	if err != nil {
		return e.fail("agentBlinkArrival", err)
	}
	cancel, err := scheduleNPCProducers(e.runtime.registry, e.packet, []raknet.ScheduledPacketProducer{{Delay: 829999983 * time.Nanosecond, Produce: e.resume}})
	if err == nil && cancel == nil {
		err = errors.New("blink continuation unavailable")
	}
	if err != nil {
		return e.fail("agentBlinkResumeSchedule", err)
	}
	return [][]byte{animation}, nil
}
func (e spacetimeBlinkStep) restore() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !isFound || member.generation != e.generation || member.zone == nil {
		return nil, nil
	}
	state := member.agentBlinkStates[e.plan.SourceObjectID]
	if state == nil || state.intangibleEnd != e.intangibleEnd {
		return nil, nil
	}
	packets, err := state.restoreLocked(&member)
	if err != nil {
		return nil, fmt.Errorf("agentBlinkRestore: %w", err)
	}
	delete(member.agentBlinkStates, e.plan.SourceObjectID)
	e.runtime.registry.sessions[e.sessionKey] = member
	return packets, nil
}

func (e spacetimeBlinkStep) retire() ([][]byte, error) {
	packets, err := e.restore()
	e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.plan.SourceObjectID, e.plan.ActionGeneration)
	if err != nil {
		return packets, fmt.Errorf("agentBlinkRetire: %w", err)
	}
	return packets, nil
}

func (e *spacetimeBlinkStep) restoreLocked(member *gameplayPeerSession) ([][]byte, error) {
	if member.zone == nil {
		return nil, nil
	}
	enemy, isFound := member.zone.NPCs().NPC(e.plan.SourceObjectID)
	if !isFound {
		return nil, nil
	}
	member.zone.NPCs().ClearIntangible(e.plan.SourceObjectID, e.intangibleEnd)
	if enemy.IsDefeated {
		return nil, nil
	}
	err := member.zone.NPCs().SetNavigationCollision(e.plan.SourceObjectID, true)
	if err != nil {
		return nil, fmt.Errorf("agentBlinkCollisionEnable: %w", err)
	}
	packets, err := npcraknet.ChargeMovementState(e.plan.SourceObjectID, zonenpc.EffectiveMovementSpeedBuff(enemy.Plan), 0, false)
	if err != nil {
		return nil, fmt.Errorf("agentBlinkCollisionRestore: %w", err)
	}
	return packets, nil
}

func (e *gameplayPeerSession) retireSpacetimeBlinkLocked(sourceID uint32, actionGeneration uint64) error {
	for objectID, state := range e.agentBlinkStates {
		if state == nil || (sourceID != 0 && sourceID != objectID) || (actionGeneration != 0 && actionGeneration != state.plan.ActionGeneration) {
			continue
		}
		packets, err := state.restoreLocked(e)
		if err != nil {
			return fmt.Errorf("agentBlinkRetire: %w", err)
		}
		delete(e.agentBlinkStates, objectID)
		e.queueCampaignPackets(packets)
	}
	return nil
}
func (e spacetimeBlinkStep) resume() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && member.isCampaignNPCSourceGenerationActive(e.generation, e.plan.SourceObjectID, e.plan.ActionGeneration)
	e.runtime.registry.mutex.RUnlock()
	restorePackets, restoreErr := e.restore()
	if restoreErr != nil {
		return nil, fmt.Errorf("agentBlinkCleanup: %w", restoreErr)
	}
	if !isCurrent {
		return restorePackets, nil
	}
	if e.runtime.finishScenarioNPCManualAction(e.sessionKey, e.generation, e.plan.SourceObjectID, e.plan.ActionGeneration) {
		return restorePackets, nil
	}
	packets, err := e.runtime.produceEnemyMelee(e.packet, e.sessionKey, e.generation, e.plan.SourceObjectID, e.timestamp+uint64((e.plan.Profile.HitDelay+e.plan.Profile.TeleportAnimationDelay)/time.Millisecond))
	if err != nil {
		e.queueCleanupPackets(restorePackets)
		return e.fail("agentBlinkCage", err)
	}
	return append(restorePackets, packets...), nil
}

func (e spacetimeBlinkStep) failAdmission(step string, cause error) ([][]byte, bool, error) {
	e.runtime.registry.mutex.RLock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	if isFound && member.generation == e.generation && member.zone != nil {
		member.zone.NPCs().RollbackSpacetimeBlinkCooldown(e.plan.SourceObjectID, e.cooldownEnd)
	}
	e.runtime.registry.mutex.RUnlock()
	packets, err := e.fail(step, cause)
	if err != nil {
		return packets, true, fmt.Errorf("agentBlinkAdmission: %w", err)
	}
	return packets, true, nil
}

func (e spacetimeBlinkStep) fail(step string, cause error) ([][]byte, error) {
	packets, cleanupErr := e.restore()
	e.queueCleanupPackets(packets)
	e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.plan.SourceObjectID, e.plan.ActionGeneration)
	return nil, fmt.Errorf("%s: %w", step, errors.Join(cause, cleanupErr))
}

func (e spacetimeBlinkStep) queueCleanupPackets(packets [][]byte) {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	source, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !isFound || source.generation != e.generation {
		return
	}
	for memberKey, member := range e.runtime.registry.sessions {
		if member.zone == source.zone {
			member.queueCampaignPackets(packets)
			e.runtime.registry.sessions[memberKey] = member
		}
	}
}
