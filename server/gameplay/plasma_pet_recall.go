package gameplay

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	actionraknet "github.com/darkspinnet/darkspin/server/zone/action/raknet103"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
	zonenavigation "github.com/darkspinnet/darkspin/server/zone/navigation"
)

const plasmaPetRecallRelease = 1680 * time.Millisecond
const plasmaPetRecallPollInterval = 250 * time.Millisecond

type campaignPlasmaPetRecallPoll struct {
	run       *plasmaSentinelActiveRun
	objectID  uint32
	startedAt time.Time
	timestamp uint64
}

func (e campaignPlasmaPetRecallPoll) schedule() {
	timer := e.run.runtime.npc.timer
	if timer == nil {
		return
	}
	cancel, err := timer.Schedule(plasmaPetRecallPollInterval, e.execute)
	if err == nil && cancel == nil {
		err = errors.New("recall cancellation unavailable")
	}
	if err != nil {
		if cancel != nil {
			cancel()
		}
		if e.run.runtime.logger != nil {
			e.run.runtime.logger.Printf("Pain Hound recall scheduling failed object=%d: %v", e.objectID, err)
		}
	}
}

func (e campaignPlasmaPetRecallPoll) execute() {
	runtime := e.run.runtime
	registry := runtime.registry
	registry.mutex.Lock()
	member, isFound := registry.sessions[e.run.sessionKey]
	index, isPetFound := e.run.petIndex(e.objectID)
	if registry.isClosed || !e.run.isCurrent(member, isFound) || !isPetFound ||
		member.deployedObjectID != e.run.ownerObjectID || member.deployedHitPoint() <= 0 ||
		member.zone == nil || member.isZoneTerminal() {
		registry.mutex.Unlock()
		return
	}
	now := runtime.now()
	timestamp := advanceHeroArrivalTimestamp(e.timestamp, e.startedAt, now)
	pet := &e.run.pets[index]
	isResumeDue := !pet.recallReleaseAt.IsZero() && !now.Before(pet.recallReleaseAt)
	if isResumeDue {
		pet.recallReleaseAt = time.Time{}
	}
	packets, err := e.run.recallCampaignPetLocked(&member, plasmaPetOwnerPosition(member, now), now, timestamp, e.objectID)
	if len(packets) != 0 {
		registry.sessions[e.run.sessionKey] = member
		registry.queueChannelPresentationLocked(member.zone, packets)
	}
	registry.mutex.Unlock()
	if err != nil && runtime.logger != nil {
		runtime.logger.Printf("Pain Hound recall failed object=%d: %v", e.objectID, err)
	}
	e.schedule()
	if isResumeDue && len(packets) == 0 {
		step := plasmaPetBirthStep{run: e.run, packet: e.run.packet.Autonomous(), objectID: e.objectID, timestamp: timestamp,
			identity: registry.producerGuard.identity(e.run.sessionKey)}
		step.scheduleAttack()
	}
}

func plasmaPetOwnerPosition(member gameplayPeerSession, at time.Time) game.Vec3 {
	if member.playerMotion != nil {
		motion, err := member.playerMotion.SampleMovement(at)
		if err == nil {
			return game.Vec3(motion.Position)
		}
		// Move validation already owns the accepted static pose.
	}
	return game.Vec3(member.playerPosition)
}

func arenaPlasmaPetOwnerOrientation(member gameplayPeerSession, fallback raknet.Quaternion) raknet.Quaternion {
	if member.playerMotion == nil {
		return fallback
	}
	direction := member.playerMotion.Velocity()
	if direction.X == 0 && direction.Y == 0 {
		return fallback
	}
	halfYaw := 0.5 * (math.Atan2(float64(direction.Y), float64(direction.X)) - math.Pi/2)
	sine, cosine := math.Sincos(halfYaw)
	return raknet.Quaternion{Z: float32(sine), W: float32(cosine)}
}

