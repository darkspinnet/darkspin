package navigation

import (
	"container/heap"
	"errors"
	"fmt"
	"math"
)

type ProjectionOptions struct {
	PlanLayer              uint8
	MaxDistance            float32
	ComponentID            uint32
	IsComponentConstrained bool
	// IsPlanar measures click displacement in XY while recovering surface Z.
	// The input height remains a tie-breaker for overlapping walkable surfaces.
	IsPlanar bool
}

type Projection struct {
	Position    Vec3
	PolygonID   uint32
	ComponentID uint32
	Distance    float32
}

var ErrProjectionObstructed = errors.New("navigation projection obstructed")
var ErrProjectionUnavailable = errors.New("navigation projection unavailable")

type PathOptions struct {
	ProjectionOptions
	MaxVisitedPolygon        int
	MaxObstacleEdges         int // Zero selects defaultObstacleEdgeLimit.
	IsTraversalAllowed       bool
	IsPlayerTraversalAllowed bool
	IsDetourDisabled         bool // Fail at once when an obstacle blocks the terrain route.
}

type Path struct {
	Start      Projection
	Goal       Projection
	Corridor   []uint32
	Points     []Vec3
	Traversals []Traversal
}

func (m *Mesh) Project(point Vec3, options ProjectionOptions) (Projection, error) {
	if m == nil || !isFinite(point) || !isFiniteScalar(options.MaxDistance) ||
		options.MaxDistance < 0 || int(options.PlanLayer) >= len(m.layers) {
		return Projection{}, errors.New("navigation projection invalid")
	}
	selected := m.layers[options.PlanLayer]
	polygonIndexes := selected.spatial.candidatePolygonIndexes(
		point, options.MaxDistance, len(selected.polygons),
	)
	return m.projectCandidates(point, options, polygonIndexes)
}

func (m *Mesh) projectCandidates(point Vec3, options ProjectionOptions, polygonIndexes []int) (Projection, error) {
	selected := m.layers[options.PlanLayer]
	projection, err := projectPolygonIndexes(selected, point, options, polygonIndexes)
	if err != nil {
		return Projection{}, fmt.Errorf("projectPolygon: %w", err)
	}
	obstacle := m.firstObstruction(projection.Position, options.PlanLayer)
	if obstacle != nil {
		obstructedPosition := projection.Position
		projection, err = m.projectObstacleBoundary(point, projection, options)
		if err != nil {
			return Projection{}, fmt.Errorf("projectBoundary: %w", &ProjectionObstructionError{
				cause: err, MarkerID: obstacle.MarkerID,
				PlanLayer: options.PlanLayer, LayerRadius: selected.info.Radius,
				Height: selected.info.Height, InputPosition: point, ProjectedPosition: obstructedPosition,
				ObstaclePosition: obstacle.Position, ObstacleMinimum: obstacle.Minimum,
				ObstacleMaximum: obstacle.Maximum, ObstacleYaw: obstacle.Yaw,
			})
		}
	}
	return projection, nil
}

// ProjectionObstructionError preserves the rejection and sentinel chain while
// exposing the first selected-layout proxy and layer that blocked projection.
type ProjectionObstructionError struct {
	cause             error
	MarkerID          uint32
	PlanLayer         uint8
	LayerRadius       float32
	Height            float32
	InputPosition     Vec3
	ProjectedPosition Vec3
	ObstaclePosition  Vec3
	ObstacleMinimum   Vec3
	ObstacleMaximum   Vec3
	ObstacleYaw       float32
}

func (e *ProjectionObstructionError) Error() string {
	return fmt.Sprintf(
		"%v marker=%#x layer=%d layer_radius=%.6g height=%.6g input=(%.6g,%.6g,%.6g) projected=(%.6g,%.6g,%.6g) obstacle=(%.6g,%.6g,%.6g) minimum=(%.6g,%.6g,%.6g) maximum=(%.6g,%.6g,%.6g) yaw=%.6g",
		e.cause, e.MarkerID, e.PlanLayer, e.LayerRadius, e.Height,
		e.InputPosition.X, e.InputPosition.Y, e.InputPosition.Z,
		e.ProjectedPosition.X, e.ProjectedPosition.Y, e.ProjectedPosition.Z,
		e.ObstaclePosition.X, e.ObstaclePosition.Y, e.ObstaclePosition.Z,
		e.ObstacleMinimum.X, e.ObstacleMinimum.Y, e.ObstacleMinimum.Z,
		e.ObstacleMaximum.X, e.ObstacleMaximum.Y, e.ObstacleMaximum.Z, e.ObstacleYaw,
	)
}

