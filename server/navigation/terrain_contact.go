package navigation

import (
	"math"

	"github.com/darkspinnet/darkspin/server/sim"
)

type terrainSweep struct {
	start, direction Vec3
	minimum, maximum Vec3
	axes             [3]Vec3
	extent           Vec3
	radius           float32
	nearest          float32
	isHit            bool
	isSolid          bool
}

func (e *Mesh) staticContact(start, direction Vec3, limit float32, volume sim.ProjectileVolume) (float32, bool) {
	length := float32(math.Sqrt(float64(dot(direction, direction))))
	if !isFinitePositive(length) || !isFinitePositive(limit) {
		return limit, false
	}
	direction = scale(direction, 1/length)
	sweep := terrainSweep{start: start, direction: direction, nearest: limit}
	padding := volume.Radius
	switch volume.Kind {
	case sim.ProjectileVolumeSphere:
		sweep.radius = volume.Radius
	case sim.ProjectileVolumeBox:
		lateral := Vec3{X: -direction.Y, Y: direction.X}
		width := float32(math.Hypot(float64(direction.X), float64(direction.Y)))
		if width > 0 {
			lateral = scale(lateral, 1/width)
		} else {
			lateral = Vec3{X: 1}
		}
		sweep.axes = [3]Vec3{lateral, direction, cross(direction, lateral)}
		sweep.extent = Vec3(volume.HalfExtent)
		padding = float32(math.Sqrt(float64(dot(sweep.extent, sweep.extent))))
	default:
		return limit, false
	}
	sweep.setBounds(padding)
	if e.terrain != nil {
		sweep.visit(e.terrain)
	}
	if e.scenery != nil {
		sweep.isSolid = true
		sweep.visit(e.scenery)
	}
	return sweep.nearest, sweep.isHit
}

func (e *terrainSweep) setBounds(padding float32) {
	end := add(e.start, scale(e.direction, e.nearest))
	pad := Vec3{padding, padding, padding}
	e.minimum = subtract(lowerCorner(e.start, end), pad)
	e.maximum = add(upperCorner(e.start, end), pad)
}

// IsSightClear follows build 103 9E4C10. The sight box keeps the actor's
// orientation. An initial overlap returns clear before the forward sweep.
func (e *Mesh) IsSightClear(start, end, facing, extent Vec3) bool {
	if e == nil || e.terrain == nil && e.scenery == nil {
		return true
	}
	length := distance(start, end)
	if !isFinitePositive(length) {
		return true
	}
	forward := Vec3{X: facing.X, Y: facing.Y}
	width := float32(math.Hypot(float64(forward.X), float64(forward.Y)))
	if width > 0 {
		forward = scale(forward, 1/width)
	} else {
		forward = Vec3{Y: 1}
	}
	sweep := terrainSweep{
		start: start, direction: scale(subtract(end, start), 1/length),
		nearest: length, extent: extent, isSolid: true,
		axes: [3]Vec3{{X: forward.Y, Y: -forward.X}, forward, {Z: 1}},
	}
	sweep.setBounds(float32(math.Sqrt(float64(dot(extent, extent)))))
	if e.terrain != nil {
		sweep.visit(e.terrain)
	}
	if e.scenery != nil {
		sweep.visit(e.scenery)
	}
	return !sweep.isHit || sweep.nearest == 0
}

func (e *terrainSweep) overlaps(low, high Vec3) bool {
	return high.X >= e.minimum.X && high.Y >= e.minimum.Y && high.Z >= e.minimum.Z &&
		low.X <= e.maximum.X && low.Y <= e.maximum.Y && low.Z <= e.maximum.Z
}

func (e *terrainSweep) visit(node *terrainNode) {
	if e.nearest == 0 || !e.overlaps(node.minimum, node.maximum) {
		return
	}
	if node.left != nil {
		e.visit(node.left)
		e.visit(node.right)
		return
	}
	for _, hull := range node.hulls {
		if e.overlaps(hull.minimum, hull.maximum) {
			e.sweepHull(hull)
			if e.nearest == 0 {
				return
			}
		}
	}
	for _, t := range node.triangles {
		height := dot(subtract(e.start, t.points[0]), t.normal)
		radius := e.support(t.normal)
		// Some server launches originate at foot height. A shot already
		// straddling the floor must not hit each seam between floor triangles.
		if !e.isSolid && t.normal.Z*t.normal.Z > 0.5 && terrainAbs(height) <= radius {
			continue
		}
		if e.radius > 0 {
			e.sphere(t, height)
		} else {
			e.box(t)
		}
	}
}

