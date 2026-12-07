package navigation

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/sim"
)

// FirstProjectileObstacleContact sweeps the projectile against the existing
// marker boxes. A sphere keeps its shape when transformed into each box's frame.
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
	for _, obstacle := range e.obstacles {
		if obstacle.IsNavigationOnly || isStaticOnly && !obstacle.IsStaticProjectileBlocker || obstacle.isDisabled != nil && obstacle.isDisabled.Load() {
			continue
		}
		contact, err := sim.ResolveProjectileVolumeCollision(sim.ProjectileBoxCollisionInput{
			ProjectilePosition:  sim.Position(obstacle.local(start)),
			ProjectileDirection: sim.Position(obstacle.localDirection(direction)),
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
