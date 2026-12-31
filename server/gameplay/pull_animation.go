package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	actionraknet "github.com/darkspinnet/darkspin/server/zone/action/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

type campaignPullAnimationKey struct {
	world    *zone.Zone
	objectID uint32
}

type campaignPullAnimation struct {
	registry          *gameplaySessionRegistry
	key               campaignPullAnimationKey
	sourceObjectID    uint32
	state             uint32
	expiresAt         time.Time
	travel            game.ForcedTravel
	companionRevision uint64
	modifier          *campaignNPCModifierRun // Holds the input of a pulled hero.
	isHero            bool
	cancel            raknet.CancelSchedule
}

func (e campaignNPCActionRuntime) startPulsarTravelLocked(owner, victim *gameplayPeerSession,
	victimKey string, plan zonenpc.AttackPlan, target zone.NPCTarget, now time.Time,
) ([][]byte, error) {
	duration := plan.Profile.ForcedMovementDuration
	if duration <= 0 || e.registry.timer == nil || plan.Profile.ForcedMovementReactionName == "" {
		return nil, errors.New("pull motion unavailable")
	}
	if target.IsHero {
		if victim.playerMotion == nil {
			return nil, errors.New("pull hero motion unavailable")
		}
		sampled, err := victim.sampleNPCTarget(target, now)
		if err != nil {
			return nil, fmt.Errorf("pullOrigin: %w", err)
		}
		target = sampled
	}
	destination, isFound, err := navigationClippedMovementDestination(owner.zone.Navigation(),
		target.Position, plan.SourcePosition, max(target.ActorFootprintRadius, float32(0.25)))
	if err != nil {
		return nil, fmt.Errorf("pullClip: %w", err)
	}
	if !isFound || destination == target.Position {
		return nil, nil
	}
	reaction := plan.Profile.ForcedMovementReactionName
	distance := plan.SourcePosition.Sub(target.Position).Length()
	if distance > 10 {
		reaction = "react_pulled_far"
	} else if distance > 5 {
		reaction = "react_pulled_med"
	}
	key := campaignPullAnimationKey{world: owner.zone, objectID: target.ObjectID}
	run := &campaignPullAnimation{registry: e.registry, key: key, sourceObjectID: plan.SourceObjectID,
		state: util.HashID(reaction), expiresAt: now.Add(duration), isHero: target.IsHero,
		travel: game.ForcedTravel{Origin: target.Position, Destination: destination, StartedAt: now, Duration: duration}}
	motionPackets, err := run.motionPackets()
	if err != nil {
		return nil, fmt.Errorf("pullMotion: %w", err)
	}
	if target.IsHero {
		run.modifier = owner.pullModifier(plan, target.ObjectID)
		holdPackets, holdErr := run.holdPackets(true)
		if holdErr != nil {
			return nil, fmt.Errorf("pullHold: %w", holdErr)
		}
		previous := e.registry.campaignPullAnimations[key]
		if previous != nil && previous.modifier != run.modifier {
			releasePackets, releaseErr := previous.holdPackets(false)
			if releaseErr != nil {
				return nil, fmt.Errorf("pullPreviousRelease: %w", releaseErr)
			}
			holdPackets = append(releasePackets, holdPackets...)
		}
		motionPackets = append(holdPackets, motionPackets...)
	}
	packets := motionPackets
	if target.IsHero {
		resources, resourceErr := victim.forcedMovementResources()
		if resourceErr != nil {
			return nil, fmt.Errorf("pullResources: %w", resourceErr)
		}
		packets = append(packets, resources...)
	}
	run.cancel, err = e.registry.timer.Schedule(duration, run.expire)
	if err == nil && run.cancel == nil {
		err = errors.New("pull animation cancellation unavailable")
	}
	if err != nil {
		if run.cancel != nil {
			run.cancel()
		}
		return nil, fmt.Errorf("pullAnimationSchedule: %w", err)
	}
	if target.IsHero {
		snapshot := victim.playerMotionSnapshot()
		err = victim.placeArenaJump(now, target.Position, destination, duration)
		if err != nil {
			run.cancel()
			return nil, fmt.Errorf("pullPlacement: %w", err)
		}
		err = victim.syncZoneHeroPose()
		if err != nil {
			run.cancel()
			if !victim.restorePlayerMotion(snapshot, victim.playerMotionRevision()) {
				return nil, fmt.Errorf("pullRollback: %w", err)
			}
			return nil, fmt.Errorf("pullOriginSync: %w", err)
		}
		victim.heroKnockbackLanding = heroKnockbackLanding{pull: run, objectID: target.ObjectID,
			readyAt: run.expiresAt, holdUntil: run.expiresAt, placementRevision: victim.playerPlacementRevision()}
		basic := victim.interruptBasicForMovement()
		if basic != nil {
			basic.Stop()
		}
		if victim != owner {
			e.registry.sessions[victimKey] = *victim
		}
	} else {
		run.companionRevision, err = owner.zone.Companion().BeginForcedJump(target.ObjectID, run.travel, 0)
		if err != nil {
			run.cancel()
			return nil, fmt.Errorf("pullBegin: %w", err)
		}
	}
	if previous := e.registry.campaignPullAnimations[key]; previous != nil {
		previous.cancel()
	}
	if e.registry.campaignPullAnimations == nil {
		e.registry.campaignPullAnimations = make(map[campaignPullAnimationKey]*campaignPullAnimation)
	}
	e.registry.campaignPullAnimations[key] = run
	for sessionKey, member := range e.registry.sessions {
		if member.zone == owner.zone && member.binding.UserID != owner.binding.UserID && !member.isZoneTerminal() {
			member.queueCampaignPackets(motionPackets)
			e.registry.sessions[sessionKey] = member
		}
	}
	return packets, nil
}

