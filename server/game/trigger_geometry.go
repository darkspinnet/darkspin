package game

import (
	"math"
	"slices"
)

// A1C3F0 adds the offset in world space and passes half box dimensions and
// the marker orientation to physics. Spawn trigger occupancy uses centers;
// route contact supplies the moving actor's footprint separately.
func campaignTriggerContains(trigger CampaignDirectorTrigger, position Vec3) bool {
	return campaignVolumeContains(trigger.SpawnTrigger.TriggerVolume, trigger.Position, trigger.Rotation, position)
}

func campaignVolumeContains(volume *CampaignTriggerVolumeDefinition, center Vec3, rotation Vec3, position Vec3) bool {
	local := campaignVolumeLocalPosition(volume, center, rotation, position)
	if volume.Shape == uint32(TriggerSphere) {
		return campaignDistanceSquared(local, Vec3{}) <= volume.SphereRadius*volume.SphereRadius
	}
	if volume.Shape == uint32(TriggerBox) {
		return math.Abs(float64(local.X)) <= float64(volume.BoxDimensions.X)/2 &&
			math.Abs(float64(local.Y)) <= float64(volume.BoxDimensions.Y)/2 &&
			math.Abs(float64(local.Z)) <= float64(volume.BoxDimensions.Z)/2
	}
	// No campaign spawn trigger in the audited corpus uses a capsule.
	return false
}

func campaignVolumeLocalPosition(volume *CampaignTriggerVolumeDefinition, center Vec3, rotation Vec3, position Vec3) Vec3 {
	local := Vec3{
		X: position.X - center.X - volume.Offset.X,
		Y: position.Y - center.Y - volume.Offset.Y,
		Z: position.Z - center.Z - volume.Offset.Z,
	}
	if volume.Shape == uint32(TriggerSphere) {
		return local
	}
	// Inverse of the authored degree Euler rotation (Rz * Ry * Rx).
	sx, cx := math.Sincos(float64(rotation.X) * math.Pi / 180)
	sy, cy := math.Sincos(float64(rotation.Y) * math.Pi / 180)
	sz, cz := math.Sincos(float64(rotation.Z) * math.Pi / 180)
	x := float64(local.X)*cz + float64(local.Y)*sz
	y := -float64(local.X)*sz + float64(local.Y)*cz
	z := float64(local.Z)
	x, z = x*cy-z*sy, x*sy+z*cy
	y, z = y*cx+z*sx, -y*sx+z*cx
	return Vec3{X: float32(x), Y: float32(y), Z: float32(z)}
}

// CrossesTrigger uses the authored box/sphere and offset from the teleporter
// component, matching native A1C3F0 rather than its legacy scalar-radius import.
func (e CampaignTeleportRoute) CrossesTrigger(previous Vec3, current Vec3, footprints ...float32) bool {
	if e.TriggerVolume == nil || !isFiniteCampaignPosition(previous) || !isFiniteCampaignPosition(current) {
		return false
	}
	return campaignVolumeCrossed(e.TriggerVolume, e.Source, e.Rotation, previous, current, footprints...)
}

func campaignVolumeCrossed(volume *CampaignTriggerVolumeDefinition, center Vec3, rotation Vec3, previous Vec3, current Vec3, footprints ...float32) bool {
	start := campaignVolumeLocalPosition(volume, center, rotation, previous)
	end := campaignVolumeLocalPosition(volume, center, rotation, current)
	footprint := float32(0)
	if len(footprints) != 0 && footprints[0] > 0 && !math.IsInf(float64(footprints[0]), 0) {
		footprint = footprints[0]
	}
	if volume.Shape == uint32(TriggerSphere) {
		radius := volume.SphereRadius + footprint
		return campaignSegmentDistanceSquared(start, end, Vec3{}) <= radius*radius
	}
	if volume.Shape != uint32(TriggerBox) {
		return false
	}
	if footprint > 0 {
		return sweptSphereOverlapsBox(start, end, volume.BoxDimensions.Scale(0.5), footprint)
	}
	minimum, maximum := float32(0), float32(1)
	components := [][3]float32{
		{start.X, end.X, volume.BoxDimensions.X / 2},
		{start.Y, end.Y, volume.BoxDimensions.Y / 2},
		{start.Z, end.Z, volume.BoxDimensions.Z / 2},
	}
	for _, axis := range components {
		delta := axis[1] - axis[0]
		if delta == 0 {
			if axis[0] < -axis[2] || axis[0] > axis[2] {
				return false
			}
			continue
		}
		first, last := (-axis[2]-axis[0])/delta, (axis[2]-axis[0])/delta
		minimum = max(minimum, min(first, last))
		maximum = min(maximum, max(first, last))
		if minimum > maximum {
			return false
		}
	}
	return true
}

// Distance to a box is quadratic between crossings of its face planes.
// Minimize each piece so a spherical footprint does not fill the corners of
// an axis-expanded box.
func sweptSphereOverlapsBox(start, end, halfSize Vec3, radius float32) bool {
	starts := [...]float64{float64(start.X), float64(start.Y), float64(start.Z)}
	deltas := [...]float64{float64(end.X) - starts[0], float64(end.Y) - starts[1], float64(end.Z) - starts[2]}
	sizes := [...]float64{float64(halfSize.X), float64(halfSize.Y), float64(halfSize.Z)}
	var crossings [8]float64
	breaks := append(crossings[:0], 0, 1)
	for axis, delta := range deltas {
		if delta == 0 {
			continue
		}
		for _, face := range [...]float64{-sizes[axis], sizes[axis]} {
			fraction := (face - starts[axis]) / delta
			if fraction > 0 && fraction < 1 {
				breaks = append(breaks, fraction)
			}
		}
	}
	slices.Sort(breaks)
	for index := 1; index < len(breaks); index++ {
		lower, upper := breaks[index-1], breaks[index]
		midpoint := (lower + upper) * 0.5
		var offsets, speeds [3]float64
		var speedSquared, speedDotOffset float64
		for axis, startCoordinate := range starts {
			coordinate := startCoordinate + midpoint*deltas[axis]
			face := max(-sizes[axis], min(sizes[axis], coordinate))
			if coordinate == face {
				continue
			}
			offsets[axis], speeds[axis] = startCoordinate-face, deltas[axis]
			speedSquared += speeds[axis] * speeds[axis]
			speedDotOffset += speeds[axis] * offsets[axis]
		}
		fraction := lower
		if speedSquared > 0 {
			fraction = max(lower, min(upper, -speedDotOffset/speedSquared))
		}
		distanceSquared := float64(0)
		for axis, offset := range offsets {
			distance := offset + fraction*speeds[axis]
			distanceSquared += distance * distance
		}
		if distanceSquared <= float64(radius)*float64(radius) {
			return true
		}
	}
	return false
}
