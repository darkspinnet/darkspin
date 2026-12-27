package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/zone"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

const oozeRetreatTimeout = 2 * time.Second
const oozeRetreatStopDistance = float32(0.1)

type campaignOozeRetreat struct {
	cast           campaignNPCOozeGrowthSchedule
	targetObjectID uint32
	destination    game.Vec3
	waypoint       game.Vec3
	startedAt      time.Time
	advancedAt     time.Time
	isPaused       bool
}

func (e campaignNPCOozeGrowthSchedule) planRetreat(world *zone.Zone, actor zonenpc.Snapshot, at time.Time) (campaignOozeRetreat, bool, error) {
	position := actor.Plan.Position
	// The native script subtracts the horizontal components of GetFacing.
	direction := game.Vec3{X: actor.Facing.X, Y: actor.Facing.Y}
	desired := position.Sub(direction.Scale(e.profile.ForcedMovementDistance))
	mesh := world.Navigation()
	destination, isFound, err := zoneaction.NPCProjectPosition(mesh, desired, actor.NavigationRadius(), actor.Navigation)
	if err != nil {
		return campaignOozeRetreat{}, false, fmt.Errorf("oozeRetreatProject: %w", err)
	}
	if !isFound || position.Sub(destination).Length() <= oozeRetreatStopDistance {
		return campaignOozeRetreat{}, false, nil
	}
	path, err := zoneaction.AdvancePursuitPathStep(mesh, position, destination, actor.NavigationRadius(), 0.0001, actor.Navigation)
	if err != nil {
		return campaignOozeRetreat{}, false, nil // The projected point has no usable path.
	}
	return campaignOozeRetreat{
		cast: e, targetObjectID: actor.TargetObjectID, destination: destination,
		waypoint: path.Waypoint, startedAt: at, advancedAt: at,
	}, true, nil
}

func (e campaignOozeRetreat) start() ([][]byte, raknet.CancelSchedule, error) {
	packets, err := e.move(e.waypoint)
	if err != nil {
		return nil, nil, fmt.Errorf("oozeRetreatStartMove: %w", err)
	}
	cancel, err := scheduleNPCProducers(e.cast.runtime.registry, e.cast.packet, []raknet.ScheduledPacketProducer{
		{Delay: campaignPursuitFallbackTick, Produce: e.advance},
	})
	if err != nil {
		return nil, nil, fmt.Errorf("oozeRetreatStartTime: %w", err)
	}
	return packets, cancel, nil
}

func (e campaignOozeRetreat) move(waypoint game.Vec3) ([][]byte, error) {
	if e.targetObjectID == 0 {
		packets, err := npcraknet.PursuitWaypoint(e.cast.sourceObjectID, waypoint)
		if err != nil {
			return nil, fmt.Errorf("oozeRetreatPoint: %w", err)
		}
		return packets, nil
	}
	packets, err := npcraknet.CircleTargetMovement(e.cast.sourceObjectID, waypoint, e.targetObjectID)
	if err != nil {
		return nil, fmt.Errorf("oozeRetreatFacing: %w", err)
	}
	return packets, nil
}

