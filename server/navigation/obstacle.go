package navigation

import (
	"container/heap"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync/atomic"
)

// Obstacle is a collision box in game coordinates. The
// selected layout owns these boxes; the cached terrain mesh remains immutable.
type Obstacle struct {
	HordeMarkerSet            string
	MarkerID                  uint32
	Position                  Vec3
	Minimum                   Vec3
	Maximum                   Vec3
	Yaw                       float32
	Rotation                  Vec3
	projectileAxes            *[3]Vec3
	IsInitiallyDisabled       bool
	IsStaticProjectileBlocker bool
	IsNavigationOnly          bool
	// Selected wall and horde fence proxies permit bounded projection to free faces.
	// Other obstacles retain strict rejection of an obstructed projection.
	IsBoundaryProjectionEnabled bool
	isDisabled                  *atomic.Bool
	yawCosine                   float32
	yawSine                     float32
	boundsCenter                Vec3    // XY center of the placed box.
	boundsRadius                float32 // XY circle around the box, zero until attached.
}

func (e *Mesh) WithObstacles(obstacles []Obstacle) (*Mesh, error) {
	if e == nil {
		return nil, errors.New("obstacle mesh unavailable")
	}
	for index, obstacle := range obstacles {
		if !isFinite(obstacle.Position) || !isFinite(obstacle.Minimum) ||
			!isFinite(obstacle.Maximum) || !isFiniteScalar(obstacle.Yaw) || !isFinite(obstacle.Rotation) ||
			obstacle.Minimum.X >= obstacle.Maximum.X ||
			obstacle.Minimum.Y >= obstacle.Maximum.Y ||
			obstacle.Minimum.Z >= obstacle.Maximum.Z {
			return nil, fmt.Errorf("obstacleBounds[%d]: invalid geometry", index)
		}
	}
	result := *e
	if result.topologyRevision == nil {
		result.topologyRevision = new(atomic.Uint64)
	}
	result.obstacles = append([]Obstacle(nil), obstacles...)
	for index := range result.obstacles {
		obstacle := &result.obstacles[index]
		angle := float64(obstacle.Yaw) * math.Pi / 180
		obstacle.yawCosine, obstacle.yawSine = float32(math.Cos(angle)), float32(math.Sin(angle))
		center := Vec3{X: (obstacle.Minimum.X + obstacle.Maximum.X) / 2, Y: (obstacle.Minimum.Y + obstacle.Maximum.Y) / 2}
		obstacle.boundsCenter = Vec3{
			X: obstacle.Position.X + obstacle.yawCosine*center.X - obstacle.yawSine*center.Y,
			Y: obstacle.Position.Y + obstacle.yawSine*center.X + obstacle.yawCosine*center.Y,
		}
		obstacle.boundsRadius = planarDistance(obstacle.Minimum, obstacle.Maximum)/2 + 0.05
		if obstacle.Rotation.X != 0 || obstacle.Rotation.Y != 0 {
			obstacle.projectileAxes = projectileBoxAxes(obstacle.Rotation)
		}
		obstacle.isDisabled = new(atomic.Bool)
		obstacle.isDisabled.Store(obstacle.IsInitiallyDisabled)
	}
	return &result, nil
}

// WithAdditionalObstacles preserves existing obstacle lifetime while attaching
// another feature's initially configured colliders to this zone's mesh.
func (e *Mesh) WithAdditionalObstacles(obstacles []Obstacle) (*Mesh, error) {
	result, err := e.WithObstacles(obstacles)
	if err != nil {
		return nil, fmt.Errorf("additionalBounds: %w", err)
	}
	result.obstacles = append(append([]Obstacle(nil), e.obstacles...), result.obstacles...)
	return result, nil
}

// SetObstacleEnabled changes a selected collider for every actor sharing this
// mesh. Horde barriers use it for both activation and encounter completion.
func (e *Mesh) SetObstacleEnabled(markerID uint32, isEnabled bool) {
	if e == nil || markerID == 0 {
		return
	}
	for _, obstacle := range e.obstacles {
		if obstacle.MarkerID == markerID && obstacle.isDisabled != nil &&
			obstacle.isDisabled.Swap(!isEnabled) != !isEnabled {
			e.topologyRevision.Add(1)
		}
	}
}

// DisableObstacle retires a placed collider without changing the shared terrain
// mesh. All actors using this layout observe the same collision lifetime.
func (e *Mesh) DisableObstacle(markerID uint32) {
	e.SetObstacleEnabled(markerID, false)
}

