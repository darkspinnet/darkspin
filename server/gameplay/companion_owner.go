package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/zone"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
	companionraknet "github.com/darkspinnet/darkspin/server/zone/companion/raknet103"
)

const (
	companionOwnerFollowInterval = 100 * time.Millisecond
	// Build 103 FollowAsPet adds the owner's radius to behavior 70's two-unit gap.
	companionOwnerFollowDistance = 2
)

// One accepted owner movement owns this observer. Sampling retained motion
// leaves command-driven encounter intervals untouched. The old one-shot arrival
// instead stopped against the command-start owner pose while that owner walked
// on, leaving the pet stopped until another input arrived.
type campaignCompanionOwnerFollow struct {
	runtime             campaignMovementCommandRuntime
	packet              raknet.Packet
	startedAt           time.Time
	sessionKey          string
	zone                *zone.Zone
	userID              uint64
	generation          uint64
	transportGeneration uint64
	ownerObjectID       uint32
	motion              *zoneaction.Motion
	plans               map[uint32]zonecompanion.Follow
	cancel              func()
	isArmed             bool
	lastOwnerPosition   game.Vec3
	lastStopDistance    float32
	isOwnerSampled      bool
}

// The caller holds the registry lock and stores the returned token with the
// accepted command. Replacements fence pending callbacks before publication.
func (e campaignMovementCommandRuntime) prepareCompanionOwnerFollowLocked(
	sessionKey string, member *gameplayPeerSession, plans []zonecompanion.Follow,
	packet raknet.Packet, at time.Time,
) *campaignCompanionOwnerFollow {
	if member.zone == nil || member.zone.Companion() == nil || member.playerMotion == nil {
		return nil
	}
	previous := member.companionOwnerFollow
	if previous != nil && previous.cancel != nil {
		previous.cancel()
	}
	member.companionOwnerFollow = nil
	isNeeded := false
	for _, actor := range member.zone.Companion().Snapshots() {
		if actor.UserID == member.binding.UserID && actor.PeerGeneration == member.generation &&
			actor.OwnerObjectID == member.deployedObjectID && actor.HitPoint > 0 && !actor.IsFollowManaged {
			isNeeded = true
			break
		}
	}
	if !isNeeded {
		return nil
	}
	follow := &campaignCompanionOwnerFollow{
		packet: packet.Autonomous(), startedAt: at,
		runtime: e, sessionKey: sessionKey, zone: member.zone, userID: member.binding.UserID,
		generation: member.generation, transportGeneration: member.transportGeneration,
		ownerObjectID: member.deployedObjectID, motion: member.playerMotion,
		plans: make(map[uint32]zonecompanion.Follow),
	}
	if previous != nil {
		for objectID, plan := range previous.plans {
			follow.plans[objectID] = plan
		}
	}
	for _, plan := range plans {
		follow.plans[plan.ObjectID] = plan
	}
	member.companionOwnerFollow = follow
	return follow
}

func (e *campaignCompanionOwnerFollow) ownerLocked() (gameplayPeerSession, bool) {
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !isFound || e.runtime.registry.isClosed || member.companionOwnerFollow != e ||
		member.zone != e.zone || member.binding.UserID != e.userID || member.generation != e.generation ||
		member.transportGeneration != e.transportGeneration || member.deployedObjectID != e.ownerObjectID ||
		member.playerMotion != e.motion || member.deployedHitPoint() <= 0 || member.isZoneTerminal() ||
		member.isRejoinPending || !member.stage.IsDungeon() {
		return member, false
	}
	return member, true
}

func (e *campaignCompanionOwnerFollow) arm() error {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	member, isCurrent := e.ownerLocked()
	if !isCurrent {
		if member.companionOwnerFollow == e || member.companionOwnerFollow == nil {
			e.detachLocked(member)
			e.resumeArrivalsLocked()
		}
		return nil
	}
	e.isArmed = true
	err := e.scheduleLocked()
	if err != nil {
		e.detachLocked(member)
		return fmt.Errorf("ownerFollowArm: %w", err)
	}
	return nil
}

