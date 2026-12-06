package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/zone"
	zonenavigation "github.com/darkspinnet/darkspin/server/zone/navigation"
)

const heroFearMovementInterval = 600 * time.Millisecond

// Only an accepted campaign fear movement owns this one terminal handoff.
// Status holds may ask for repeated stops, but cannot repeat the correction.
type heroFearMovementPose struct {
	zone           *zone.Zone
	userID         uint64
	peerGeneration uint64
	objectID       uint32
	deathRevision  uint64
}

func (e *gameplayPeerSession) retainHeroFearMovementPose() error {
	actor, isFound := e.zone.Hero().Snapshot(e.binding.UserID, e.generation)
	if !isFound || actor.ObjectID != e.deployedObjectID || actor.HitPoint <= 0 {
		return errors.New("fear movement hero unavailable")
	}
	e.enemyFearMovementPose = heroFearMovementPose{zone: e.zone, userID: actor.UserID,
		peerGeneration: actor.PeerGeneration, objectID: actor.ObjectID, deathRevision: actor.DeathRevision}
	return nil
}

// Refresh the goal without player input, always around the initial fear location.
// Revision and deployment checks prevent an old fear from moving a new hero.
func (e campaignNPCFearExpiryStep) move() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	now := e.runtime.now()
	if !isFound || member.generation != e.generation || member.isZoneTerminal() ||
		member.zone == nil || member.zone.NPCRandom() == nil ||
		member.campaignNPCFears[e.run.targetObjectID] != e.run ||
		e.run.revision != e.revision || member.deployedObjectID != e.run.targetObjectID ||
		member.deployedHitPoint() <= 0 || !member.isEnemyFearActive(now) {
		return nil, nil
	}
	if member.isEnemyStunActive(now) || member.isEnemySleepActive(now) ||
		member.isEnemyRootActive(now) || member.isOperativeCaged(now) {
		packets, err := member.stopHeroFearMovement(now)
		e.runtime.registry.sessions[e.sessionKey] = member
		if err != nil {
			return nil, fmt.Errorf("fearHeld: %w", err)
		}
		return packets, nil
	}
	destination, isDestinationFound, err := zonenavigation.RandomTeleportDestination(
		member.zone.Navigation(), member.zone.NPCRandom(),
		zonenavigation.RandomTeleportRequest{
			SourcePosition: e.run.origin, FootprintRadius: member.deployedCampaignNavigationRadius(),
			MinimumDistance: 1, NormalDistance: 4, MaximumDistance: 6,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("fearDestination: %w", err)
	}
	if !isDestinationFound {
		return nil, nil
	}
	err = member.startEnemyFearMovement(
		now, raknet.Vector3(destination), e.runtime.registry.passiveMovementIncrease(member),
	)
	e.runtime.registry.sessions[e.sessionKey] = member
	if err != nil {
		return nil, fmt.Errorf("fearMotion: %w", err)
	}
	packets, err := marshalHeroFearMovement(member, true)
	if err != nil {
		return nil, fmt.Errorf("fearMoveMarshal: %w", err)
	}
	return packets, nil
}

func marshalHeroFearMovement(member gameplayPeerSession, isMoving bool) ([][]byte, error) {
	goal := member.playerMovementGoal
	flags := uint32(0x01)
	if !isMoving {
		flags, goal = 0x20, member.playerPosition
	}
	targetObjectID := uint32(0)
	stopDistance := float32(0.1)
	// ObjectPlayerMove is ignored by the locally controlled hero. Reliable
	// locomotion reflection changes its goal just as it does for /follow.
	packet, err := raknet.MarshalApplication(raknet.LocomotionUpdateContractMessage{
		ObjectID: member.deployedObjectID, Locomotion: raknet.LocomotionReflection{
			GoalFlags: &flags, GoalPosition: &goal, PartialGoalPosition: &goal,
			TargetObjectID: &targetObjectID, DesiredStopDistance: &stopDistance,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("fearLocomotion: %w", err)
	}
	return [][]byte{packet}, nil
}

func (e *gameplayPeerSession) stopHeroFearMovement(now time.Time) ([][]byte, error) {
	pending := e.enemyFearMovementPose
	var orientation raknet.Quaternion
	if pending.objectID != 0 {
		if e.zone == nil || pending.zone != e.zone || pending.userID != e.binding.UserID ||
			pending.peerGeneration != e.generation || pending.objectID != e.deployedObjectID {
			return nil, errors.New("fear stop pose lifetime stale")
		}
		actor, isFound := e.zone.Hero().Snapshot(e.binding.UserID, e.generation)
		if !isFound || actor.ObjectID != pending.objectID || actor.DeathRevision != pending.deathRevision || actor.HitPoint <= 0 {
			return nil, errors.New("fear stop hero lifetime stale")
		}
		orientation = raknet.Quaternion(actor.Orientation)
	}
	err := e.stopPlayerMovement(now)
	if err != nil {
		return nil, fmt.Errorf("fearStop: %w", err)
	}
	packets, err := marshalHeroFearMovement(*e, false)
	if err != nil {
		return nil, fmt.Errorf("fearStopMarshal: %w", err)
	}
	if pending.objectID == 0 {
		return packets, nil
	}
	message, err := raknet.NewForcePhysicsUpdate(pending.objectID, e.playerPosition, orientation, raknet.Vector3{})
	if err != nil {
		return nil, fmt.Errorf("fearStopPose: %w", err)
	}
	posePacket, err := raknet.MarshalApplication(message)
	if err != nil {
		return nil, fmt.Errorf("fearStopPhysics: %w", err)
	}
	// The native transform callback seeds the mover; retain the owner-capable
	// reflected stop as the final command. This is not a periodic correction.
	e.enemyFearMovementPose = heroFearMovementPose{}
	packets = append([][]byte{posePacket}, packets...)
	return packets, nil
}