// IsSegmentClear rechecks a sampled segment of an already admitted terrain
// path against the current collision overlay. It is not a terrain/path query.
func (e *Mesh) IsSegmentClear(start, end Vec3, planLayer uint8) bool {
	if e == nil || !isFinite(start) || !isFinite(end) {
		return false
	}
	if int(planLayer) >= len(e.layers) {
		return false
	}
	layer := e.layers[planLayer]
	for index := range e.obstacles {
		obstacle := &e.obstacles[index]
		if obstacle.isBeyond(start, end, layer.info.Radius) {
			continue
		}
		if obstacle.intersects(start, end, layer.info.Radius, layer.info.Height) {
			return false
		}
	}
	return true
}

// isBeyond rejects a box whose surrounding circle lies outside the XY extent of
// a segment. Most boxes of a level are far away from any given route, and the
// exact test has to rotate both points first.
func (e *Obstacle) isBeyond(start, end Vec3, radius float32) bool {
	if e.boundsRadius == 0 {
		return false
	}
	// The exact test widens the box by the radius on both axes.
	reach := e.boundsRadius + radius*math.Sqrt2
	return max(start.X, end.X) < e.boundsCenter.X-reach || min(start.X, end.X) > e.boundsCenter.X+reach ||
		max(start.Y, end.Y) < e.boundsCenter.Y-reach || min(start.Y, end.Y) > e.boundsCenter.Y+reach
}

// FirstObstacleContact returns the earliest fraction of a projectile segment
// inside an enabled world blocker, without walking clearance.
func (e *Mesh) FirstObstacleContact(start, end Vec3) (float32, bool) {
	if e == nil || !isFinite(start) || !isFinite(end) {
		return 0, false
	}
	nearest := float32(1)
	for _, obstacle := range e.obstacles {
		if obstacle.IsNavigationOnly {
			continue
		}
		entry, isHit := obstacle.segmentEntry(start, end, 0, 0)
		if isHit && entry < nearest {
			nearest = entry
			if nearest == 0 {
				break
			}
		}
	}
	return nearest, nearest < 1
}

func (e Obstacle) local(point Vec3) Vec3 {
	return e.localDirection(subtract(point, e.Position))
}

func (e Obstacle) localDirection(direction Vec3) Vec3 {
	cosine, sine := e.yawCosine, e.yawSine
	if e.isDisabled == nil {
		// Unattached obstacle definitions have not cached their rotation.
		angle := float64(e.Yaw) * math.Pi / 180
		cosine, sine = float32(math.Cos(angle)), float32(math.Sin(angle))
	}
	return Vec3{X: cosine*direction.X + sine*direction.Y, Y: -sine*direction.X + cosine*direction.Y, Z: direction.Z}
}

func (e Obstacle) intersects(start Vec3, end Vec3, radius float32, height float32) bool {
	_, isHit := e.segmentEntry(start, end, radius, height)
	return isHit
}

func (e Obstacle) segmentEntry(start, end Vec3, radius, height float32) (float32, bool) {
	if e.isDisabled != nil && e.isDisabled.Load() {
		return 0, false
	}
	return e.localSegmentEntry(e.local(start), e.local(end), radius, height)
}

func (e Obstacle) localSegmentEntry(start, end Vec3, radius, height float32) (float32, bool) {
	minimums := [3]float32{e.Minimum.X - radius, e.Minimum.Y - radius, e.Minimum.Z - height}
	maximums := [3]float32{e.Maximum.X + radius, e.Maximum.Y + radius, e.Maximum.Z}
	starts := [3]float32{start.X, start.Y, start.Z}
	ends := [3]float32{end.X, end.Y, end.Z}
	entry, exit := float32(0), float32(1)
	for axis := range starts {
		delta := ends[axis] - starts[axis]
		if math.Abs(float64(delta)) < 0.000001 {
			if starts[axis] <= minimums[axis] || starts[axis] >= maximums[axis] {
				return 0, false
			}
			continue
		}
		first := (minimums[axis] - starts[axis]) / delta
		last := (maximums[axis] - starts[axis]) / delta
		if first > last {
			first, last = last, first
		}
		entry, exit = max(entry, first), min(exit, last)
		if entry >= exit {
			return 0, false
		}
	}
	return entry, true
}

func (e *Mesh) isObstructed(point Vec3, planLayer uint8) bool {
	return e.firstObstruction(point, planLayer) != nil
}

func (e *Mesh) firstObstruction(point Vec3, planLayer uint8) *Obstacle {
	info := e.layers[planLayer].info
	for index := range e.obstacles {
		obstacle := &e.obstacles[index]
		if obstacle.isBeyond(point, point, info.Radius) {
			continue
		}
		if obstacle.intersects(point, point, info.Radius, info.Height) {
			return obstacle
		}
	}
	return nil
}

