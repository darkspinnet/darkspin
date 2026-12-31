package navigation

import (
	"errors"
	"fmt"
	"math"
)

type ProbeResult struct {
	Position  Vec3
	Distance  float32
	IsBlocked bool
}

// Probe follows a straight ground ray through adjacent BFX polygons on one
// actor layer. The result is the terrain boundary or first enabled walking
// obstacle, without detours, nearest-goal snapping, or traversal jumps.
func (e *Mesh) Probe(start, direction Vec3, maximumDistance float32, planLayer uint8) (ProbeResult, error) {
	if e == nil || !isFinite(start) || !isFinite(direction) || !isFiniteScalar(maximumDistance) ||
		maximumDistance < 0 || int(planLayer) >= len(e.layers) {
		return ProbeResult{}, errors.New("navigation probe invalid")
	}
	length := math.Hypot(float64(direction.X), float64(direction.Y))
	if length == 0 || maximumDistance == 0 {
		return ProbeResult{Position: start}, nil
	}
	projection, err := e.ProjectTerrain(start, ProjectionOptions{PlanLayer: planLayer, MaxDistance: 0.01})
	if err != nil {
		return ProbeResult{}, fmt.Errorf("probeOrigin: %w", err)
	}
	start = projection.Position
	end := add(start, Vec3{
		X: float32(float64(direction.X) / length * float64(maximumDistance)),
		Y: float32(float64(direction.Y) / length * float64(maximumDistance)),
	})
	if !isFinite(end) {
		return ProbeResult{}, errors.New("navigation probe endpoint invalid")
	}
	selected := e.layers[planLayer]
	queue := []int{selected.polygonIndexesByOffset[projection.PolygonID]}
	visited := make(map[int]bool)
	bestPosition := start
	bestFraction := float64(0)
	const fractionTolerance = 1e-8
	for len(queue) != 0 {
		polygonIndex := queue[0]
		queue = queue[1:]
		if visited[polygonIndex] {
			continue
		}
		visited[polygonIndex] = true
		polygon := selected.polygons[polygonIndex]
		entry, exit, isInside := probePolygonInterval(start, end, polygon)
		if !isInside || entry > bestFraction+fractionTolerance {
			continue
		}
		from, isFromFound := closestPlanarPointOnPolygon(add(start, scale(subtract(end, start), float32(entry))), polygon)
		to, isToFound := closestPlanarPointOnPolygon(add(start, scale(subtract(end, start), float32(exit))), polygon)
		if !isFromFound || !isToFound {
			continue
		}
		isBlocked := false
		nearest := float32(1)
		for index := range e.obstacles {
			obstacle := &e.obstacles[index]
			if obstacle.isBeyond(from, to, selected.info.Radius) {
				continue
			}
			fraction, isHit := obstacle.segmentEntry(from, to, selected.info.Radius, selected.info.Height)
			if isHit && fraction < nearest {
				nearest = fraction
				isBlocked = true
			}
		}
		if isBlocked {
			hitFraction := entry + (exit-entry)*float64(nearest)
			if hitFraction >= bestFraction {
				bestFraction = hitFraction
				bestPosition = add(from, scale(subtract(to, from), nearest))
			}
			continue
		}
		if exit >= bestFraction {
			bestFraction, bestPosition = exit, to
		}
		if exit >= 1 {
			break
		}
		for edgeIndex, edge := range polygon.Edges {
			if edge.NeighborOffset == 0 {
				continue
			}
			nextIndex := selected.polygonIndexesByOffset[edge.NeighborOffset]
			if visited[nextIndex] {
				continue
			}
			next := polygon.Edges[(edgeIndex+1)%len(polygon.Edges)].Vertex
			crossing, isContact := pathPortalCrossing(start, end, pathPortal{start: edge.Vertex, end: next})
			if isContact && planarDistance(to, crossing) <= bfxPlanarEpsilon ||
				planarDistance(to, edge.Vertex) <= bfxPlanarEpsilon || planarDistance(to, next) <= bfxPlanarEpsilon {
				queue = append(queue, nextIndex)
			}
		}
	}
	return ProbeResult{Position: bestPosition, Distance: distance(start, bestPosition), IsBlocked: bestFraction < 1}, nil
}

func probePolygonInterval(start, end Vec3, polygon Polygon) (float64, float64, bool) {
	entry, exit := float64(0), float64(1)
	for index, edge := range polygon.Edges {
		next := polygon.Edges[(index+1)%len(polygon.Edges)].Vertex
		dx := float64(next.X) - float64(edge.Vertex.X)
		dy := float64(next.Y) - float64(edge.Vertex.Y)
		centerSide := dx*(float64(polygon.Center.Y)-float64(edge.Vertex.Y)) - dy*(float64(polygon.Center.X)-float64(edge.Vertex.X))
		if centerSide == 0 {
			continue
		}
		orientation := math.Copysign(1, centerSide)
		startSide := orientation * (dx*(float64(start.Y)-float64(edge.Vertex.Y)) - dy*(float64(start.X)-float64(edge.Vertex.X)))
		endSide := orientation * (dx*(float64(end.Y)-float64(edge.Vertex.Y)) - dy*(float64(end.X)-float64(edge.Vertex.X)))
		// A projected point may round to either side of the same float32 edge.
		tolerance := 1e-5 * math.Hypot(dx, dy)
		if math.Abs(startSide) <= tolerance {
			startSide = 0
		}
		if math.Abs(endSide) <= tolerance {
			endSide = 0
		}
		if startSide < 0 && endSide < 0 {
			return 0, 0, false
		}
		if startSide < 0 {
			entry = max(entry, startSide/(startSide-endSide))
		} else if endSide < 0 {
			exit = min(exit, startSide/(startSide-endSide))
		}
		if entry > exit {
			return 0, 0, false
		}
	}
	return entry, exit, true
}
