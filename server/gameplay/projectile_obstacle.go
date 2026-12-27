package gameplay

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
	"github.com/darkspinnet/darkspin/server/sim"
)

// Build 103 sweeps the noun's other volume separately from the creature
// volume. Stop at scenery only if it precedes the selected impact.
func campaignWorldContact(member gameplayPeerSession, origin game.Vec3, endpoint sim.Position, volume sim.ProjectileVolume) (sim.Position, bool, error) {
	if member.binding.Mode != game.ModeChain {
		return endpoint, false, nil
	}
	return projectileWorldContact(member.zone.Navigation(), origin, endpoint, volume)
}

func projectileWorldContact(mesh *navigation.Mesh, origin game.Vec3, endpoint sim.Position, volume sim.ProjectileVolume) (sim.Position, bool, error) {
	delta := game.Vec3(endpoint).Sub(origin)
	distance := delta.Length()
	if distance <= 0 {
		return endpoint, false, nil
	}
	direction := delta.Scale(1 / distance)
	travel, isBlocked, err := mesh.FirstProjectileObstacleContact(
		navigation.Vec3(origin), navigation.Vec3(direction), distance, volume)
	if err != nil {
		return sim.Position{}, false, fmt.Errorf("worldSweep: %w", err)
	}
	if !isBlocked {
		return endpoint, false, nil
	}
	return sim.Position(origin.Add(direction.Scale(travel))), true, nil
}

func clipProjectileObstacles(mesh *navigation.Mesh, segments []sim.ProjectileMotionSegment, volume sim.ProjectileVolume) ([]sim.ProjectileMotionSegment, error) {
	if mesh == nil || volume.Kind == sim.ProjectileVolumeNone {
		return segments, nil
	}
	for index, segment := range segments {
		if segment.IsGroundCollisionIgnored {
			continue
		}
		distance, isHit, err := mesh.FirstProjectileObstacleContact(
			navigation.Vec3(segment.Position), navigation.Vec3(segment.Direction), segment.Distance, volume,
		)
		if err != nil {
			return nil, fmt.Errorf("obstacleSegment[%d]: %w", index, err)
		}
		if isHit {
			segments[index].Distance = distance
			segments[index].IsBlocked = true
			return segments[:index+1], nil
		}
	}
	return segments, nil
}

func predictProjectileObstacle(mesh *navigation.Mesh, start, direction sim.Position, distance float32, volume sim.ProjectileVolume) (*sim.Position, error) {
	if mesh == nil || volume.Kind != sim.ProjectileVolumeSphere {
		return nil, nil
	}
	travel, isHit, err := mesh.FirstStaticProjectileObstacleContact(
		navigation.Vec3(start), navigation.Vec3(direction), distance, volume,
	)
	if err != nil {
		return nil, fmt.Errorf("predictObstacle: %w", err)
	}
	if !isHit {
		return nil, nil
	}
	contact := sim.Position{X: start.X + direction.X*travel, Y: start.Y + direction.Y*travel, Z: start.Z + direction.Z*travel}
	return &contact, nil
}
