package gameplay

import (
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
	"github.com/darkspinnet/darkspin/server/sim"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

type grenadeBounce struct {
	start, end sim.Position
	lob        sim.CrystalLob
	startedAt  time.Time
}

func (e *grenadeBounce) position(now time.Time) sim.Position {
	elapsed := max(0, now.Sub(e.startedAt))
	if elapsed >= e.lob.Duration {
		return e.end
	}
	return sim.LobPositionAt(e.start, e.lob, elapsed)
}

func (e campaignTossSchedule) startGrenadeBounceLocked(member *gameplayPeerSession) ([][]byte, error) {
	contact := e.plan.Destination
	// Build 103 A30D60 lifts the projectile one unit above the contact plane.
	contact.Z++
	err := e.advanceGrenadeLocked(member, e.plan.LaunchPosition, contact, e.plan.Lob)
	if err != nil {
		return nil, fmt.Errorf("grenadeStart: %w", err)
	}
	return e.grenadePackets(*member)
}

func (e campaignTossSchedule) continueGrenadeBounce() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !e.isCurrent(member, isFound) || e.run.isLanded {
		return nil, nil
	}
	previous := e.run.grenade
	err := e.advanceGrenadeLocked(&member, previous.start, previous.end, previous.lob)
	if err != nil {
		return nil, fmt.Errorf("grenadeContinue: %w", err)
	}
	return e.grenadePackets(member)
}

func (e campaignTossSchedule) advanceGrenadeLocked(member *gameplayPeerSession,
	origin, contact sim.Position, previous sim.CrystalLob,
) error {
	e.run.grenade = &grenadeBounce{end: contact}
	if previous.BounceCount == 0 || previous.BounceRestitution <= 0 {
		return nil
	}
	if previous.IsStopBounceOnCreature {
		isHit, err := e.grenadeHitCreature(*member, origin, previous)
		if err != nil {
			return fmt.Errorf("grenadeCollision: %w", err)
		}
		if isHit {
			return nil
		}
	}
	mesh := e.runtime.registry.abilityNavigationLocked(*member)
	layer, isFound := mesh.SelectDropLayer()
	if !isFound {
		return nil
	}
	random, err := e.runtime.registry.abilityRandomLocked(*member)
	if err != nil {
		return fmt.Errorf("grenadeRandom: %w", err)
	}
	// A30D60 varies each planar component independently and uses a two-unit
	// forward hop when the reflected displacement squared is below two.
	gain := previous.BounceRestitution
	dx := (contact.X - origin.X) * gain * (0.8 + 0.4*float32(random.Float64()))
	dy := (contact.Y - origin.Y) * gain * (0.8 + 0.4*float32(random.Float64()))
	if dx*dx+dy*dy < 2 {
		dx, dy = 2*previous.PlaneDirection.X, 2*previous.PlaneDirection.Y
	}
	end, isClear := grenadeLanding(mesh, layer, contact, dx, dy)
	if !isClear {
		return nil
	}
	height := max(float32(0.1), previous.Height*gain)
	remaining := previous.BounceCount - 1
	if height <= 0.1 {
		remaining = 0
	}
	speed := previous.PlaneDirectionVelocity * max(float32(1), gain*1.25)
	lob, err := sim.BuildTossLob(0, contact, end, height, 0, speed, remaining, gain,
		previous.IsGroundCollisionOnly, previous.IsStopBounceOnCreature)
	if err != nil {
		return fmt.Errorf("grenadeLob: %w", err)
	}
	err = scheduleNPCProducer(e.runtime.registry, e.packet, lob.Duration, e.continueGrenadeBounce)
	if err != nil {
		return fmt.Errorf("grenadeSchedule: %w", err)
	}
	e.run.grenade = &grenadeBounce{start: contact, end: end, lob: lob, startedAt: e.runtime.now()}
	return nil
}

func grenadeContactHeight(mesh *navigation.Mesh, contact, aim sim.Position) (float32, bool) {
	// Template 630 changes the first hop's XY range but leaves Z at the distant aim point.
	if contact.X == aim.X && contact.Y == aim.Y {
		return 0, false
	}
	layer, isFound := mesh.SelectDropLayer()
	if !isFound {
		return 0, false
	}
	surface, err := mesh.Project(navigation.Vec3(contact), navigation.ProjectionOptions{
		PlanLayer: layer, IsPlanar: true, MaxDistance: 0.05,
	})
	if err != nil {
		return 0, false
	}
	// Keep the original arc for small offsets and avoid snapping to a distant floor.
	offset := math.Abs(float64(surface.Position.Z - contact.Z))
	return surface.Position.Z, offset > 0.5 && offset <= 2
}

