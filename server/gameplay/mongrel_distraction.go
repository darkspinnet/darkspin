package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

const mongrelDistractionArrivalRadius = float32(0.5)
const mongrelDistractionMoveLimit = 3 * time.Second

var mongrelAlerts = [...]struct {
	animation string
	duration  time.Duration
}{
	{"nct_minn_su_02_alert_a", 2200 * time.Millisecond},
	{"nct_minn_su_02_alert_b", 2460 * time.Millisecond},
	{"nct_minn_su_02_alert_c", 4160 * time.Millisecond},
	{"nct_minn_su_02_alert_d", 3100 * time.Millisecond},
	{"nct_minn_su_02_alert_e", 3760 * time.Millisecond},
}

type campaignMongrelDistraction struct {
	request          campaignNPCAttackRequest
	actionGeneration uint64
	speed            float32
	startedAt        time.Time
	advancedAt       time.Time
	destination      game.Vec3
	waypoint         game.Vec3
	route            zoneaction.PursuitRoute
	isMoving         bool
	isPaused         bool
}

func (r campaignNPCActionRuntime) produceMongrelDistraction(packet raknet.Packet, sessionKey string,
	generation uint64, objectID uint32, timestamp uint64,
) ([][]byte, bool, error) {
	r.registry.mutex.RLock()
	member, isFound := r.registry.sessions[sessionKey]
	if !isFound || !member.isCampaignNPCActionActiveAt(generation, objectID, r.now()) {
		r.registry.mutex.RUnlock()
		return nil, false, nil
	}
	source, isSourceFound := member.zone.NPCs().LiveNPC(objectID)
	profile, isProfileFound := zonenpc.ActionProfileForPlan(source.Plan)
	if !isSourceFound || !isProfileFound || profile.AbilityName != "NoctBasicMeleeDogAttack" ||
		!source.IsMongrelDistractionReady(r.now()) {
		r.registry.mutex.RUnlock()
		return nil, false, nil
	}
	target, isTargetFound := member.campaignNPCAttackTarget(generation, objectID, source.TargetObjectID)
	random := member.zone.NPCRandom()
	if !isTargetFound || random == nil || float32(random.Float64()) >= 0.01 {
		r.registry.mutex.RUnlock()
		return nil, false, nil
	}
	target, err := r.registry.sampleNPCTargetLocked(member.zone, target, r.now())
	r.registry.mutex.RUnlock()
	if err != nil {
		return nil, false, fmt.Errorf("mongrelTarget: %w", err)
	}
	run := campaignMongrelDistraction{
		request: campaignNPCAttackRequest{runtime: r, packet: packet, sessionKey: sessionKey,
			generation: generation, objectID: objectID, timestamp: timestamp, kind: campaignNPCAttackMelee},
		actionGeneration: source.ActionGeneration, speed: profile.MovementSpeed,
	}
	profile.AbilityName, profile.Range = "NoctBasicMeleeDogDistraction", 32
	if campaignNPCWithinStopDistance(source.Plan, target.Position, target.ActorFootprintRadius, profile) {
		packets, castErr := run.start(timestamp)
		if castErr != nil {
			return nil, true, fmt.Errorf("mongrelCast: %w", castErr)
		}
		return packets, true, nil
	}
	action, err := campaignNPCActionWithProfile(source.Plan, target.ObjectID, target.Position, profile, target.ActorFootprintRadius)
	if err != nil {
		return nil, false, fmt.Errorf("mongrelApproach: %w", err)
	}
	packets, err := npcraknet.Pursuit(action)
	if err != nil {
		return nil, false, fmt.Errorf("mongrelApproachMove: %w", err)
	}
	err = r.pursuit.schedule(packet, sessionKey, generation, objectID, timestamp, action.TargetPosition, action.Profile, run.start)
	if err != nil {
		failedPackets, failErr := run.fail("mongrelApproachSchedule", err)
		return failedPackets, true, failErr
	}
	return packets, true, nil
}

