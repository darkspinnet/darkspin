package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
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
		state: util.HashID(reaction), expiresAt: now.Add(duration),
		travel: game.ForcedTravel{Origin: target.Position, Destination: destination, StartedAt: now, Duration: duration}}
	motionPackets, err := run.motionPackets()
	if err != nil {
		return nil, fmt.Errorf("pullMotion: %w", err)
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
			readyAt: run.expiresAt, holdUntil: run.expiresAt, motionRevision: victim.playerMotionRevision()}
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
	// Build 103 PullModifier (583) submits the displacement before its unused speed normalization.
	velocity := e.travel.Destination.Sub(e.travel.Origin).Scale(float32(time.Second) / float32(e.travel.Duration))
	move, err := raknet.MarshalApplication(raknet.ObjectPlayerMoveMessage{
		ObjectID: e.key.objectID, GoalFlags: 0x08, ExternalVelocity: raknet.Vector3(velocity),
	})
	if err != nil {
		return nil, fmt.Errorf("pullVelocity: %w", err)
	}
	animation, err := marshalPullAnimation(e.key.objectID, e.state)
	if err != nil {
		return nil, fmt.Errorf("pullPose: %w", err)
	}
	return [][]byte{move, animation}, nil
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
	stop, err := raknet.MarshalApplication(raknet.ObjectPlayerMoveMessage{
		ObjectID: e.key.objectID, GoalFlags: 0x20, GoalPosition: raknet.Vector3(position),
	})
	if err != nil {
		return fmt.Errorf("pullStop: %w", err)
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
			isCurrent = member.deployedObjectID == e.key.objectID &&
				member.playerMotionRevision() == member.heroKnockbackLanding.motionRevision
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
		packets = append(packets, stop)
	}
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