func grenadeLanding(mesh *navigation.Mesh, layer uint8, start sim.Position, dx, dy float32) (sim.Position, bool) {
	// Only continue across contiguous walkable ground. A projection across a
	// platform gap would let a grenade hit enemies on another floor.
	steps := max(1, int(math.Ceil(math.Hypot(float64(dx), float64(dy))*2)))
	point := navigation.Vec3(start)
	point.Z--
	options := navigation.ProjectionOptions{PlanLayer: layer, IsPlanar: true, MaxDistance: 0.05}
	for index := 0; index <= steps; index++ {
		fraction := float32(index) / float32(steps)
		point.X, point.Y = start.X+dx*fraction, start.Y+dy*fraction
		surface, err := mesh.Project(point, options)
		if err != nil || math.Abs(float64(surface.Position.Z-point.Z)) > 0.5 {
			return sim.Position{}, false
		}
		point.Z = surface.Position.Z
		options.ComponentID, options.IsComponentConstrained = surface.ComponentID, true
	}
	point.Z++
	if !mesh.IsSegmentClear(navigation.Vec3(start), point, layer) {
		return sim.Position{}, false
	}
	return sim.Position(point), true
}

func (e campaignTossSchedule) grenadeHitCreature(member gameplayPeerSession, origin sim.Position, lob sim.CrystalLob) (bool, error) {
	volume := e.runtime.program.ProjectileDefinition(e.plan.Definition.Toss.ProjectileNoun, 0).CreatureVolumeFor(false)
	if volume.Kind == sim.ProjectileVolumeNone {
		return false, nil
	}
	now := e.runtime.now()
	timestamp := advanceHeroArrivalTimestamp(e.packet.SourceTime, e.startTime, now)
	enemies := e.runtime.registry.abilityTargetsLocked(e.runtime, member, e.plan.Definition, timestamp)
	arena, isArena := enemies.(*arenaAbilityTargets)
	for _, target := range enemies.LiveSnapshots() {
		if isArena && arena.isIntangible(target.Plan.ObjectID, now) {
			continue
		}
		if target.Plan.IsFixture || target.Faction != zonenpc.FactionNonPlayerAligned || !target.IsPublished || target.IsDefeated || target.HitPoint <= 0 {
			continue
		}
		geometry, isFallback, err := abilityTargetProjectileGeometryLocked(e.runtime, member, target)
		if err != nil {
			return false, fmt.Errorf("grenadeGeometry: %w", err)
		}
		if isFallback && geometry.TargetMaximum == geometry.TargetMinimum {
			continue
		}
		for elapsed := time.Duration(0); elapsed < lob.Duration; elapsed += abilityraknet.ProjectileCollisionTick {
			start := sim.LobPositionAt(origin, lob, elapsed)
			end := sim.LobPositionAt(origin, lob, min(elapsed+abilityraknet.ProjectileCollisionTick, lob.Duration))
			delta := game.Vec3(end).Sub(game.Vec3(start))
			length := delta.Length()
			if length <= 0 {
				continue
			}
			hit, collisionErr := sim.ResolveProjectileVolumeCollision(sim.ProjectileBoxCollisionInput{
				ProjectilePosition: start, ProjectileDirection: sim.Position(delta.Scale(1 / length)), MaximumDistance: length,
				TargetPosition: sim.Position(target.Plan.Position), TargetMinimum: geometry.TargetMinimum, TargetMaximum: geometry.TargetMaximum,
			}, volume)
			if collisionErr != nil {
				return false, fmt.Errorf("grenadeSweep: %w", collisionErr)
			}
			if hit.IsDirectHit {
				return true, nil
			}
		}
	}
	return false, nil
}

func (e campaignTossSchedule) grenadePackets(member gameplayPeerSession) ([][]byte, error) {
	bounce := e.run.grenade
	if bounce.lob.Duration == 0 {
		packet, err := abilityraknet.SettleGrenade(e.projectileObjectID, bounce.end)
		if err != nil {
			return nil, fmt.Errorf("grenadeStop: %w", err)
		}
		err = e.scheduleLandingLocked(member)
		if err != nil {
			return nil, fmt.Errorf("grenadeFuse: %w", err)
		}
		return [][]byte{packet}, nil
	}
	timestamp := advanceHeroArrivalTimestamp(e.packet.SourceTime, e.startTime, bounce.startedAt)
	packets, err := abilityraknet.BounceGrenade(e.projectileObjectID, bounce.start, bounce.end, bounce.lob, timestamp)
	if err != nil {
		return nil, fmt.Errorf("grenadeMove: %w", err)
	}
	return packets, nil
}