func (e *ProjectionObstructionError) Unwrap() error {
	return e.cause
}

func projectPolygonIndexes(
	selected layer, point Vec3, options ProjectionOptions, polygonIndexes []int,
) (Projection, error) {
	maximumSquared := options.MaxDistance * options.MaxDistance
	bestSquared := float32(math.Inf(1))
	bestHeight := float32(math.Inf(1))
	best := Projection{}
	for _, polygonIndex := range polygonIndexes {
		polygon := selected.polygons[polygonIndex]
		if options.IsComponentConstrained && polygon.ComponentID != options.ComponentID {
			continue
		}
		centerDelta := subtract(point, polygon.Center)
		if options.IsPlanar {
			centerDelta.Z = 0
		}
		if dot(centerDelta, centerDelta) >
			(polygon.Radius+options.MaxDistance)*(polygon.Radius+options.MaxDistance) {
			continue
		}
		candidate := closestPointOnPolygon(point, polygon)
		if options.IsPlanar {
			var isCandidateFound bool
			candidate, isCandidateFound = closestPlanarPointOnPolygon(point, polygon)
			if !isCandidateFound {
				continue
			}
		}
		candidateDelta := subtract(point, candidate)
		candidateHeight := float32(math.Abs(float64(candidateDelta.Z)))
		if options.IsPlanar {
			candidateDelta.Z = 0
		}
		candidateSquared := dot(candidateDelta, candidateDelta)
		if candidateSquared > maximumSquared {
			continue
		}
		if candidateSquared > bestSquared || candidateSquared == bestSquared &&
			(options.IsPlanar && candidateHeight > bestHeight ||
				(!options.IsPlanar || candidateHeight == bestHeight) && polygon.Offset >= best.PolygonID) {
			continue
		}
		bestSquared = candidateSquared
		bestHeight = candidateHeight
		best = Projection{
			Position: candidate, PolygonID: polygon.Offset, ComponentID: polygon.ComponentID,
			Distance: float32(math.Sqrt(float64(candidateSquared))),
		}
	}
	if math.IsInf(float64(bestSquared), 1) {
		return Projection{}, ErrProjectionUnavailable
	}
	return best, nil
}

func (m *Mesh) IsReachable(start Projection, goal Projection, planLayer uint8) bool {
	if m == nil || int(planLayer) >= len(m.layers) || start.ComponentID == 0 ||
		goal.ComponentID == 0 || start.ComponentID != goal.ComponentID {
		return false
	}
	selected := m.layers[planLayer]
	_, isStartFound := selected.polygonIndexesByOffset[start.PolygonID]
	_, isGoalFound := selected.polygonIndexesByOffset[goal.PolygonID]
	return isStartFound && isGoalFound
}

func (m *Mesh) terrainPath(start Vec3, goal Vec3, options PathOptions) (Path, error) {
	if options.MaxVisitedPolygon <= 0 {
		return Path{}, errors.New("navigation path limit invalid")
	}
	startProjection, err := m.Project(start, options.ProjectionOptions)
	if err != nil {
		return Path{}, fmt.Errorf("pathStart: %w", err)
	}
	goalOptions := options.ProjectionOptions
	goalOptions.ComponentID = startProjection.ComponentID
	goalOptions.IsComponentConstrained = true
	goalProjection, err := m.Project(goal, goalOptions)
	if err != nil {
		return Path{}, fmt.Errorf("pathGoal: %w", err)
	}
	selected := m.layers[options.PlanLayer]
	startIndex := selected.polygonIndexesByOffset[startProjection.PolygonID]
	goalIndex := selected.polygonIndexesByOffset[goalProjection.PolygonID]
	previous, err := shortestCorridor(selected, startIndex, goalIndex, startProjection.Position, goalProjection.Position, options.MaxVisitedPolygon)
	if err != nil {
		return Path{}, fmt.Errorf("pathCorridor: %w", err)
	}
	corridorIndex := []int{goalIndex}
	for corridorIndex[len(corridorIndex)-1] != startIndex {
		corridorIndex = append(corridorIndex, previous[corridorIndex[len(corridorIndex)-1]])
	}
	reverse(corridorIndex)
	corridor := make([]uint32, 0, len(corridorIndex))
	points := make([]Vec3, 0, len(corridorIndex)+1)
	portals := make([]pathPortal, 0, len(corridorIndex)-1)
	points = append(points, startProjection.Position)
	for index := 0; index+1 < len(corridorIndex); index++ {
		current := selected.polygons[corridorIndex[index]]
		nextOffset := selected.polygons[corridorIndex[index+1]].Offset
		for edgeIndex := range current.Edges {
			edge := current.Edges[edgeIndex]
			if edge.NeighborOffset != nextOffset {
				continue
			}
			nextVertex := current.Edges[(edgeIndex+1)%len(current.Edges)].Vertex
			portal := pathPortal{start: edge.Vertex, end: nextVertex}
			if portalTurn(portal.start, portal.end, current.Center) > 0 {
				portal.start, portal.end = portal.end, portal.start
			}
			portals = append(portals, portal)
			points = append(points, scale(add(edge.Vertex, nextVertex), 0.5))
			break
		}
	}
	points = append(points, goalProjection.Position)
	points = straightenPath(points, portals)
	for _, polygonIndex := range corridorIndex {
		corridor = append(corridor, selected.polygons[polygonIndex].Offset)
	}
	return Path{
		Start: startProjection, Goal: goalProjection, Corridor: corridor, Points: points,
	}, nil
}