func (e *Mesh) pathObstacles(path Path, planLayer uint8) []int {
	if len(path.Points) < 2 {
		return nil
	}
	info := e.layers[planLayer].info
	var indexes []int
	least, most := path.Points[0], path.Points[0]
	for _, point := range path.Points[1:] {
		least = Vec3{X: min(least.X, point.X), Y: min(least.Y, point.Y)}
		most = Vec3{X: max(most.X, point.X), Y: max(most.Y, point.Y)}
	}
	for index := range e.obstacles {
		obstacle := &e.obstacles[index]
		if obstacle.isBeyond(least, most, info.Radius) || obstacle.isDisabled != nil && obstacle.isDisabled.Load() {
			continue
		}
		start := obstacle.local(path.Points[0])
		for pointIndex := 1; pointIndex < len(path.Points); pointIndex++ {
			end := obstacle.local(path.Points[pointIndex])
			_, isHit := obstacle.localSegmentEntry(start, end, info.Radius, info.Height)
			if isHit {
				indexes = append(indexes, index)
				break
			}
			start = end
		}
	}
	return indexes
}

type obstacleRoute struct {
	mesh                   *Mesh
	options                PathOptions
	nodes                  []Vec3
	paths                  map[[2]int]Path
	areEdgesExamined       map[[2]int]bool
	obstacleIndexes        map[int]bool
	heights                map[int]float32
	areObstaclesAdded      map[int]bool
	areContactsAdded       map[int]bool
	remainingObstacleEdges *int
}

// CreatePath retains terrain corridors, then searches around authored collision
// boxes when needed. Every candidate edge is itself a terrain path and is
// checked against every enabled box. The overlay does not claim native
// topology splitting.
func (e *Mesh) walkingPath(start Vec3, goal Vec3, options PathOptions, remainingObstacleEdges *int) (Path, error) {
	path, err := e.terrainPath(start, goal, options)
	if err != nil {
		return Path{}, fmt.Errorf("pathTerrain: %w", err)
	}
	indexes := e.pathObstacles(path, options.PlanLayer)
	if len(indexes) == 0 {
		return path, nil
	}
	if options.IsDetourDisabled {
		return Path{}, errors.New("navigation route blocked by obstacle")
	}
	if remainingObstacleEdges != nil && *remainingObstacleEdges == 0 {
		return Path{}, errors.New("navigation obstacle search budget exhausted")
	}
	options.ComponentID = path.Start.ComponentID
	options.IsComponentConstrained = true
	route := obstacleRoute{
		mesh: e, options: options, nodes: []Vec3{path.Start.Position, path.Goal.Position},
		paths: make(map[[2]int]Path), areEdgesExamined: make(map[[2]int]bool),
		obstacleIndexes: make(map[int]bool), heights: make(map[int]float32), areObstaclesAdded: make(map[int]bool),
		areContactsAdded:       make(map[int]bool),
		remainingObstacleEdges: remainingObstacleEdges,
	}
	route.recordObstacles(path, indexes)
	route.areEdgesExamined[[2]int{0, 1}] = true
	for pass := 0; pass < len(e.obstacles); pass++ {
		if !route.addCorners() {
			break
		}
		result, isFound := route.search()
		if isFound {
			result.Start, result.Goal = path.Start, path.Goal
			return result, nil
		}
		if remainingObstacleEdges != nil && *remainingObstacleEdges == 0 {
			return Path{}, errors.New("navigation obstacle search budget exhausted")
		}
	}
	// A box corner can lie outside a narrow authored walkway. Search nearby
	// terrain portals as well rather than declaring that walkway impassable.
	// The client also searches polygon/edge connectivity (127 A59C40/A77F50);
	// this is a bounded compatibility fallback, not its full native backend.
	for pass := 0; pass < len(e.obstacles); pass++ {
		if !route.addTerrainContacts() {
			break
		}
		result, isFound := route.search()
		if isFound {
			result.Start, result.Goal = path.Start, path.Goal
			return result, nil
		}
		if remainingObstacleEdges != nil && *remainingObstacleEdges == 0 {
			return Path{}, errors.New("navigation obstacle search budget exhausted")
		}
	}
	return Path{}, errors.New("navigation obstacle route unavailable")
}

