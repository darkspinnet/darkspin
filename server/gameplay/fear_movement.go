package gameplay

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/zone"
	zonenavigation "github.com/darkspinnet/darkspin/server/zone/navigation"
)

const heroFearMovementInterval = 600 * time.Millisecond
const authoredFearSpeedBonus = float32(0.5)

func authoredFearDestination(source game.Vec3, random func() float64,
	project func(game.Vec3) (game.Vec3, bool, error),
) (game.Vec3, bool, error) {
	// The template makes one attempt and three retries, all measured from
	// the current position. Bounded path searches keep the registry responsive.
	for range 4 {
		angle := random() * 2 * math.Pi
		distance := 5 + float32(random()*5)
		candidate := source.Add(game.Vec3{X: float32(math.Cos(angle)) * distance, Y: float32(math.Sin(angle)) * distance})
		destination, isFound, err := project(candidate)
		if err != nil {
			return game.Vec3{}, false, fmt.Errorf("fearGoalProject: %w", err)
		}
		if isFound && destination != source {
			return destination, true, nil
		}
	}
	return source, false, nil
}

func heroFearPosition(member gameplayPeerSession, at time.Time) (game.Vec3, error) {
	if member.playerMotion == nil {
		return game.Vec3(member.playerPosition), nil
	}
	position, err := member.playerMotion.SamplePosition(at)
	if err != nil {
		return game.Vec3{}, fmt.Errorf("fearMotionSample: %w", err)
	}
	return game.Vec3(position), nil
}

func heroFearNeedsGoal(member gameplayPeerSession, position game.Vec3) bool {
	if member.playerMotion == nil || !member.playerMotion.Snapshot().Movement().IsMoving {
		return true
	}
	return game.Vec3(member.playerMovementGoal).Sub(position).Length() <= 1.5*max(float32(0.1), member.deployedCampaignActorFootprintRadius())
}

func (e *campaignNPCFearRun) usesTemplateFearSpeed() bool {
	switch e.modifierName {
	case "FearNova", "Fear", "NocturnaSpecialHomerFear", "ShadowPanic", "Modifier_ScaldronBoss_ShadowPanic":
		return true
	default:
		return false
	}
}

// Only an accepted campaign fear movement owns this one terminal handoff.
// Status holds may ask for repeated stops, but cannot repeat the correction.
type heroFearMovementPose struct {
	zone           *zone.Zone
	userID         uint64
	peerGeneration uint64
	objectID       uint32
	deathRevision  uint64
}

type heroFearRecovery struct {
	blockedCommand    raknet.ActionCommon
	blockedMove       raknet.ActionMovementData
	until             time.Time
	pursuitGeneration uint64
}

func (e *gameplayPeerSession) retainHeroFearMovementPose() error {
	actor, isFound := e.zone.Hero().Snapshot(e.binding.UserID, e.generation)
	if !isFound || actor.ObjectID != e.deployedObjectID || actor.HitPoint <= 0 {
		return errors.New("fear movement hero unavailable")
	}
	if e.enemyFearMovementPose.objectID == 0 {
		e.fearRecovery = heroFearRecovery{}
	}
	e.enemyFearMovementPose = heroFearMovementPose{zone: e.zone, userID: actor.UserID,
		peerGeneration: actor.PeerGeneration, objectID: actor.ObjectID, deathRevision: actor.DeathRevision}
	return nil
}

