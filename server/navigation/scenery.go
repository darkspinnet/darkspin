package navigation

import (
	"encoding/binary"
	"errors"
	"math"
	"sort"
)

type sceneryHull struct {
	minimum, maximum Vec3
	points           []Vec3
	indexes          []byte
}

// AttachScenery loads the world-space convex surfaces from the level cache.
func (e *Mesh) AttachScenery(data []byte) error {
	var hulls []sceneryHull
	for len(data) > 0 {
		if len(data) < 4 {
			return errors.New("truncated scenery header")
		}
		count := int(binary.LittleEndian.Uint16(data))
		faces := int(binary.LittleEndian.Uint16(data[2:]))
		data = data[4:]
		if count < 4 || count > 256 || faces < 4 || faces > 2*count-4 || len(data) < 12*count+3*faces {
			return errors.New("invalid scenery counts")
		}
		hull := sceneryHull{points: make([]Vec3, count)}
		for i := range hull.points {
			p := Vec3{
				X: math.Float32frombits(binary.LittleEndian.Uint32(data)),
				Y: math.Float32frombits(binary.LittleEndian.Uint32(data[4:])),
				Z: math.Float32frombits(binary.LittleEndian.Uint32(data[8:])),
			}
			if !isFinite(p) {
				return errors.New("nonfinite scenery point")
			}
			data = data[12:]
			hull.points[i] = p
			if i == 0 {
				hull.minimum, hull.maximum = p, p
			}
			hull.minimum = lowerCorner(hull.minimum, p)
			hull.maximum = upperCorner(hull.maximum, p)
		}
		hull.indexes = append([]byte(nil), data[:3*faces]...)
		data = data[3*faces:]
		for _, index := range hull.indexes {
			if int(index) >= count {
				return errors.New("invalid scenery index")
			}
		}
		hulls = append(hulls, hull)
	}
	if len(hulls) > 0 {
		e.scenery = newSceneryNode(hulls)
	}
	return nil
}

func lowerCorner(a, b Vec3) Vec3 { return Vec3{min(a.X, b.X), min(a.Y, b.Y), min(a.Z, b.Z)} }
func upperCorner(a, b Vec3) Vec3 { return Vec3{max(a.X, b.X), max(a.Y, b.Y), max(a.Z, b.Z)} }

func newSceneryNode(hulls []sceneryHull) *terrainNode {
	node := &terrainNode{minimum: hulls[0].minimum, maximum: hulls[0].maximum}
	for _, hull := range hulls[1:] {
		node.minimum = lowerCorner(node.minimum, hull.minimum)
		node.maximum = upperCorner(node.maximum, hull.maximum)
	}
	if len(hulls) <= 8 {
		node.hulls = hulls
		return node
	}
	axis := node.splitAxis()
	sort.Slice(hulls, func(i, j int) bool {
		a, b := hulls[i], hulls[j]
		return dot(add(a.minimum, a.maximum), axis) < dot(add(b.minimum, b.maximum), axis)
	})
	middle := len(hulls) / 2
	node.left = newSceneryNode(hulls[:middle])
	node.right = newSceneryNode(hulls[middle:])
	return node
}

// Build 103 A2E0E0 checks overlap before travel. CVHL faces wind outward,
// so a launch inside every face plane is inside the solid shape.
func (e *terrainSweep) sweepHull(hull sceneryHull) {
	isInside := true
	for i := 0; i < len(hull.indexes); i += 3 {
		ids := hull.indexes[i : i+3]
		a, b, c := hull.points[ids[0]], hull.points[ids[1]], hull.points[ids[2]]
		n := cross(subtract(b, a), subtract(c, a))
		length := float32(math.Sqrt(float64(dot(n, n))))
		if length == 0 {
			continue
		}
		t := terrainTriangle{points: [3]Vec3{a, b, c}, normal: scale(n, 1/length)}
		height := dot(subtract(e.start, a), t.normal)
		if height > 0 {
			isInside = false
		}
		radius := e.support(t.normal)
		if height < -radius {
			continue
		}
		if height > radius && height+dot(e.direction, t.normal)*e.nearest > radius {
			continue
		}
		if e.radius > 0 {
			e.sphere(t, height)
		} else {
			e.box(t)
		}
		if e.nearest == 0 {
			return
		}
	}
	if isInside {
		e.nearest, e.isHit = 0, true
	}
}