func (e *plasmaSentinelActiveRun) recallCampaignPetLocked(member *gameplayPeerSession, ownerPosition game.Vec3,
	at time.Time, timestamp uint64, objectID uint32,
) ([][]byte, error) {
	if e == nil || member.zone == nil || member.zone.Companion() == nil ||
		member.deployedObjectID != e.ownerObjectID || member.generation != e.generation {
		return nil, nil
	}
	index, isPetFound := e.petIndex(objectID)
	activation, isActive := member.sagePassiveActivations[objectID]
	if !isPetFound || !isActive || activation.Attack != nil {
		return nil, nil
	}
	companion := member.zone.Companion()
	actor, isFound := companion.RefreshMovement(objectID, at)
	if !isFound || actor.OwnerObjectID != e.ownerObjectID || actor.PeerGeneration != e.generation {
		return nil, nil
	}
	orientation := e.orientation
	if owner, isFound := member.zone.Hero().SnapshotByObjectID(e.ownerObjectID); isFound {
		orientation = raknet.Quaternion(owner.Orientation)
	}
	packets, destination, err := e.pets[index].recall(companion, member.zone.Navigation(), member.zone.NPCRandom(),
		actor, ownerPosition, orientation, at, timestamp)
	if len(packets) != 0 {
		activation.Position = raknet.Vector3(destination)
		activation.TargetObjectID = 0
		member.sagePassiveActivations[objectID] = activation
	}
	if err != nil {
		return packets, fmt.Errorf("painHoundRecall: %w", err)
	}
	return packets, nil
}

// The build-103 PlasmaSentinelPet phase tries Teleport before PetTargeting when
// its owner is over 25 units away. Lua chunk 945 uses a 3-unit rotated offset.
func (e *plasmaSentinelPetRun) recall(companion *zonecompanion.Session, mesh *navigation.Mesh, random *sim.SimulatorRandom,
	actor zonecompanion.Actor, ownerPosition game.Vec3, orientation raknet.Quaternion, at time.Time, timestamp uint64,
) ([][]byte, game.Vec3, error) {
	if e.objectID != actor.ObjectID || actor.HitPoint <= 0 || !actor.IsCombatant || !actor.IsTargetable ||
		actor.IsAttackDisabled || actor.IsAbilityControlled || actor.TargetObjectID != 0 ||
		actor.IsCinematicImmobilized(at) || at.Before(e.recallReadyAt) || actor.PositionAt(at).Sub(ownerPosition).Length() <= 25 ||
		random == nil {
		return nil, game.Vec3{}, nil
	}
	orientation = raknet.Quaternion(normalizedHeroOrientation(orientation))
	right := game.Vec3{
		X: 1 - 2*(orientation.Y*orientation.Y+orientation.Z*orientation.Z),
		Y: 2 * (orientation.X*orientation.Y + orientation.W*orientation.Z),
		Z: 2 * (orientation.X*orientation.Z - orientation.W*orientation.Y),
	}
	roll, err := sim.ScriptRandom(random)
	if err != nil {
		return nil, game.Vec3{}, fmt.Errorf("recallAngle: %w", err)
	}
	angle := float32(3.14) * float32(roll)
	sine, cosine := math.Sincos(float64(angle))
	desired := ownerPosition.Add(game.Vec3{
		X: 3 * (right.X*float32(cosine) - right.Y*float32(sine)),
		Y: 3 * (right.X*float32(sine) + right.Y*float32(cosine)),
		Z: 3 * right.Z,
	})
	destination, isProjected, err := zonenavigation.ProjectPosition(mesh, desired, actor.ActorFootprintRadius())
	if err != nil {
		return nil, game.Vec3{}, fmt.Errorf("recallNavigation: %w", err)
	}
	if mesh != nil && !isProjected {
		return nil, game.Vec3{}, nil
	}
	animation, err := abilityraknet.Animation(e.objectID, "cast_teleport", timestamp)
	if err != nil {
		return nil, game.Vec3{}, fmt.Errorf("recallAnimation: %w", err)
	}
	packets, err := actionraknet.Teleport(actionraknet.TeleportRequest{
		ObjectID: e.objectID, Position: destination, Orientation: game.Quaternion(orientation),
	})
	if err != nil {
		return nil, game.Vec3{}, fmt.Errorf("recallTeleport: %w", err)
	}
	err = companion.SetPosition(e.objectID, destination)
	if err != nil {
		return nil, game.Vec3{}, fmt.Errorf("recallPosition: %w", err)
	}
	e.recallReadyAt = at.Add(3 * time.Second)
	e.recallReleaseAt = at.Add(plasmaPetRecallRelease)
	_, err = companion.HoldFollow(e.objectID, at, e.recallReleaseAt)
	if err != nil {
		return append([][]byte{animation}, packets...), destination, fmt.Errorf("recallFollowHold: %w", err)
	}
	return append([][]byte{animation}, packets...), destination, nil
}
