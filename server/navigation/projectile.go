package navigation

import (
	"fmt"
	"math"

	"github.com/darkspinnet/darkspin/server/sim"
)

// Build 103 A29870 uses the full actor pose for physics, even when
// navigation uses only the planar heading.
func projectileBoxAxes(rotation Vec3) *[3]Vec3 {
	sx, cx := math.Sincos(float64(rotation.X) * math.Pi / 180)
	sy, cy := math.Sincos(float64(rotation.Y) * math.Pi / 180)
	sz, cz := math.Sincos(float64(rotation.Z) * math.Pi / 180)
	return &[3]Vec3{
		{float32(cz * cy), float32(sz * cy), float32(-sy)},
		{float32(cz*sy*sx - sz*cx), float32(sz*sy*sx + cz*cx), float32(cy * sx)},
		{float32(cz*sy*cx + sz*sx), float32(sz*sy*cx - cz*sx), float32(cy * cx)},
	}
}

func (e Obstacle) projectileLocal(direction Vec3) Vec3 {
	axes := e.projectileAxes
	if axes == nil {
		return e.localDirection(direction)
	}
	return Vec3{dot(direction, axes[0]), dot(direction, axes[1]), dot(direction, axes[2])}
}

// FirstProjectileObstacleContact returns the earliest terrain, scenery or marker hit.
func (e *Mesh) FirstProjectileObstacleContact(start, direction Vec3, distance float32, volume sim.ProjectileVolume) (float32, bool, error) {
	nearest, isHit, err := e.firstProjectileObstacleContact(start, direction, distance, volume, false)
	if err != nil {
		return 0, false, fmt.Errorf("worldContact: %w", err)
	}
	return nearest, isHit, nil
}

func (e *Mesh) FirstStaticProjectileObstacleContact(start, direction Vec3, distance float32, volume sim.ProjectileVolume) (float32, bool, error) {
	nearest, isHit, err := e.firstProjectileObstacleContact(start, direction, distance, volume, true)
	if err != nil {
		return 0, false, fmt.Errorf("staticWorldContact: %w", err)
	}
	return nearest, isHit, nil
}

func (e *Mesh) firstProjectileObstacleContact(start, direction Vec3, distance float32, volume sim.ProjectileVolume, isStaticOnly bool) (float32, bool, error) {
	if e == nil || volume.Kind == sim.ProjectileVolumeNone {
		return distance, false, nil
	}
	if volume.Kind == sim.ProjectileVolumeLegacyBox {
		if isStaticOnly {
			return distance, false, nil
		}
		// Older content stores have no decoded ProjectileDef. Retain the
		// point query in that case; authored null volumes skip it entirely.
		end := Vec3{X: start.X + direction.X*distance, Y: start.Y + direction.Y*distance, Z: start.Z + direction.Z*distance}
		fraction, isHit := e.FirstObstacleContact(start, end)
		return distance * fraction, isHit, nil
	}
	nearest := distance
	isHit := false
	if e.terrain != nil || e.scenery != nil {
		nearest, isHit = e.staticContact(start, direction, distance, volume)
		if isHit && nearest == 0 {
			return 0, true, nil
		}
	}
	for _, obstacle := range e.obstacles {
		if obstacle.IsNavigationOnly || isStaticOnly && !obstacle.IsStaticProjectileBlocker || obstacle.isDisabled != nil && obstacle.isDisabled.Load() {
			continue
		}
		contact, err := sim.ResolveProjectileVolumeCollision(sim.ProjectileBoxCollisionInput{
			ProjectilePosition:  sim.Position(obstacle.projectileLocal(subtract(start, obstacle.Position))),
			ProjectileDirection: sim.Position(obstacle.projectileLocal(direction)),
			TargetMinimum:       sim.Position(obstacle.Minimum), TargetMaximum: sim.Position(obstacle.Maximum),
			MaximumDistance: nearest,
		}, volume)
		if err != nil {
			return 0, false, fmt.Errorf("projectileObstacle[%d]: %w", obstacle.MarkerID, err)
		}
		if contact.IsDirectHit {
			nearest, isHit = contact.TravelDistance, true
			if nearest == 0 {
				break
			}
		}
	}
	return nearest, isHit, nil
}