func (e *campaignCompanionOwnerFollow) abandon() {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	member, isCurrent := e.ownerLocked()
	if isCurrent || member.companionOwnerFollow == e || member.companionOwnerFollow == nil {
		e.detachLocked(member)
		e.resumeArrivalsLocked()
	}
}

func (e *campaignCompanionOwnerFollow) scheduleLocked() error {
	if e.runtime.registry.timer == nil {
		return errors.New("companion owner follow timer unavailable")
	}
	cancel, err := e.runtime.registry.timer.Schedule(companionOwnerFollowInterval, e.execute)
	if err != nil {
		return fmt.Errorf("ownerFollowTimer: %w", err)
	}
	if cancel == nil {
		return errors.New("companion owner follow cancellation unavailable")
	}
	e.cancel = cancel
	return nil
}

// Old per-pet arrivals may still be queued when a movement token takes over.
// Only the exact unmanaged plan owned by the committed observer is deferred.
func (e *campaignCompanionOwnerFollow) ownsLocked(actor zonecompanion.Actor, plan zonecompanion.Follow) bool {
	if e == nil || !e.isArmed || actor.IsFollowManaged {
		return false
	}
	current, isFound := e.plans[actor.ObjectID]
	if !isFound || current.Revision != plan.Revision {
		return false
	}
	member, isCurrent := e.ownerLocked()
	return isCurrent && member.deployedObjectID == plan.OwnerObjectID
}

func (e *campaignCompanionOwnerFollow) detachLocked(member gameplayPeerSession) {
	if e.cancel != nil {
		e.cancel()
		e.cancel = nil
	}
	e.isArmed = false
	if member.companionOwnerFollow != e {
		return
	}
	member.companionOwnerFollow = nil
	e.runtime.registry.sessions[e.sessionKey] = member
}

func (e *campaignCompanionOwnerFollow) resumeArrivalsLocked() {
	for _, plan := range e.plans {
		remaining, isCurrent := e.zone.Companion().FollowRemaining(plan.ObjectID, plan.Revision, e.runtime.now())
		if !isCurrent {
			continue
		}
		step := campaignCompanionFollowStep{registry: e.runtime.registry, zone: e.zone,
			userID: e.userID, generation: e.generation, plan: plan, logger: e.runtime.logger}
		err := step.scheduleAfter(remaining)
		if err != nil && e.runtime.logger != nil {
			e.runtime.logger.Printf("RakNet companion retained arrival failed object=%d: %v", plan.ObjectID, err)
		}
	}
}

func (e *campaignCompanionOwnerFollow) execute() {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	member, isCurrent := e.ownerLocked()
	if !isCurrent {
		// A newer movement owns inherited plans. An ended owner instead leaves
		// their exact old revisions to ordinary retained-arrival handling.
		if member.companionOwnerFollow == e || member.companionOwnerFollow == nil {
			e.detachLocked(member)
			e.resumeArrivalsLocked()
		}
		return
	}
	err := e.advanceLocked(&member, e.runtime.now())
	if err != nil {
		e.detachLocked(member)
		e.resumeArrivalsLocked()
		if e.runtime.logger != nil {
			e.runtime.logger.Printf("RakNet companion owner follow failed owner=%d: %v", e.ownerObjectID, err)
		}
		return
	}
	if member.companionOwnerFollow != e {
		return
	}
	e.runtime.registry.sessions[e.sessionKey] = member
	err = e.scheduleLocked()
	if err != nil {
		e.detachLocked(member)
		e.resumeArrivalsLocked()
		if e.runtime.logger != nil {
			e.runtime.logger.Printf("RakNet companion owner follow reschedule failed owner=%d: %v", e.ownerObjectID, err)
		}
	}
}