func (e campaignOozeRetreat) advance() ([][]byte, error) {
	cast := e.cast
	r := cast.runtime
	now := r.now()
	r.registry.mutex.Lock()
	member, isFound := r.registry.sessions[cast.sessionKey]
	if !isFound || !member.isCampaignNPCSourceGenerationActive(cast.generation, cast.sourceObjectID, cast.actionGeneration) {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	npcSession := member.zone.NPCs()
	actor, isActorFound := npcSession.LiveNPC(cast.sourceObjectID)
	if !isActorFound {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	if now.Sub(e.startedAt) >= oozeRetreatTimeout {
		r.registry.mutex.Unlock()
		return e.finish(actor, now)
	}
	speed := actor.Plan.NPCProfile.BaseCombatSpeed
	if speed <= 0 {
		speed = cast.profile.MovementSpeed
	}
	speed *= max(float32(0), 1+zonenpc.EffectiveMovementSpeedBuffAt(actor.Plan, now)) * npcSession.SlowMovementScale(cast.sourceObjectID, now)
	isBlocked := speed <= 0 || npcSession.RootRemaining(cast.sourceObjectID, now) > 0 ||
		!member.isCampaignNPCActionActiveAt(cast.generation, cast.sourceObjectID, now)
	if isBlocked {
		r.registry.mutex.Unlock()
		return e.pause(actor, now)
	}
	elapsed := max(time.Nanosecond, now.Sub(e.advancedAt))
	step, err := npcSession.AdvancePursuit(member.zone.Navigation(), cast.sourceObjectID,
		e.destination, oozeRetreatStopDistance, speed, actor.NavigationRadius(), elapsed)
	if err != nil {
		r.registry.mutex.Unlock()
		return e.fail("oozeRetreatAdvance", err)
	}
	target, isTargetFound := member.campaignNPCTarget(cast.generation, e.targetObjectID)
	if isTargetFound && target.HitPoint > 0 {
		isFacing := npcSession.CommitFacing(zonenpc.AttackPlan{
			SourceObjectID: cast.sourceObjectID, TargetObjectID: target.ObjectID,
			ActionGeneration: cast.actionGeneration, SourcePosition: step.Position, TargetPosition: target.Position,
		})
		if !isFacing {
			r.registry.mutex.Unlock()
			return nil, nil
		}
	}
	actor, isActorFound = npcSession.LiveNPC(cast.sourceObjectID)
	r.registry.mutex.Unlock()
	if !isActorFound {
		return nil, nil
	}
	if step.IsBlocked || step.IsInRange {
		return e.finish(actor, now)
	}
	var packets [][]byte
	waypoint := e.destination
	if step.IsWaypointKnown {
		waypoint = step.Waypoint
	}
	if e.isPaused || waypoint != e.waypoint {
		packets, err = e.move(waypoint)
		if err != nil {
			return e.fail("oozeRetreatWaypoint", err)
		}
		e.waypoint = waypoint
	}
	e.isPaused = false
	e.advancedAt = now
	return e.schedule(packets)
}

func (e campaignOozeRetreat) pause(actor zonenpc.Snapshot, now time.Time) ([][]byte, error) {
	var packets [][]byte
	if !e.isPaused {
		stops, err := npcraknet.MovementPause(e.cast.sourceObjectID, actor.Plan.Position, actor.Facing)
		if err != nil {
			return e.fail("oozeRetreatPause", err)
		}
		packets = stops
	}
	e.isPaused = true
	e.advancedAt = now
	return e.schedule(packets)
}

func (e campaignOozeRetreat) schedule(packets [][]byte) ([][]byte, error) {
	err := scheduleNPCProducer(e.cast.runtime.registry, e.cast.packet, campaignPursuitFallbackTick, e.advance)
	if err != nil {
		return e.fail("oozeRetreatSchedule", err)
	}
	return packets, nil
}

func (e campaignOozeRetreat) finish(actor zonenpc.Snapshot, now time.Time) ([][]byte, error) {
	cast := e.cast
	cast.timestamp += uint64(max(time.Duration(0), now.Sub(e.startedAt)) / time.Millisecond)
	stops, err := npcraknet.StopAtPose(cast.sourceObjectID, actor.Plan.Position, actor.Facing)
	if err != nil {
		return e.fail("oozeRetreatStop", err)
	}
	packets, err := cast.resume(cast.timestamp)
	if err != nil {
		return e.fail("oozeRetreatCast", err)
	}
	return append(stops, packets...), nil
}

func (e campaignNPCOozeGrowthSchedule) resume(timestamp uint64) ([][]byte, error) {
	r := e.runtime
	isDeferred, err := r.pursuit.deferAction(e.packet, e.sessionKey, e.generation, e.sourceObjectID, timestamp, e.resume)
	if err != nil {
		return nil, fmt.Errorf("oozeGrowthResume: %w", err)
	}
	if isDeferred {
		return nil, nil
	}
	r.registry.mutex.RLock()
	member, isFound := r.registry.sessions[e.sessionKey]
	if !isFound || !member.isCampaignNPCSourceGenerationActive(e.generation, e.sourceObjectID, e.actionGeneration) {
		r.registry.mutex.RUnlock()
		return nil, nil
	}
	actor, isAlive := member.zone.NPCs().LiveNPC(e.sourceObjectID)
	r.registry.mutex.RUnlock()
	if !isAlive {
		return nil, nil
	}
	// Build 103 growth chunk 1001 keeps the same ability clock across the retreat.
	elapsed := max(time.Duration(0), r.now().Sub(e.startedAt))
	e.profile.HitDelay = max(time.Duration(0), e.profile.HitDelay-elapsed)
	e.profile.ReleaseDelay = max(time.Duration(0), e.profile.ReleaseDelay-elapsed)
	e.timestamp = timestamp
	packets, cancel, err := e.start(actor.Plan.Position)
	if err != nil {
		r.releaseActionGeneration(e.sessionKey, e.generation, e.sourceObjectID, e.actionGeneration)
		return nil, fmt.Errorf("oozeGrowthResumeCast: %w", err)
	}
	if cancel == nil {
		r.releaseActionGeneration(e.sessionKey, e.generation, e.sourceObjectID, e.actionGeneration)
		return nil, errors.New("growth cancellation unavailable")
	}
	return packets, nil
}

func (e campaignOozeRetreat) fail(step string, err error) ([][]byte, error) {
	cast := e.cast
	cast.runtime.releaseActionGeneration(cast.sessionKey, cast.generation, cast.sourceObjectID, cast.actionGeneration)
	return nil, fmt.Errorf("%s: %w", step, err)
}