type pathNode struct {
	index int
	cost  uint64
}

type pathQueue []pathNode

func (q pathQueue) Len() int {
	return len(q)
}

func (q pathQueue) Less(i int, j int) bool {
	if q[i].cost == q[j].cost {
		return q[i].index < q[j].index
	}
	return q[i].cost < q[j].cost
}

func (q pathQueue) Swap(i int, j int) {
	q[i], q[j] = q[j], q[i]
}

func (q *pathQueue) Push(entry any) {
	*q = append(*q, entry.(pathNode))
}

func (q *pathQueue) Pop() any {
	previous := *q
	last := previous[len(previous)-1]
	*q = previous[:len(previous)-1]
	return last
}

func shortestCorridor(selected layer, startIndex int, goalIndex int, start, goal Vec3, maximumVisited int) ([]int, error) {
	distanceByIndex := make([]uint64, len(selected.polygons))
	previousByIndex := make([]int, len(selected.polygons))
	for index := range distanceByIndex {
		distanceByIndex[index] = math.MaxUint64
		previousByIndex[index] = -1
	}
	distanceByIndex[startIndex] = 0
	queue := &pathQueue{{index: startIndex}}
	heap.Init(queue)
	visited := 0
	for queue.Len() > 0 && visited < maximumVisited {
		entry := heap.Pop(queue).(pathNode)
		if entry.cost != distanceByIndex[entry.index] {
			continue
		}
		visited++
		if entry.index == goalIndex {
			return previousByIndex, nil
		}
		for _, edge := range selected.polygons[entry.index].Edges {
			if edge.NeighborOffset == 0 {
				continue
			}
			neighborIndex := selected.polygonIndexesByOffset[edge.NeighborOffset]
			cost := uint64(edge.TraversalCost)
			if selected.buildScale > 0 && (entry.index == startIndex || neighborIndex == goalIndex) {
				// Build 103 A50160 recalculates endpoint edges without changing interior costs.
				from, to := selected.polygons[entry.index], selected.polygons[neighborIndex]
				if entry.index == startIndex {
					from.Center = start
				}
				if neighborIndex == goalIndex {
					to.Center = goal
				}
				penalty := ((from.Meta1 >> 20) & 15) + ((to.Meta1 >> 20) & 15)
				distance := math.Sqrt(float64(squaredDistance(from.Center, to.Center)))
				cost = uint64(500*distance*float64(penalty)/float64(selected.buildScale) + 1)
			}
			candidate := entry.cost + cost
			if candidate >= distanceByIndex[neighborIndex] {
				continue
			}
			distanceByIndex[neighborIndex] = candidate
			previousByIndex[neighborIndex] = entry.index
			heap.Push(queue, pathNode{index: neighborIndex, cost: candidate})
		}
	}
	return nil, errors.New("navigation path unavailable")
}

func reverse(index []int) {
	for left, right := 0, len(index)-1; left < right; left, right = left+1, right-1 {
		index[left], index[right] = index[right], index[left]
	}
}
