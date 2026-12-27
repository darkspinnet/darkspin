package navigation

import "math"

type pathPortal struct {
	start Vec3
	end   Vec3
}

// Build 103 0xa50ce0 narrows the visible corridor between portal endpoints.
// Keep one crossing per polygon so slopes retain their authored heights.
func straightenPath(points []Vec3, portals []pathPortal) []Vec3 {
	if len(points) < 3 || len(portals) != len(points)-2 {
		return points
	}
	goal := points[len(points)-1]
	path := make([]Vec3, 1, len(points))
	path[0] = points[0]
	for first := 0; first < len(portals); {
		origin := path[len(path)-1]
		corner, count := nextPortalCorner(origin, goal, portals[first:])
		crossed := portals[first : first+count]
		if !isCorridorSegment(origin, corner, crossed) {
			// Collinear or degenerate edges can make a corner ambiguous.
			return midpointPath(points, portals)
		}
		for _, portal := range crossed {
			point, isFound := pathPortalCrossing(origin, corner, portal)
			if !isFound {
				return midpointPath(points, portals)
			}
			path = append(path, point)
		}
		first += count
		if first == len(portals) {
			break
		}
		path = append(path, corner)
		first++
	}
	return append(path, goal)
}

func portalTurn(origin, a, b Vec3) float64 {
	return (float64(a.X)-float64(origin.X))*(float64(b.Y)-float64(origin.Y)) -
		(float64(a.Y)-float64(origin.Y))*(float64(b.X)-float64(origin.X))
}

// The returned count excludes the portal containing the turn itself.
func nextPortalCorner(origin, goal Vec3, portals []pathPortal) (Vec3, int) {
	left, right := origin, origin
	leftIndex, rightIndex := 0, 0
	for index := 0; index <= len(portals); index++ {
		nextLeft, nextRight := goal, goal
		if index < len(portals) {
			portal := portals[index]
			width := planarDistance(portal.start, portal.end)
			if width <= bfxTurnEpsilon {
				return portal.start, index
			}
			inset := scale(subtract(portal.end, portal.start), min(float32(0.25), 0.1/width))
			nextLeft, nextRight = add(portal.start, inset), subtract(portal.end, inset)
		}
		if portalTurn(origin, right, nextRight) >= 0 {
			if left != origin && portalTurn(origin, left, nextRight) > 0 {
				return left, leftIndex
			}
			right, rightIndex = nextRight, index
		}
		if portalTurn(origin, left, nextLeft) <= 0 {
			if right != origin && portalTurn(origin, right, nextLeft) < 0 {
				return right, rightIndex
			}
			left, leftIndex = nextLeft, index
		}
	}
	return goal, len(portals)
}

func midpointPath(points []Vec3, portals []pathPortal) []Vec3 {
	results := make([]Vec3, 0, len(points))
	results = append(results, points[0])
	for anchor := 0; anchor+1 < len(points); {
		next := anchor + 1
		for candidate := len(points) - 1; candidate > next; candidate-- {
			if isCorridorSegment(points[anchor], points[candidate], portals[anchor:candidate-1]) {
				next = candidate
				break
			}
		}
		for _, portal := range portals[anchor : next-1] {
			crossing, isCrossed := pathPortalCrossing(points[anchor], points[next], portal)
			if isCrossed {
				results = append(results, crossing)
			}
		}
		results = append(results, points[next])
		anchor = next
	}
	return results
}

func isCorridorSegment(start Vec3, end Vec3, portals []pathPortal) bool {
	previousDistance := float32(0)
	for _, portal := range portals {
		crossing, isCrossed := pathPortalCrossing(start, end, portal)
		if !isCrossed {
			return false
		}
		deltaX, deltaY := crossing.X-start.X, crossing.Y-start.Y
		distanceSquared := deltaX*deltaX + deltaY*deltaY
		if distanceSquared+bfxTurnEpsilon < previousDistance {
			return false
		}
		previousDistance = distanceSquared
	}
	return true
}

func pathPortalCrossing(start Vec3, end Vec3, portal pathPortal) (Vec3, bool) {
	deltaX, deltaY := float64(end.X-start.X), float64(end.Y-start.Y)
	edgeX, edgeY := float64(portal.end.X-portal.start.X), float64(portal.end.Y-portal.start.Y)
	offsetX, offsetY := float64(portal.start.X-start.X), float64(portal.start.Y-start.Y)
	denominator := deltaX*edgeY - deltaY*edgeX
	if math.Abs(denominator) <= float64(bfxTurnEpsilon) {
		// Collinear/degenerate portals keep their existing midpoint route.
		return Vec3{}, false
	}
	segmentPortion := (offsetX*edgeY - offsetY*edgeX) / denominator
	edgePortion := (offsetX*deltaY - offsetY*deltaX) / denominator
	const tolerance = 0.000001
	if segmentPortion < -tolerance || segmentPortion > 1+tolerance ||
		edgePortion < -tolerance || edgePortion > 1+tolerance {
		return Vec3{}, false
	}
	return add(portal.start, scale(subtract(portal.end, portal.start), float32(max(0, min(1, edgePortion))))), true
}
