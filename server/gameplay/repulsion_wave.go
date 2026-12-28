package gameplay

import (
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
)

const repulsionScanInterval = time.Second / 30
const repulsionProjectileInnerRadius = float32(2)
const repulsionProjectileMaximumSpeed = float32(20)
const repulsionProjectileMinimumSpeed = float32(7)

type repulsionWave struct {
	collidedObjects map[uint32]struct{}
	isStarted       bool
}

type heroRepulsionPulse struct {
	heroRepulsionSchedule
	deadline time.Duration
	radius   float32
}

func (e heroRepulsionSchedule) producers() []raknet.ScheduledPacketProducer {
	maximumRadius := e.definition.Radius - e.definition.Distance
	duration := time.Duration(math.Ceil(float64(maximumRadius) / float64(e.definition.Speed) * float64(time.Second)))
	producers := make([]raknet.ScheduledPacketProducer, 0, int(duration/repulsionScanInterval)+3)
	for elapsed := repulsionScanInterval; elapsed < duration; elapsed += repulsionScanInterval {
		pulse := heroRepulsionPulse{heroRepulsionSchedule: e,
			deadline: e.definition.HitDelay + elapsed,
			radius:   float32(elapsed.Seconds()) * e.definition.Speed}
		producers = append(producers, raknet.ScheduledPacketProducer{Delay: pulse.deadline, Produce: pulse.hit})
	}
	last := heroRepulsionPulse{heroRepulsionSchedule: e,
		deadline: e.definition.HitDelay + duration, radius: maximumRadius}
	return append(producers,
		raknet.ScheduledPacketProducer{Delay: last.deadline, Produce: last.hit},
		raknet.ScheduledPacketProducer{Delay: e.definition.ReleaseDelay, Produce: e.release},
	)
}

func (e heroRepulsionPulse) timestamp() uint64 {
	return e.packet.SourceTime + uint64(e.deadline/time.Millisecond)
}

// The native radius query compares the three-dimensional center distance
// against the sum of the query radius and the object's spatial bound radius.
// Record contact before the creature or projectile callback, as the Lua job does.
func (e heroRepulsionPulse) contact(objectID uint32, position game.Vec3, footprintRadius float32) bool {
	if _, isCollided := e.wave.collidedObjects[objectID]; isCollided {
		return false
	}
	if position.Sub(e.center).Length() >= e.radius+max(0, footprintRadius) {
		return false
	}
	e.wave.collidedObjects[objectID] = struct{}{}
	return true
}

// The reflected projectile leaves its old server flight. Both modes use the
// same realm-owned projectile identity and retirement, including co-op aliases.
func (e heroRepulsionPulse) reflectProjectilesLocked(source *gameplayPeerSession) ([][]byte, error) {
	registry := e.runtime.registry
	owners := registry.hostileProjectileOwnersLocked(source, e.sessionKey)
	now := e.runtime.now()
	var packets [][]byte
	for _, owner := range owners {
		snapshot := owner.run.Snapshot(now)
		if !snapshot.IsActive {
			continue
		}
		position := game.Vec3(snapshot.Position)
		footprint, err := e.runtime.program.FootprintRadius(snapshot.ProjectileNoun)
		if err != nil {
			// Some tracked flights have no authored footprint in the catalog.
			footprint = 0
		}
		if !e.contact(owner.objectID, position, footprint) {
			continue
		}
		delta := position.Sub(e.center)
		distance := delta.Length()
		direction := game.Vec3{}
		if distance > 0 {
			direction = delta.Scale(1 / distance)
		}
		falloff := min(float32(1), max(float32(0),
			(distance-repulsionProjectileInnerRadius)/(e.definition.Radius-repulsionProjectileInnerRadius)))
		speed := repulsionProjectileMaximumSpeed -
			(repulsionProjectileMaximumSpeed-repulsionProjectileMinimumSpeed)*falloff
		team := abilityActorTeam(*source)
		linearVelocity := raknet.Vector3{X: direction.X * speed, Y: direction.Y * speed}
		projectilePosition := raknet.Vector3(position)
		objectPacket, err := raknet.MarshalApplication(raknet.ObjectUpdateContractMessage{
			ObjectID: owner.objectID,
			Object: raknet.ObjectReflection{Team: &team, Position: &projectilePosition,
				LinearVelocity: &linearVelocity},
		})
		if err != nil {
			return nil, fmt.Errorf("repulsionObject[%d]: %w", owner.objectID, err)
		}
		targetObjectID := uint32(0)
		initialDirection := raknet.Vector3(direction)
		reflectedLastUpdate := int32(1000)
		locomotionPacket, err := raknet.MarshalApplication(raknet.LocomotionUpdateContractMessage{
			ObjectID: owner.objectID,
			Locomotion: raknet.LocomotionReflection{
				Projectile: &raknet.ProjectileParameter{Speed: speed, Range: owner.run.Definition().Distance,
					Direction: initialDirection},
				TargetObjectID: &targetObjectID, TargetPosition: &projectilePosition,
				InitialDirection: &initialDirection, ReflectedLastUpdate: &reflectedLastUpdate,
			},
		})
		if err != nil {
			return nil, fmt.Errorf("repulsionLocomotion[%d]: %w", owner.objectID, err)
		}
		retirement := registry.projectileRetirements[owner.run]
		if retirement == nil || retirement.isRetired || retirement.isRetirementPending {
			continue
		}
		err = registry.retireProjectileFreezesLocked(retirement)
		if err != nil {
			return nil, fmt.Errorf("repulsionFreeze[%d]: %w", owner.objectID, err)
		}
		registry.retireTimeBubbleProjectileLocked(retirement.originalZone, owner.objectID, owner.run, now)
		registry.stopPullFlightLocked(retirement)
		retirement.isRetired = true
		delete(registry.projectileRetirements, owner.run)
		registry.untrackRetiredProjectileLocked(retirement)
		owner.run.Stop()
		packets = append(packets, objectPacket, locomotionPacket)
	}
	*source = registry.sessions[e.sessionKey]
	return packets, nil
}