func (e *campaignCompanionOwnerFollow) advanceLocked(member *gameplayPeerSession, at time.Time) error {
	movement, err := e.motion.SampleMovement(at)
	if err != nil {
		return fmt.Errorf("followOwnerSample: %w", err)
	}
	position := game.Vec3(movement.Position)
	stopDistance := companionOwnerFollowDistance + member.deployedCampaignActorFootprintRadius()
	isOwnerChanged := !e.isOwnerSampled || position != e.lastOwnerPosition || stopDistance != e.lastStopDistance
	for objectID, plan := range e.plans {
		actor, isFound := e.zone.Companion().Snapshot(objectID)
		if !isFound || actor.UserID != e.userID || actor.PeerGeneration != e.generation ||
			actor.OwnerObjectID != e.ownerObjectID || actor.HitPoint <= 0 || actor.IsFollowManaged ||
			!actor.IsFollowing || actor.FollowRevision != plan.Revision {
			delete(e.plans, objectID)
		}
	}
	packets := make([][]byte, 0)
	if isOwnerChanged {
		if member.beastPetObjectID != 0 {
			timestamp := advanceHeroArrivalTimestamp(e.packet.SourceTime, e.startedAt, at)
			recallPackets, recallErr := e.runtime.damage.recallStrandedBeastLocked(
				e.packet, e.sessionKey, member, position, at, timestamp,
			)
			if recallErr != nil && e.runtime.logger != nil {
				e.runtime.logger.Printf("RakNet beast recall omitted owner=%d: %v", e.ownerObjectID, recallErr)
			}
			if len(recallPackets) > 0 {
				delete(e.plans, member.beastPetObjectID)
				packets = append(packets, recallPackets...)
			}
		}
		plans, followErr := e.zone.Companion().FollowOwner(e.userID, e.generation, e.ownerObjectID,
			position, e.zone.NPCs().Snapshots(), stopDistance,
			zonecompanion.CompatibilityMovementSpeed, at)
		if followErr != nil {
			return fmt.Errorf("followOwnerRefresh: %w", followErr)
		}
		for _, plan := range plans {
			e.plans[plan.ObjectID] = plan
		}
		encoded, marshalErr := companionraknet.Follow(plans)
		if marshalErr != nil {
			return fmt.Errorf("followOwnerMarshal: %w", marshalErr)
		}
		packets = append(packets, encoded...)
		for _, plan := range plans {
			activation, isFound := member.sagePassiveActivations[plan.ObjectID]
			if isFound {
				if activation.Attack != nil {
					activation.Attack.Stop()
					activation.Attack = nil
				}
				activation.TargetObjectID = 0
				member.sagePassiveActivations[plan.ObjectID] = activation
			}
		}
		e.lastOwnerPosition, e.isOwnerSampled = position, true
		e.lastStopDistance = stopDistance
	}
	if !movement.IsMoving {
		for objectID, plan := range e.plans {
			remaining, isCurrent := e.zone.Companion().FollowRemaining(objectID, plan.Revision, at)
			if !isCurrent {
				delete(e.plans, objectID)
				continue
			}
			if remaining > 0 {
				continue
			}
			actor, isFound := e.zone.Companion().Snapshot(objectID)
			if !isFound || actor.FollowRevision != plan.Revision {
				delete(e.plans, objectID)
				continue
			}
			plan.Destination = actor.Position
			arrival, arrivalErr := companionraknet.FollowStop(plan)
			if arrivalErr != nil {
				return fmt.Errorf("followOwnerArrival: %w", arrivalErr)
			}
			isReleased := e.zone.Companion().ReleaseFollow(objectID, plan.Revision, plan.Destination)
			if isReleased {
				packets = append(packets, arrival...)
			}
			delete(e.plans, objectID)
		}
	}
	// Queue with the same registry lock that owns the new revisions. Rejoin
	// gates retain their ordinary baseline-before-delta ordering.
	e.runtime.registry.sessions[e.sessionKey] = *member
	for sessionKey, candidate := range e.runtime.registry.sessions {
		if candidate.zone != e.zone || candidate.isZoneTerminal() {
			continue
		}
		candidate.queueCampaignPackets(packets)
		e.runtime.registry.sessions[sessionKey] = candidate
	}
	*member = e.runtime.registry.sessions[e.sessionKey]
	if !movement.IsMoving && len(e.plans) == 0 {
		e.detachLocked(*member)
		member.companionOwnerFollow = nil
	}
	return nil
}