func (e *obstacleRoute) addTerrainContacts() bool {
	selected := e.mesh.layers[e.options.PlanLayer]
	padding := selected.info.Radius*2 + e.options.MaxDistance
	isAddedAny := false
	for index := range e.mesh.obstacles {
		if !e.obstacleIndexes[index] || e.areContactsAdded[index] {
			continue
		}
		obstacle := &e.mesh.obstacles[index]
		e.areContactsAdded[index] = true
		for _, polygon := range selected.polygons {
			if polygon.ComponentID != e.options.ComponentID && e.options.IsComponentConstrained {
				continue
			}
			for edgeIndex, edge := range polygon.Edges {
				if edge.NeighborOffset == 0 {
					continue
				}
				end := polygon.Edges[(edgeIndex+1)%len(polygon.Edges)].Vertex
				for _, fraction := range [3]float32{0.5, 0.05, 0.95} {
					point := add(edge.Vertex, scale(subtract(end, edge.Vertex), fraction))
					if obstacle.isBeyond(point, point, padding) {
						continue
					}
					local := obstacle.local(point)
					if local.X < obstacle.Minimum.X-padding || local.X > obstacle.Maximum.X+padding ||
						local.Y < obstacle.Minimum.Y-padding || local.Y > obstacle.Maximum.Y+padding ||
						local.Z < obstacle.Minimum.Z-selected.info.Height-padding || local.Z > obstacle.Maximum.Z+padding {
						continue
					}
					if e.mesh.isObstructed(point, e.options.PlanLayer) || e.hasNode(point) {
						continue
					}
					if len(e.nodes) >= 128 {
						return isAddedAny
					}
					e.nodes = append(e.nodes, point)
					isAddedAny = true
				}
			}
		}
	}
	return isAddedAny
}

func (e *obstacleRoute) hasNode(point Vec3) bool {
	for _, node := range e.nodes {
		if squaredDistance(point, node) < 0.0025 {
			return true
		}
	}
	return false
}

func (e *obstacleRoute) addCorners() bool {
	isAddedAny := false
	terrain := *e.mesh
	terrain.obstacles = nil
	info := e.mesh.layers[e.options.PlanLayer].info
	// Keep projected corners outside the expanded collision boundary.
	padding := info.Radius + 0.05
	for index, obstacle := range e.mesh.obstacles {
		if !e.obstacleIndexes[index] || e.areObstaclesAdded[index] {
			continue
		}
		e.areObstaclesAdded[index] = true
		isAddedAny = true
		cosine, sine := obstacle.yawCosine, obstacle.yawSine
		corners := [4]Vec3{
			{X: obstacle.Minimum.X - padding, Y: obstacle.Minimum.Y - padding},
			{X: obstacle.Maximum.X + padding, Y: obstacle.Minimum.Y - padding},
			{X: obstacle.Maximum.X + padding, Y: obstacle.Maximum.Y + padding},
			{X: obstacle.Minimum.X - padding, Y: obstacle.Maximum.Y + padding},
		}
		for _, corner := range corners {
			if len(e.nodes) >= 128 {
				return isAddedAny
			}
			point := Vec3{
				X: obstacle.Position.X + cosine*corner.X - sine*corner.Y,
				Y: obstacle.Position.Y + sine*corner.X + cosine*corner.Y,
				Z: e.heights[index],
			}
			projection, err := terrain.Project(point, e.options.ProjectionOptions)
			if err != nil {
				continue // No reachable terrain corner; never invent an off-mesh detour.
			}
			probe := Path{Points: []Vec3{projection.Position, projection.Position}}
			indexes := e.mesh.pathObstacles(probe, e.options.PlanLayer)
			if len(indexes) != 0 {
				// An overlapping box can bury every corner of the first box.
				// Expand that box too rather than accepting its covered corner.
				e.recordObstacles(probe, indexes)
				continue
			}
			if !slices.Contains(e.nodes, projection.Position) {
				e.nodes = append(e.nodes, projection.Position)
			}
		}
	}
	return isAddedAny
}

func (e *obstacleRoute) edge(source int, target int) (Path, bool) {
	key := [2]int{source, target}
	if e.areEdgesExamined[key] {
		path, isFound := e.paths[key]
		return path, isFound
	}
	if e.remainingObstacleEdges != nil {
		if *e.remainingObstacleEdges == 0 {
			return Path{}, false
		}
		(*e.remainingObstacleEdges)--
	}
	e.areEdgesExamined[key] = true
	path, err := e.mesh.terrainPath(e.nodes[source], e.nodes[target], e.options)
	if err != nil {
		return Path{}, false // Disconnected corners are unavailable graph edges.
	}
	indexes := e.mesh.pathObstacles(path, e.options.PlanLayer)
	if len(indexes) != 0 {
		e.recordObstacles(path, indexes)
		return Path{}, false
	}
	e.paths[key] = path
	return path, true
}

