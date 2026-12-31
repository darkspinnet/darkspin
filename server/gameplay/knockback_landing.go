package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

type heroKnockbackLanding struct {
	pull              *campaignPullAnimation
	objectID          uint32
	readyAt           time.Time
	holdUntil         time.Time
	placementRevision uint64
	isNativeJump      bool
	isLanded          bool
	isStopRequired    bool
}

func (e *gameplayPeerSession) retainKnockbackLanding(
	plan zonenpc.AttackPlan, origin, destination game.Vec3, now time.Time,
) {
	// A newer forced reaction replaces the previous one, including a pull.
	e.heroKnockbackLanding = heroKnockbackLanding{}
	jump, isNativeJump := plan.Profile.NativeForcedJump()
	if (!isNativeJump && plan.Profile.ForcedMovementReactionName != "react_knockback") ||
		plan.Profile.ForcedMovementSpeed <= 0 {
		return
	}
	duration := forcedMovementTravel(origin, destination, plan.Profile.ForcedMovementSpeed)
	e.heroKnockbackLanding = heroKnockbackLanding{
		objectID: plan.TargetObjectID, readyAt: now.Add(duration),
		holdUntil: now.Add(duration + jump.Outro), isNativeJump: isNativeJump,
		isStopRequired: isNativeJump && !plan.Profile.IsPull,
	}
}

func forcedMovementTravel(origin, destination game.Vec3, speed float32) time.Duration {
	return time.Duration(float64(destination.Sub(origin).Length()/speed) * float64(time.Second))
}

func (e *gameplayPeerSession) isKnockbackActive(at time.Time) bool {
	return e != nil && e.deployedObjectID != 0 &&
		e.heroKnockbackLanding.objectID == e.deployedObjectID &&
		(e.heroKnockbackLanding.isNativeJump || e.heroKnockbackLanding.pull != nil) &&
		at.Before(e.heroKnockbackLanding.holdUntil)
}

func (e *gameplayPeerSession) placeArenaJump(at time.Time, origin, destination game.Vec3, duration time.Duration) error {
	err := e.placeTeleportedPlayer(at, raknet.Vector3(destination))
	if err != nil {
		return fmt.Errorf("jumpPlacement: %w", err)
	}
	if e.playerMotion != nil && duration > 0 {
		e.playerMotion.RetainForcedTravel(game.ForcedTravel{Origin: origin, Destination: destination, StartedAt: at, Duration: duration})
		e.playerPosition = raknet.Vector3(origin)
	}
	return nil
}

func (e *gameplayPeerSession) advanceJump(at time.Time) bool {
	if e.playerMotion == nil {
		return false
	}
	position, isForced := e.playerMotion.AdvanceForcedTravel(at)
	if isForced {
		e.playerPosition = raknet.Vector3(position)
	}
	return isForced
}

func (e *gameplayPeerSession) isPlayerMoving(now time.Time) bool {
	if e == nil || e.playerMotion == nil {
		return false
	}
	movement, err := e.playerMotion.SampleMovement(now)
	return err == nil && movement.IsMoving
}

func (e gameplayPendingRuntime) pollKnockbackLanding(packet raknet.Packet) ([][]byte, error) {
	sessionKey := packet.Address.String()
	e.registry.mutex.Lock()
	member, isFound := e.registry.sessions[sessionKey]
	if !isFound || member.transportGeneration != packet.TransportGeneration ||
		member.isRejoinPending {
		e.registry.mutex.Unlock()
		return nil, nil
	}
	if member.binding.Mode == game.ModeArena || member.zone == nil {
		if member.binding.Mode == game.ModeArena && member.heroKnockbackLanding.isNativeJump && member.advanceJump(e.now()) {
			e.registry.sessions[sessionKey] = member
		}
		e.registry.mutex.Unlock()
		return nil, nil
	}
	landing := member.heroKnockbackLanding
	if landing.objectID == 0 {
		e.registry.mutex.Unlock()
		return nil, nil
	}
	isCanceled := member.deployedObjectID != landing.objectID ||
		member.deployedHitPoint() <= 0 || member.isHeroSelectionPending
	now := e.now()
	if landing.pull != nil && member.playerPlacementRevision() != landing.placementRevision {
		isCanceled = true
	}
	if !isCanceled && (landing.isNativeJump || landing.pull != nil) && !landing.isLanded && member.advanceJump(now) {
		err := member.syncZoneHeroPose()
		if err != nil {
			e.registry.mutex.Unlock()
			return nil, fmt.Errorf("landingSync: %w", err)
		}
		e.registry.sessions[sessionKey] = member
	}
	if landing.pull != nil {
		defer e.registry.mutex.Unlock()
		if isCanceled || !now.Before(landing.readyAt) {
			err := landing.pull.clearLocked()
			if err != nil {
				return nil, fmt.Errorf("pullLanding: %w", err)
			}
		}
		return nil, nil
	}
	if !isCanceled && now.Before(landing.readyAt) {
		e.registry.mutex.Unlock()
		return nil, nil
	}
	if !isCanceled && landing.isLanded && e.now().Before(landing.holdUntil) {
		e.registry.mutex.Unlock()
		return nil, nil
	}
	isLandingDue := !isCanceled && !landing.isLanded
	member.heroKnockbackLanding = heroKnockbackLanding{}
	if !isCanceled && landing.isNativeJump && !landing.isLanded {
		landing.isLanded = true
		member.heroKnockbackLanding = landing
	}
	e.registry.sessions[sessionKey] = member
	e.registry.mutex.Unlock()
	if !isLandingDue {
		return nil, nil
	}
	// Authored knockback modifiers wait for the jump to finish, then call
	// ResetAnimationState before waiting for the outro. The reset exits the
	// looping airborne reaction and lets the client play its landing phase.
	landingPacket, err := npcraknet.ResetAnimation(landing.objectID, packet.SourceTime)
	if err != nil {
		return nil, fmt.Errorf("landingMarshal: %w", err)
	}
	packets := [][]byte{landingPacket}
	if member.binding.IsServerBot {
		// The bot has no owner socket. Its human host also receives the peer reset.
		e.registry.queuePeerPresentation(gameplayProducerIdentityFromSession(sessionKey, member, true), packets)
		return nil, nil
	}
	err = publishCampaignPeersAfterCommit(e.registry, packet, packets)
	if err != nil {
		return nil, fmt.Errorf("landingPublish: %w", err)
	}
	// Build 103's knockback template stops locomotion after resetting the
	// reaction. A00610 sends that stop snapshot only to the hero's owner.
	// Other systems also touch the motion while the hero is in the air, so only
	// a move that is really running replaces the stop.
	if landing.isStopRequired && !member.isPlayerMoving(e.now()) {
		stopPacket, err := raknet.MarshalApplication(raknet.ObjectPlayerMoveMessage{
			ObjectID: landing.objectID, GoalFlags: 0x20, GoalPosition: member.playerPosition,
		})
		if err != nil {
			return nil, fmt.Errorf("landingStop: %w", err)
		}
		packets = append(packets, stopPacket)
	}
	return packets, nil
}
