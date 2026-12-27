package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
)

type rollingGrenade struct {
	campaignNPCLobSchedule
	position, facing game.Vec3
	speed, remaining float32
	started          time.Time
	elapsed          time.Duration
	fallback         zoneability.ProjectileCollisionGeometry
	isFinal          bool
}

func (e campaignNPCLobSchedule) launchRollingGrenadeLocked(member *gameplayPeerSession) ([][]byte, error) {
	now := e.runtime.now()
	destination := e.plan.TargetPosition
	target, isFound := member.campaignNPCTarget(e.generation, e.plan.TargetObjectID)
	if isFound {
		sample, err := e.runtime.registry.sampleNPCTargetLocked(member.zone, target, now)
		if err != nil {
			return nil, fmt.Errorf("rollAim: %w", err)
		}
		destination = sample.Position
	}
	geometry, err := e.runtime.program.ProjectileGeometry(0)
	if err != nil {
		return nil, fmt.Errorf("rollGeometry: %w", err)
	}
	origin := game.Vec3(e.toss.LaunchPosition)
	delta := destination.Sub(origin)
	facing := e.plan.TargetPosition.Sub(e.plan.SourcePosition)
	facing.Z = 0
	roll := rollingGrenade{campaignNPCLobSchedule: e, position: origin, facing: facing.Scale(1 / facing.Length()), speed: e.plan.Profile.ProjectileSpeed,
		remaining: delta.Length(), started: now, fallback: geometry}
	return roll.startLocked(true)
}

func (e rollingGrenade) startLocked(isLaunch bool) ([][]byte, error) {
	packets, err := abilityraknet.RollingGrenade(e.projectileObjectID, e.plan.Profile.ProjectileNoun, sim.Position(e.position), sim.Position(e.facing), e.speed, e.remaining, isLaunch)
	if err != nil {
		return nil, fmt.Errorf("rollNotify: %w", err)
	}
	err = e.scheduleLocked()
	if err != nil {
		return nil, fmt.Errorf("rollStart: %w", err)
	}
	return packets, nil
}

func (e rollingGrenade) scheduleLocked() error {
	interval := min(time.Second/30, time.Duration(float64(time.Second)*float64(e.remaining)/float64(e.speed)))
	e.elapsed += interval
	delay := max(time.Millisecond, e.started.Add(e.elapsed).Sub(e.runtime.now()))
	cancel, err := scheduleNPCProducers(e.runtime.registry, e.packet, []raknet.ScheduledPacketProducer{{Delay: delay, Produce: e.step}})
	if err != nil {
		return fmt.Errorf("rollSchedule: %w", err)
	}
	e.run.cancelFlight = cancel
	return nil
}

func (e rollingGrenade) step() ([][]byte, error) {
	registry := e.runtime.registry
	registry.mutex.Lock()
	member, isFound := registry.sessions[e.sessionKey]
	if !e.isCurrent(member, isFound) {
		registry.mutex.Unlock()
		return nil, nil
	}
	isEnded, err := e.advanceLocked(&member)
	if err != nil {
		registry.mutex.Unlock()
		return e.fail("grenadeStep", err)
	}
	if !isEnded {
		err = e.scheduleLocked()
		registry.mutex.Unlock()
		if err != nil {
			return e.fail("grenadeContinue", err)
		}
		return nil, nil
	}
	if e.isFinal {
		registry.mutex.Unlock()
		e.toss.Destination = sim.Position(e.position)
		e.toss.Lob.PlaneDirection = sim.Position(e.facing)
		e.toss.Lob.Duration = e.elapsed
		return e.landing()
	}
	// Build 103 chunk 438 reuses the projectile for a short second roll.
	e.isFinal, e.speed, e.remaining = true, 1, 0.125
	packets, err := e.startLocked(false)
	registry.mutex.Unlock()
	if err != nil {
		return e.fail("grenadeFinal", err)
	}
	return packets, nil
}

func (e *rollingGrenade) advanceLocked(member *gameplayPeerSession) (bool, error) {
	distance := min(e.remaining, e.speed/30)
	if distance <= 0 {
		return true, nil
	}
	mesh := member.zone.Navigation()
	next := e.position.Add(e.facing.Scale(distance))
	height, isFound := mesh.RollingGround(navigation.Vec3(next), distance*5)
	if isFound {
		next.Z = height
	}
	direction := e.facing
	direction.Z = (next.Z - e.position.Z) / distance
	direction = direction.Scale(1 / direction.Length())
	definition := e.runtime.program.ProjectileDefinition(e.plan.Profile.ProjectileNoun, 0)
	nearest, isHit, err := mesh.FirstProjectileObstacleContact(navigation.Vec3(e.position), navigation.Vec3(direction), distance, definition.OtherVolume)
	if err != nil {
		return false, fmt.Errorf("rollObstacle: %w", err)
	}
	now := e.runtime.now()
	for _, target := range member.zone.LiveNPCTargetsForAttack(e.objectID, e.plan.TargetObjectID) {
		if nearest <= 0 {
			break
		}
		if e.runtime.isGhostFormTarget(member, target) {
			continue
		}
		sample, sampleErr := e.runtime.registry.sampleNPCTargetLocked(member.zone, target, now)
		if sampleErr != nil {
			return false, fmt.Errorf("rollPose: %w", sampleErr)
		}
		geometry, isFallback := e.runtime.projectileTargetGeometryLocked(member, target, e.fallback)
		if isFallback {
			geometry = e.fallback
		}
		contact, contactErr := sim.ResolveProjectileVolumeCollision(sim.ProjectileBoxCollisionInput{
			ProjectilePosition: sim.Position(e.position), ProjectileDirection: sim.Position(direction), TargetPosition: sim.Position(sample.Position),
			TargetMinimum: geometry.TargetMinimum, TargetMaximum: geometry.TargetMaximum, MaximumDistance: nearest,
		}, definition.CreatureVolumeFor(false))
		if contactErr != nil {
			return false, fmt.Errorf("rollTarget: %w", contactErr)
		}
		if contact.IsDirectHit {
			nearest, isHit = contact.TravelDistance, true
		}
	}
	e.position = e.position.Add(direction.Scale(nearest))
	e.remaining -= nearest
	return isHit || e.remaining <= 0.00001, nil
}
