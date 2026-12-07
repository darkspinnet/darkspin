package sim

import (
	"errors"
	"fmt"
	"math"
)

type ProjectileVolumeKind uint8

const (
	ProjectileVolumeLegacyBox ProjectileVolumeKind = iota
	ProjectileVolumeBox
	ProjectileVolumeSphere
	ProjectileVolumeNone
)

type ProjectileVolume struct {
	Kind       ProjectileVolumeKind
	HalfExtent Position
	Radius     float32
}

func (e ProjectileVolume) validate() error {
	switch e.Kind {
	case ProjectileVolumeNone:
		return nil
	case ProjectileVolumeLegacyBox, ProjectileVolumeBox:
		if isFinitePosition(e.HalfExtent) && e.HalfExtent.X > 0 && e.HalfExtent.Y > 0 && e.HalfExtent.Z > 0 {
			return nil
		}
	case ProjectileVolumeSphere:
		if e.Radius > 0 && !math.IsInf(float64(e.Radius), 0) {
			return nil
		}
	}
	return errors.New("invalid projectile volume")
}

func ResolveProjectileVolumeCollision(req ProjectileBoxCollisionInput, volume ProjectileVolume) (ProjectileBoxCollision, error) {
	req.ProjectileHalfExtent = volume.HalfExtent
	switch volume.Kind {
	case ProjectileVolumeLegacyBox:
		collision, err := ResolveProjectileBoxCollision(req)
		if err != nil {
			return ProjectileBoxCollision{}, fmt.Errorf("legacyProjectileBox: %w", err)
		}
		return collision, nil
	case ProjectileVolumeBox:
		collision, err := ResolveProjectileOrientedBoxCollision(req)
		if err != nil {
			return ProjectileBoxCollision{}, fmt.Errorf("orientedProjectileBox: %w", err)
		}
		if collision.IsDirectHit {
			return collision, nil
		}
	case ProjectileVolumeSphere:
		collision, err := resolveProjectileSphereCollision(req, volume.Radius)
		if err != nil {
			return ProjectileBoxCollision{}, fmt.Errorf("projectileSphere: %w", err)
		}
		return collision, nil
	case ProjectileVolumeNone:
	default:
		return ProjectileBoxCollision{}, errors.New("unknown projectile volume")
	}
	direction, err := normalizePosition(req.ProjectileDirection)
	if err != nil {
		return ProjectileBoxCollision{}, fmt.Errorf("projectileMissDirection: %w", err)
	}
	return ProjectileBoxCollision{Position: addPosition(req.ProjectilePosition, scalePosition(direction, req.MaximumDistance)), TravelDistance: req.MaximumDistance}, nil
}

type sphereSweep struct {
	origin, direction Position
	minimum, maximum  Position
}

type sphereSweepSample struct {
	distance, slope float64
}

func resolveProjectileSphereCollision(req ProjectileBoxCollisionInput, radius float32) (ProjectileBoxCollision, error) {
	direction, err := normalizePosition(req.ProjectileDirection)
	if err != nil {
		return ProjectileBoxCollision{}, fmt.Errorf("sphereDirection: %w", err)
	}
	volume := ProjectileVolume{Kind: ProjectileVolumeSphere, Radius: radius}
	err = volume.validate()
	if err != nil {
		return ProjectileBoxCollision{}, fmt.Errorf("sphereVolume: %w", err)
	}
	if !isFinitePosition(req.ProjectilePosition) || !isFinitePosition(req.TargetPosition) ||
		!isFinitePosition(req.TargetMinimum) || !isFinitePosition(req.TargetMaximum) ||
		req.TargetMinimum.X > req.TargetMaximum.X || req.TargetMinimum.Y > req.TargetMaximum.Y || req.TargetMinimum.Z > req.TargetMaximum.Z ||
		req.MaximumDistance < 0 || math.IsNaN(float64(req.MaximumDistance)) || math.IsInf(float64(req.MaximumDistance), 0) {
		return ProjectileBoxCollision{}, errors.New("invalid projectile sphere query")
	}
	sweep := sphereSweep{
		origin: req.ProjectilePosition, direction: direction,
		minimum: addPosition(req.TargetPosition, req.TargetMinimum), maximum: addPosition(req.TargetPosition, req.TargetMaximum),
	}
	extent := Position{X: radius, Y: radius, Z: radius}
	entry, exit, isNear := rayBoxContactDistance(sweep.origin, direction,
		subtractPosition(sweep.minimum, extent), addPosition(sweep.maximum, extent))
	fallback := ProjectileBoxCollision{Position: addPosition(sweep.origin, scalePosition(direction, req.MaximumDistance)), TravelDistance: req.MaximumDistance}
	if !isNear || entry > req.MaximumDistance {
		return fallback, nil
	}
	// Squared distance to an AABB along a line is convex. Find its minimum
	// inside the broad-phase interval, then bracket the two surface crossings.
	left, right := float64(entry), float64(exit)
	for range 48 {
		middle := (left + right) / 2
		if sweep.sample(middle).slope < 0 {
			left = middle
		} else {
			right = middle
		}
	}
	closest := (left + right) / 2
	radiusSquared := float64(radius) * float64(radius)
	if sweep.sample(closest).distance > radiusSquared {
		return fallback, nil
	}
	contact := sweep.surface(float64(entry), closest, radiusSquared)
	if contact > req.MaximumDistance {
		return fallback, nil
	}
	leave := sweep.surface(float64(exit), closest, radiusSquared)
	return ProjectileBoxCollision{
		Position:       addPosition(sweep.origin, scalePosition(direction, contact)),
		ExitPosition:   addPosition(sweep.origin, scalePosition(direction, leave)),
		TravelDistance: contact, ExitTravelDistance: leave, IsDirectHit: true,
	}, nil
}

func (e sphereSweep) surface(outside, inside, radiusSquared float64) float32 {
	if e.sample(outside).distance <= radiusSquared {
		return float32(outside)
	}
	for range 48 {
		middle := (outside + inside) / 2
		if e.sample(middle).distance <= radiusSquared {
			inside = middle
		} else {
			outside = middle
		}
	}
	return float32(inside)
}

func (e sphereSweep) sample(travel float64) sphereSweepSample {
	var sample sphereSweepSample
	for _, axis := range [...][4]float32{
		{e.origin.X, e.direction.X, e.minimum.X, e.maximum.X},
		{e.origin.Y, e.direction.Y, e.minimum.Y, e.maximum.Y},
		{e.origin.Z, e.direction.Z, e.minimum.Z, e.maximum.Z},
	} {
		component := float64(axis[0]) + travel*float64(axis[1])
		delta := component - min(max(component, float64(axis[2])), float64(axis[3]))
		sample.distance += delta * delta
		sample.slope += delta * float64(axis[1])
	}
	return sample
}