func (e *campaignPullAnimation) motionPackets() ([][]byte, error) {
	slide, err := e.slidePacket(e.travel.Destination)
	if err != nil {
		return nil, fmt.Errorf("pullTravel: %w", err)
	}
	animation, err := marshalPullAnimation(e.key.objectID, e.state)
	if err != nil {
		return nil, fmt.Errorf("pullPose: %w", err)
	}
	return [][]byte{slide, animation}, nil
}

// slidePacket moves the target in a straight line at the pull speed. Build 103
// accepts an external velocity (goal flag 8) but its mover keeps a standing
// hero in place, so the pull uses the flat jump that charges and Arena pulls
// use. The client runs it for its own hero too (5390F0, 9E9A30).
func (e *campaignPullAnimation) slidePacket(destination game.Vec3) ([]byte, error) {
	speed := e.travel.Destination.Sub(e.travel.Origin).Length() * float32(time.Second) / float32(e.travel.Duration)
	slide, err := actionraknet.ChargeSlide(e.key.objectID, e.travel.Origin, destination, speed)
	if err != nil {
		return nil, fmt.Errorf("pullSlide: %w", err)
	}
	return slide, nil
}

// pullModifier returns the modifier that belongs to the pull that starts now.
func (e *gameplayPeerSession) pullModifier(plan zonenpc.AttackPlan, objectID uint32) *campaignNPCModifierRun {
	var latest *campaignNPCModifierRun
	for _, run := range e.campaignNPCModifiers {
		if run.record.GUID != plan.Profile.ModifierGUID() || run.record.TargetObjectID != objectID ||
			run.record.SourceObjectID != plan.SourceObjectID || !run.isActive() {
			continue
		}
		if latest == nil || run.record.ExpiresAt.After(latest.record.ExpiresAt) {
			latest = run
		}
	}
	return latest
}

// holdPackets lets the client refuse clicks while the pull owns the hero, as
// the authored modifier does (requiresAgent, then ReleaseAgent after the pull).
// The server drops these clicks, so without the hold the client walks away alone.
func (e *campaignPullAnimation) holdPackets(isHeld bool) ([][]byte, error) {
	if e.modifier == nil || !e.modifier.isActive() {
		return nil, nil
	}
	packet, err := raknet.MarshalApplication(raknet.ModifierUpdatedMessage{
		TargetID: e.key.objectID, InstanceID: e.modifier.instanceID,
		StartMilliseconds: -1, StackCount: 1, IsBound: isHeld, // -1 keeps the start time.
	})
	if err != nil {
		return nil, fmt.Errorf("pullHoldEncode: %w", err)
	}
	return [][]byte{packet}, nil
}