// Take corner height from the colliding route segment, not the spawn point:
// a single route can climb from the lower factory to the upper machinery.
func (e *obstacleRoute) recordObstacles(path Path, indexes []int) {
	info := e.mesh.layers[e.options.PlanLayer].info
	for _, index := range indexes {
		if e.obstacleIndexes[index] {
			continue
		}
		e.obstacleIndexes[index] = true
		obstacle := e.mesh.obstacles[index]
		for pointIndex := 1; pointIndex < len(path.Points); pointIndex++ {
			start, end := path.Points[pointIndex-1], path.Points[pointIndex]
			if !obstacle.intersects(start, end, info.Radius, info.Height) {
				continue
			}
			delta := subtract(end, start)
			fraction := float32(0)
			squared := delta.X*delta.X + delta.Y*delta.Y
			if squared > 0 {
				fraction = max(0, min(1, ((obstacle.Position.X-start.X)*delta.X+
					(obstacle.Position.Y-start.Y)*delta.Y)/squared))
			}
			e.heights[index] = start.Z + delta.Z*fraction
			break
		}
	}
}

type obstacleCandidate struct {
	source, target int
	estimate       float32
	isValidated    bool
}

type obstacleQueue []obstacleCandidate

func (e obstacleQueue) Len() int { return len(e) }
func (e obstacleQueue) Less(i, j int) bool {
	if e[i].estimate == e[j].estimate {
		return e[i].target < e[j].target
	}
	return e[i].estimate < e[j].estimate
}
func (e obstacleQueue) Swap(i, j int)   { e[i], e[j] = e[j], e[i] }
func (e *obstacleQueue) Push(entry any) { *e = append(*e, entry.(obstacleCandidate)) }
func (e *obstacleQueue) Pop() any {
	last := len(*e) - 1
	entry := (*e)[last]
	*e = (*e)[:last]
	return entry
}

func (e *obstacleRoute) search() (Path, bool) {
	distances := make([]float32, len(e.nodes))
	previousIndexes := make([]int, len(e.nodes))
	goalDistances := make([]float32, len(e.nodes))
	for index := range distances {
		distances[index], previousIndexes[index] = float32(math.Inf(1)), -1
		goalDistances[index] = distance(e.nodes[index], e.nodes[1])
	}
	distances[0] = 0
	// Rank edges by straight-line estimates before spending terrain queries.
	// Only a validated terrain path can finalize a node.
	queue := &obstacleQueue{{source: 0, target: 0, isValidated: true}}
	for queue.Len() > 0 {
		candidate := heap.Pop(queue).(obstacleCandidate)
		from, target := candidate.source, candidate.target
		if previousIndexes[target] >= 0 {
			continue
		}
		if !candidate.isValidated {
			cost := distances[from]
			if cost+distance(e.nodes[from], e.nodes[target]) >= distances[target] {
				continue
			}
			path, isFound := e.edge(from, target)
			if !isFound {
				continue
			}
			for index := 1; index < len(path.Points); index++ {
				cost += distance(path.Points[index-1], path.Points[index])
			}
			if cost < distances[target] {
				distances[target] = cost
				candidate.estimate = cost + goalDistances[target]
				candidate.isValidated = true
				heap.Push(queue, candidate)
			}
			continue
		}
		previousIndexes[target] = from
		if target == 1 {
			return e.assemble(previousIndexes), true
		}
		for next := 1; next < len(e.nodes); next++ {
			if previousIndexes[next] >= 0 {
				continue
			}
			if e.remainingObstacleEdges != nil && *e.remainingObstacleEdges == 0 {
				if _, isCached := e.paths[[2]int{target, next}]; !isCached {
					continue
				}
			}
			cost := distances[target] + distance(e.nodes[target], e.nodes[next])
			if cost < distances[next] && cost+goalDistances[next] < distances[1] {
				heap.Push(queue, obstacleCandidate{
					source: target, target: next, estimate: cost + goalDistances[next],
				})
			}
		}
	}
	return Path{}, false
}

func (e *obstacleRoute) assemble(previousIndexes []int) Path {
	indexes := []int{1}
	for indexes[len(indexes)-1] != 0 {
		indexes = append(indexes, previousIndexes[indexes[len(indexes)-1]])
	}
	reverse(indexes)
	result := Path{}
	for index := 1; index < len(indexes); index++ {
		path := e.paths[[2]int{indexes[index-1], indexes[index]}]
		if len(result.Points) == 0 {
			result.Points = append(result.Points, path.Points[0])
		}
		result.Points = append(result.Points, path.Points[1:]...)
		result.Corridor = append(result.Corridor, path.Corridor...)
	}
	return result
}