// Refresh the current fear's movement goal without player input. Revision
// and deployment checks prevent a stale fear from moving a replacement hero.
func (e campaignNPCFearExpiryStep) move() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	source, isFound := e.runtime.registry.sessions[e.sessionKey]
	now := e.runtime.now()
	if !isFound || source.generation != e.generation || source.isZoneTerminal() ||
		source.zone == nil || source.zone.NPCRandom() == nil ||
		source.campaignNPCFears[e.run.targetObjectID] != e.run || e.run.revision != e.revision {
		return nil, nil
	}
	member, memberKey := e.runtime.campaignFearRecipientLocked(&source, e.run)
	if member == nil || member.deployedHitPoint() <= 0 || !member.isEnemyFearActive(now) {
		return nil, nil
	}
	if memberKey == "" {
		memberKey = e.sessionKey
	}
	var speedPackets [][]byte
	if e.run.usesTemplateFearSpeed() && member.enemyFearSpeedExpiresAt.Before(e.run.expiresAt) {
		isSpeedBoosted := now.Before(member.enemyFearSpeedExpiresAt)
		member.enemyFearSpeedExpiresAt = e.run.expiresAt
		e.runtime.registry.sessions[memberKey] = *member
		if !isSpeedBoosted {
			packet, err := marshalGraviticSpeed(*member)
			if err != nil {
				return nil, fmt.Errorf("fearSpeedAttribute: %w", err)
			}
			speedPackets = append(speedPackets, packet)
		}
	}
	if member.isEnemyStunActive(now) || member.isEnemySleepActive(now) ||
		member.isEnemyRootActive(now) || member.isOperativeCaged(now) {
		packets, err := member.stopHeroFearMovement(now)
		e.runtime.registry.sessions[memberKey] = *member
		if err != nil {
			return nil, fmt.Errorf("fearHeld: %w", err)
		}
		return append(speedPackets, packets...), nil
	}
	position, err := heroFearPosition(*member, now)
	if err != nil {
		return speedPackets, fmt.Errorf("fearPosition: %w", err)
	}
	if member.enemyFearMovementPose.objectID == member.deployedObjectID && !heroFearNeedsGoal(*member, position) {
		return speedPackets, nil
	}
	destination, isDestinationFound, err := e.destination(*member, position)
	if err != nil {
		return speedPackets, fmt.Errorf("fearDestination: %w", err)
	}
	if !isDestinationFound {
		return speedPackets, nil
	}
	err = member.startEnemyFearMovement(
		now, raknet.Vector3(destination), e.runtime.registry.passiveMovementIncrease(*member),
	)
	e.runtime.registry.sessions[memberKey] = *member
	if err != nil {
		return speedPackets, fmt.Errorf("fearMotion: %w", err)
	}
	packets, err := marshalHeroFearMovement(*member, true)
	if err != nil {
		return speedPackets, fmt.Errorf("fearMoveMarshal: %w", err)
	}
	return append(speedPackets, packets...), nil
}

func (e campaignNPCFearExpiryStep) destination(member gameplayPeerSession, position game.Vec3) (game.Vec3, bool, error) {
	isPanic := e.run.modifierName == "ShadowPanic" || e.run.modifierName == "Modifier_ScaldronBoss_ShadowPanic"
	caster, isCasterFound := member.zone.NPCs().LiveNPC(e.run.sourceObjectID)
	if isPanic && isCasterFound && caster.HitPoint > 0 {
		target, isTargetFound := member.campaignNPCTarget(member.generation, e.run.targetObjectID)
		if !isTargetFound {
			return game.Vec3{}, false, nil
		}
		direction := caster.Plan.Position.Sub(position)
		length := direction.Length()
		gap := campaignNPCSurfaceDistance(caster.Plan, position, target.ActorFootprintRadius)
		if gap < .1 || length <= 0 {
			return position, true, nil
		}
		direction = direction.Scale(1 / length)
		lateral := game.Vec3{X: direction.Y, Y: -direction.X}.Scale(float32(member.zone.NPCRandom().Float64()*4 - 2))
		desired := position.Add(direction.Scale(min(gap, 3))).Add(lateral)
		goal, isFound, err := zonenavigation.ReachableTeleportDestination(member.zone.Navigation(), position, desired,
			member.deployedCampaignNavigationRadius())
		if err != nil {
			return game.Vec3{}, false, fmt.Errorf("panicMotionGoal: %w", err)
		}
		return goal, isFound, nil
	}
	// Build 103 receives the same goal and partial goal here, so a server-only detour can cause a snap at expiry.
	destination, isFound, err := authoredFearDestination(position, member.zone.NPCRandom().Float64,
		func(candidate game.Vec3) (game.Vec3, bool, error) {
			return zonenavigation.DirectMovementDestination(member.zone.Navigation(), position, candidate, member.deployedCampaignNavigationRadius())
		})
	if err != nil {
		return game.Vec3{}, false, fmt.Errorf("fearRandomDestination: %w", err)
	}
	return destination, isFound, nil
}

func marshalHeroFearMovement(member gameplayPeerSession, isMoving bool) ([][]byte, error) {
	goal := member.playerMovementGoal
	flags := uint32(0x01)
	if !isMoving {
		flags, goal = 0x20, member.playerPosition
	}
	targetObjectID := uint32(0)
	stopDistance := 1.5 * max(float32(0.1), member.deployedCampaignActorFootprintRadius())
	if !isMoving {
		stopDistance = 0
	}
	// Build 103 can skip ObjectPlayerMove for the local hero.
	packet, err := raknet.MarshalApplication(raknet.LocomotionUpdateContractMessage{
		ObjectID: member.deployedObjectID, Locomotion: raknet.LocomotionReflection{
			GoalFlags: &flags, GoalPosition: &goal, PartialGoalPosition: &goal,
			TargetObjectID: &targetObjectID, AllowedStopDistance: &stopDistance, DesiredStopDistance: &stopDistance,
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
	if !e.isEnemyFearActive(now) {
		e.fearRecovery.until = now.Add(heroFearMovementInterval)
	}
	packets = append([][]byte{posePacket}, packets...)
	return packets, nil
}