func terrainAbs(x float32) float32 {
	return float32(math.Abs(float64(x)))
}

func (e *terrainSweep) support(axis Vec3) float32 {
	if e.radius > 0 {
		return e.radius
	}
	return e.extent.X*terrainAbs(dot(axis, e.axes[0])) +
		e.extent.Y*terrainAbs(dot(axis, e.axes[1])) + e.extent.Z*terrainAbs(dot(axis, e.axes[2]))
}

// A translating box and triangle can separate along either face normal
// or the cross product of a box axis with a triangle edge.
func (e *terrainSweep) box(t terrainTriangle) {
	var axes [13]Vec3
	axes[0] = t.normal
	copy(axes[1:4], e.axes[:])
	for i, p := range t.points {
		edge := subtract(t.points[(i+1)%3], p)
		for j, axis := range e.axes {
			axes[4+i*3+j] = cross(edge, axis)
		}
	}
	a, b, c := subtract(t.points[0], e.start), subtract(t.points[1], e.start), subtract(t.points[2], e.start)
	entry, exit := float32(0), e.nearest
	for _, axis := range axes {
		if dot(axis, axis) < 1e-12 {
			continue
		}
		x, y, z := dot(a, axis), dot(b, axis), dot(c, axis)
		radius := e.support(axis)
		low, high := min(x, y, z)-radius, max(x, y, z)+radius
		speed := dot(e.direction, axis)
		if speed == 0 {
			if low > 0 || high < 0 {
				return
			}
			continue
		}
		first, last := low/speed, high/speed
		entry = max(entry, min(first, last))
		exit = min(exit, max(first, last))
		if entry > exit {
			return
		}
	}
	if entry > 0 || e.isSolid {
		e.nearest, e.isHit = entry, true
	}
}

func (e *terrainSweep) sphere(t terrainTriangle, height float32) {
	normal := t.normal
	if height < 0 {
		normal = scale(normal, -1)
		height = -height
	}
	speed := -dot(normal, e.direction)
	if height > e.radius {
		if speed <= 0 {
			return
		}
		at := (height - e.radius) / speed
		if at > e.nearest {
			return
		}
		center := add(e.start, scale(e.direction, at))
		if t.containsProjection(center) {
			e.nearest, e.isHit = at, true
			return
		}
	} else if t.containsProjection(e.start) {
		if e.isSolid {
			e.nearest, e.isHit = 0, true
		}
		return
	}

	// The remaining boundary consists of edge cylinders and vertex caps.
	nearest := e.nearest
	isHit := false
	for i, p := range t.points {
		offset := subtract(e.start, p)
		edge := subtract(t.points[(i+1)%3], p)
		lengthSquared := dot(edge, edge)
		along := dot(offset, edge) / lengthSquared
		closest := scale(edge, min(float32(1), max(float32(0), along)))
		if squaredDistance(offset, closest) <= e.radius*e.radius {
			if e.isSolid {
				e.nearest, e.isHit = 0, true
			}
			return
		}
		at := sphereEntry(offset, e.direction, e.radius)
		if at > 0 && at <= nearest {
			nearest, isHit = at, true
		}
		rate := dot(e.direction, edge) / lengthSquared
		at = sphereEntry(subtract(offset, scale(edge, along)), subtract(e.direction, scale(edge, rate)), e.radius)
		if at > 0 && at <= nearest && along+rate*at >= 0 && along+rate*at <= 1 {
			nearest, isHit = at, true
		}
	}
	if isHit {
		e.nearest, e.isHit = nearest, true
	}
}

func (e terrainTriangle) containsProjection(point Vec3) bool {
	for i, p := range e.points {
		if dot(cross(subtract(e.points[(i+1)%3], p), subtract(point, p)), e.normal) < 0 {
			return false
		}
	}
	return true
}

func sphereEntry(offset, velocity Vec3, radius float32) float32 {
	a := float64(dot(velocity, velocity))
	b := float64(dot(offset, velocity))
	c := float64(dot(offset, offset)) - float64(radius)*float64(radius)
	if a <= 0 || b >= 0 || c <= 0 {
		return -1
	}
	discriminant := b*b - a*c
	if discriminant < 0 {
		return -1
	}
	return float32(c / (-b + math.Sqrt(discriminant)))
}
