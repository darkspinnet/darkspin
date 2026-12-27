package navigation

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sort"
)

type terrainTriangle struct {
	points [3]Vec3
	normal Vec3
}

type terrainNode struct {
	minimum, maximum Vec3
	left, right      *terrainNode
	triangles        []terrainTriangle
	hulls            []sceneryHull
}

// AttachTerrain reads the vertex and index streams of build 103 NXS MESH v1.
// The cooked acceleration data that follows is specific to the client runtime.
func (e *Mesh) AttachTerrain(data []byte) error {
	if len(data) < 36 || string(data[:8]) != "NXS\x01MESH" || binary.LittleEndian.Uint32(data[8:]) != 1 {
		return errors.New("invalid terrain header")
	}
	flags := binary.LittleEndian.Uint32(data[12:])
	width := 2
	switch flags {
	case 10, 11:
		width = 1
	case 19:
	default:
		return fmt.Errorf("terrainFlags: %#x", flags)
	}
	vertexCount := int(binary.LittleEndian.Uint32(data[28:]))
	triangleCount := int(binary.LittleEndian.Uint32(data[32:]))
	if vertexCount <= 0 || vertexCount > (len(data)-36)/12 || triangleCount <= 0 || triangleCount > (len(data)-36-12*vertexCount)/(3*width) {
		return errors.New("invalid terrain counts")
	}
	points := make([]Vec3, vertexCount)
	offset := 36
	for i := range points {
		points[i] = Vec3{
			X: math.Float32frombits(binary.LittleEndian.Uint32(data[offset:])),
			Y: math.Float32frombits(binary.LittleEndian.Uint32(data[offset+4:])),
			Z: math.Float32frombits(binary.LittleEndian.Uint32(data[offset+8:])),
		}
		if !isFinite(points[i]) {
			return fmt.Errorf("terrainVertex[%d]: nonfinite", i)
		}
		offset += 12
	}
	triangles := make([]terrainTriangle, 0, triangleCount)
	for i := 0; i < triangleCount; i++ {
		var t terrainTriangle
		for j := range t.points {
			index := int(data[offset])
			if width == 2 {
				index = int(binary.LittleEndian.Uint16(data[offset:]))
			}
			if index >= vertexCount {
				return fmt.Errorf("terrainIndex[%d]: %d", i, index)
			}
			t.points[j] = points[index]
			offset += width
		}
		n := cross(subtract(t.points[1], t.points[0]), subtract(t.points[2], t.points[0]))
		length := float32(math.Sqrt(float64(dot(n, n))))
		if length <= 0 {
			continue
		}
		t.normal = scale(n, 1/length)
		triangles = append(triangles, t)
	}
	if len(triangles) == 0 {
		return errors.New("empty terrain")
	}
	e.terrain = newTerrainNode(triangles)
	return nil
}

func newTerrainNode(triangles []terrainTriangle) *terrainNode {
	low, high := triangles[0].points[0], triangles[0].points[0]
	for _, t := range triangles {
		for _, p := range t.points {
			low = lowerCorner(low, p)
			high = upperCorner(high, p)
		}
	}
	node := &terrainNode{minimum: low, maximum: high}
	if len(triangles) <= 8 {
		node.triangles = triangles
		return node
	}
	axis := node.splitAxis()
	sort.Slice(triangles, func(i, j int) bool {
		a, b := triangles[i].points, triangles[j].points
		return dot(add(a[0], add(a[1], a[2])), axis) < dot(add(b[0], add(b[1], b[2])), axis)
	})
	middle := len(triangles) / 2
	node.left = newTerrainNode(triangles[:middle])
	node.right = newTerrainNode(triangles[middle:])
	return node
}

func (e *terrainNode) splitAxis() Vec3 {
	span := subtract(e.maximum, e.minimum)
	if span.Z > max(span.X, span.Y) {
		return Vec3{Z: 1}
	}
	if span.Y > span.X {
		return Vec3{Y: 1}
	}
	return Vec3{X: 1}
}