func (e campaignMongrelDistraction) start(timestamp uint64) ([][]byte, error) {
	req := e.request
	r := req.runtime
	r.registry.mutex.Lock()
	member, isFound := r.registry.sessions[req.sessionKey]
	if !isFound || !member.isCampaignNPCSourceGenerationActive(req.generation, req.objectID, e.actionGeneration) {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	npcSession := member.zone.NPCs()
	source, isLive := npcSession.LiveNPC(req.objectID)
	now := r.now()
	if !isLive || !source.IsMongrelDistractionReady(now) {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	if npcSession.SilenceRemaining(req.objectID, now) > 0 {
		r.registry.mutex.Unlock()
		packets, err := req.resume(timestamp)
		if err != nil {
			return e.fail("mongrelSilenced", err)
		}
		return packets, nil
	}
	packets, err := retireNPCBehavior(npcSession, source)
	if err != nil {
		r.registry.mutex.Unlock()
		return e.fail("mongrelRetireBehavior", err)
	}
	e.request.timestamp = timestamp
	e.startedAt, e.advancedAt = now, now
	random := member.zone.NPCRandom()
	if float32(random.Float64()) < 1 {
		side := float32(1)
		if float32(random.Float64()) < 0.5 {
			side = -1
		}
		distance := 5 + 3*float32(random.Float64())
		// The native script uses GetRightDirection's X and Y components.
		right := game.Vec3{X: source.Facing.Y, Y: -source.Facing.X}
		desired := source.Plan.Position.Add(right.Scale(side * distance))
		e.destination, e.isMoving, err = zoneaction.NPCProjectPosition(member.zone.Navigation(), desired,
			source.NavigationRadius(), source.Navigation)
		if err != nil {
			r.registry.mutex.Unlock()
			return e.fail("mongrelProject", err)
		}
	}
	cancel, err := scheduleNPCProducers(r.registry, req.packet, []raknet.ScheduledPacketProducer{{Produce: e.advance}})
	if err != nil {
		r.registry.mutex.Unlock()
		return e.fail("mongrelStart", err)
	}
	isPaid := npcSession.PayMongrelDistraction(req.objectID, e.actionGeneration, now)
	r.registry.mutex.Unlock()
	if !isPaid {
		cancel()
		return nil, nil
	}
	return packets, nil
}

func (e campaignMongrelDistraction) advance() ([][]byte, error) {
	req := e.request
	r := req.runtime
	now := r.now()
	r.registry.mutex.Lock()
	member, isFound := r.registry.sessions[req.sessionKey]
	if !isFound || !member.isCampaignNPCSourceGenerationActive(req.generation, req.objectID, e.actionGeneration) {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	npcSession := member.zone.NPCs()
	source, isLive := npcSession.LiveNPC(req.objectID)
	if !isLive {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	if !e.isMoving || now.Sub(e.startedAt) >= mongrelDistractionMoveLimit {
		r.registry.mutex.Unlock()
		return e.alert(e.timestamp(now))
	}
	var packets [][]byte
	var err error
	speed := e.speed * max(float32(0), 1+zonenpc.EffectiveMovementSpeedBuffAt(source.Plan, now)) * npcSession.SlowMovementScale(req.objectID, now)
	if speed <= 0 || npcSession.RootRemaining(req.objectID, now) > 0 ||
		!member.isCampaignNPCActionActiveAt(req.generation, req.objectID, now) {
		if !e.isPaused {
			packets, err = npcraknet.MovementPause(req.objectID, source.Plan.Position, source.Facing)
		}
		e.isPaused = true
	} else {
		elapsed := max(time.Nanosecond, now.Sub(e.advancedAt))
		step, advanceErr := npcSession.AdvancePursuit(member.zone.Navigation(), req.objectID,
			e.destination, mongrelDistractionArrivalRadius, speed, source.NavigationRadius(), elapsed, &e.route)
		if advanceErr != nil {
			r.registry.mutex.Unlock()
			return e.fail("mongrelAdvance", advanceErr)
		}
		if step.IsBlocked || step.IsInRange {
			r.registry.mutex.Unlock()
			return e.alert(e.timestamp(now))
		}
		goal := e.destination
		if step.IsWaypointKnown {
			goal = step.Waypoint
		}
		if e.isPaused || goal != e.waypoint {
			packets, err = npcraknet.PursuitWaypoint(req.objectID, goal)
			e.waypoint = goal
		}
		e.isPaused = false
	}
	r.registry.mutex.Unlock()
	if err != nil {
		return e.fail("mongrelMovement", err)
	}
	e.advancedAt = now
	delay := min(campaignPursuitFallbackTick, mongrelDistractionMoveLimit-now.Sub(e.startedAt))
	err = scheduleNPCProducer(r.registry, req.packet, delay, e.advance)
	if err != nil {
		return e.fail("mongrelContinuation", err)
	}
	return packets, nil
}

func (e campaignMongrelDistraction) timestamp(at time.Time) uint64 {
	return e.request.timestamp + uint64(max(0, at.Sub(e.startedAt)).Milliseconds())
}

func (e campaignMongrelDistraction) alert(timestamp uint64) ([][]byte, error) {
	req := e.request
	r := req.runtime
	if !e.isCurrent() {
		return nil, nil
	}
	isDeferred, err := r.pursuit.deferAction(req.packet, req.sessionKey, req.generation, req.objectID, timestamp, e.alert)
	if err != nil {
		return e.fail("mongrelAlertDefer", err)
	}
	if isDeferred {
		return nil, nil
	}
	r.registry.mutex.RLock()
	member, isFound := r.registry.sessions[req.sessionKey]
	if !isFound || !member.isCampaignNPCSourceGenerationActive(req.generation, req.objectID, e.actionGeneration) {
		r.registry.mutex.RUnlock()
		return nil, nil
	}
	source, isLive := member.zone.NPCs().LiveNPC(req.objectID)
	if !isLive {
		r.registry.mutex.RUnlock()
		return nil, nil
	}
	index := min(int(member.zone.NPCRandom().Float64()*float64(len(mongrelAlerts))), len(mongrelAlerts)-1)
	r.registry.mutex.RUnlock()
	packets, err := npcraknet.StopAtPose(req.objectID, source.Plan.Position, source.Facing)
	if err != nil {
		return e.fail("mongrelAlertStop", err)
	}
	alert := mongrelAlerts[index]
	animation, err := npcraknet.AnimationState(req.objectID, alert.animation, timestamp)
	if err != nil {
		return e.fail("mongrelAlertAnimation", err)
	}
	e.request.timestamp = timestamp + uint64(alert.duration.Milliseconds())
	err = scheduleNPCProducer(r.registry, req.packet, alert.duration, e.finish)
	if err != nil {
		return e.fail("mongrelAlertRelease", err)
	}
	return append(packets, animation), nil
}

func (e campaignMongrelDistraction) finish() ([][]byte, error) {
	req := e.request
	r := req.runtime
	if !e.isCurrent() || r.finishScenarioNPCManualAction(req.sessionKey, req.generation, req.objectID, e.actionGeneration) {
		return nil, nil
	}
	packets, err := req.produce()
	if err != nil {
		return e.fail("mongrelResume", err)
	}
	return packets, nil
}

func (e campaignMongrelDistraction) isCurrent() bool {
	req := e.request
	registry := req.runtime.registry
	registry.mutex.RLock()
	defer registry.mutex.RUnlock()
	member, isFound := registry.sessions[req.sessionKey]
	return isFound && member.isCampaignNPCSourceGenerationActive(req.generation, req.objectID, e.actionGeneration)
}

func (e campaignMongrelDistraction) fail(step string, err error) ([][]byte, error) {
	req := e.request
	req.runtime.releaseActionGeneration(req.sessionKey, req.generation, req.objectID, e.actionGeneration)
	return nil, fmt.Errorf("%s: %w", step, err)
}