func (e *campaignPullAnimation) expire() {
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	err := e.clearLocked()
	if err != nil && e.registry.logger != nil {
		e.registry.logger.Printf("Pull animation expiry failed object=%d: %v", e.key.objectID, err)
	}
}

func (e *campaignPullAnimation) clearLocked() error {
	if e.registry.campaignPullAnimations[e.key] != e {
		return nil
	}
	packet, err := marshalPullAnimation(e.key.objectID, 0)
	if err != nil {
		return fmt.Errorf("pullAnimationClear: %w", err)
	}
	now := e.registry.now()
	position := e.travel.PositionAt(now)
	var stopMessage raknet.ApplicationMessage = raknet.ObjectPlayerMoveMessage{
		ObjectID: e.key.objectID, GoalFlags: 0x20, GoalPosition: raknet.Vector3(position),
	}
	if e.isHero {
		stopMessage = reflectedPlayerStop(e.key.objectID, raknet.Vector3(position))
	}
	stop, err := raknet.MarshalApplication(stopMessage)
	if err != nil {
		return fmt.Errorf("pullStop: %w", err)
	}
	stopPackets := [][]byte{stop}
	if now.Before(e.expiresAt) {
		// The slide would go on to the enemy. A new one ends it here.
		slide, slideErr := e.slidePacket(position)
		if slideErr != nil {
			return fmt.Errorf("pullEnd: %w", slideErr)
		}
		stopPackets = [][]byte{slide, stop}
	}
	releasePackets, err := e.holdPackets(false)
	if err != nil {
		return fmt.Errorf("pullRelease: %w", err)
	}
	delete(e.registry.campaignPullAnimations, e.key)
	var finishErr error
	isCurrent := false
	if e.companionRevision != 0 {
		companions := e.key.world.Companion()
		isCurrent = companions.IsCurrentForcedJump(e.key.objectID, e.companionRevision)
		if isCurrent && now.Before(e.expiresAt) {
			finishErr = companions.SetPosition(e.key.objectID, position)
		}
	} else {
		for sessionKey, member := range e.registry.sessions {
			if member.zone != e.key.world || member.heroKnockbackLanding.pull != e {
				continue
			}
			// Enemies sample the hero position and slows change the walking speed
			// during the pull. Neither ends it, and the client needs the stop.
			isCurrent = member.deployedObjectID == e.key.objectID &&
				member.playerPlacementRevision() == member.heroKnockbackLanding.placementRevision
			member.heroKnockbackLanding = heroKnockbackLanding{}
			if isCurrent {
				if now.Before(e.expiresAt) {
					finishErr = member.placeTeleportedPlayer(now, raknet.Vector3(position))
				} else {
					member.advanceJump(now)
				}
				if finishErr == nil {
					finishErr = member.syncZoneHeroPose()
				}
			}
			e.registry.sessions[sessionKey] = member
			break
		}
	}
	packets := [][]byte{packet}
	if isCurrent {
		packets = append(packets, stopPackets...)
	}
	packets = append(packets, releasePackets...)
	for sessionKey, member := range e.registry.sessions {
		if member.zone == e.key.world && !member.isZoneTerminal() {
			member.queueCampaignPackets(packets)
			e.registry.sessions[sessionKey] = member
		}
	}
	if finishErr != nil {
		return fmt.Errorf("pullFinish: %w", finishErr)
	}
	return nil
}

func (e *gameplaySessionRegistry) pullAnimationReplay(world *zone.Zone, at time.Time) ([][]byte, error) {
	e.mutex.RLock()
	defer e.mutex.RUnlock()
	var packets [][]byte
	for key, run := range e.campaignPullAnimations {
		if key.world != world || !at.Before(run.expiresAt) {
			continue
		}
		motionPackets, err := run.motionPackets()
		if err != nil {
			return nil, fmt.Errorf("pullAnimationReplay: %w", err)
		}
		packets = append(packets, motionPackets...)
	}
	return packets, nil
}

func marshalPullAnimation(objectID, state uint32) ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.ObjectUpdateContractMessage{
		ObjectID: objectID,
		Object:   raknet.ObjectReflection{OverrideMoveIdleAnimationState: &state},
	})
	if err != nil {
		return nil, fmt.Errorf("pullAnimationEncode: %w", err)
	}
	return packet, nil
}
