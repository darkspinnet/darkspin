package navigation

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync/atomic"
)

// TraversalLink is an ordered authored trigger-to-destination transition.
// It is separate from fence collision geometry and never supplies a walk edge.
type TraversalLink struct {
	HordeMarkerSet     string
	MarkerID           uint32
	Source             Vec3
	Destination        Vec3
	Rotation           Vec3
	Offset             Vec3
	BoxDimensions      Vec3
	SphereRadius       float32
	IsSphere           bool
	IsPlayerOnly       bool
	IsHordeGate        bool
	IsInitiallyEnabled bool
	isEnabled          *atomic.Bool
}

// Traversal marks the zero-distance jump after Points[PointIndex].
type Traversal struct {
	IsEnabled   bool
	IsHordeGate bool
	MarkerID    uint32
	PointIndex  int
	Source      Vec3
	Destination Vec3
}

func (e *Mesh) WithTraversalLinks(links []TraversalLink) (*Mesh, error) {
	if e == nil {
		return nil, errors.New("traversal mesh unavailable")
	}
	result := *e
	if result.topologyRevision == nil {
		result.topologyRevision = new(atomic.Uint64)
	}
	result.links = append([]TraversalLink(nil), links...)
	for index := range result.links {
		link := &result.links[index]
		if link.MarkerID == 0 || !isFinite(link.Source) || !isFinite(link.Destination) ||
			!isFinite(link.Rotation) || !isFinite(link.Offset) || !isFinite(link.BoxDimensions) ||
			!isFiniteScalar(link.SphereRadius) || link.IsSphere && link.SphereRadius <= 0 ||
			!link.IsSphere && (link.BoxDimensions.X <= 0 || link.BoxDimensions.Y <= 0 || link.BoxDimensions.Z <= 0) {
			return nil, fmt.Errorf("traversalBounds[%d]: invalid", index)
		}
		link.isEnabled = new(atomic.Bool)
		link.isEnabled.Store(link.IsInitiallyEnabled)
	}
	return &result, nil
}

func (e *Mesh) WithAdditionalTraversalLinks(links []TraversalLink) (*Mesh, error) {
	result, err := e.WithTraversalLinks(links)
	if err != nil {
		return nil, fmt.Errorf("additionalLinks: %w", err)
	}
	result.links = append(append([]TraversalLink(nil), e.links...), result.links...)
	return result, nil
}

func (e *Mesh) SetTraversalLinkEnabled(markerID uint32, isEnabled bool) {
	if e == nil {
		return
	}
	for _, link := range e.links {
		if link.MarkerID == markerID && link.isEnabled.Swap(isEnabled) != isEnabled {
			e.topologyRevision.Add(1)
		}
	}
}

func (e *Mesh) TopologyRevision() uint64 {
	if e == nil || e.topologyRevision == nil {
		return 0
	}
	return e.topologyRevision.Load()
}

// defaultObstacleEdgeLimit bounds the detour search around collision boxes. A
// goal behind a closed horde fence has no detour at all; without a limit the
// search tries every corner of every box, up to 100 ms, and most callers hold
// the gameplay lock meanwhile. Routes that exist are found well within it.
const defaultObstacleEdgeLimit = 64

// linkSearchShare gives one authored link this fraction of the obstacle budget.
// In the horde arenas a gate that can be reached needs only a few edges; larger
// budgets find no further routes and only make a hopeless search longer.
const linkSearchShare = 4

// IsGroundSeparated requires distinct walkable regions and no nearby point
// on the starting region. A potential traversal keeps ordinary routing in control.
func (e *Mesh) IsGroundSeparated(start, goal Projection, layer uint8, point Vec3, tolerance float32) bool {
	if e == nil || int(layer) >= len(e.layers) || start.ComponentID == 0 || goal.ComponentID == 0 ||
		start.ComponentID == goal.ComponentID || tolerance <= 0 || !isFiniteScalar(tolerance) || !isFinite(point) {
		return false
	}
	if e.hasGroundNear(layer, start.ComponentID, point, tolerance) {
		return false
	}
	for _, link := range e.links {
		if link.IsPlayerOnly || !link.isEnabled.Load() {
			continue
		}
		radius := link.SphereRadius
		if !link.IsSphere {
			radius = distance(Vec3{}, link.BoxDimensions) / 2
		}
		if e.hasGroundNear(layer, start.ComponentID, add(link.Source, link.Offset), radius+3) {
			return false
		}
	}
	return true
}

// Temporary obstacles cannot prove that two terrain regions are disconnected.
func (e *Mesh) hasGroundNear(planLayer uint8, componentID uint32, point Vec3, tolerance float32) bool {
	selected := e.layers[planLayer]
	indexes := selected.spatial.candidatePolygonIndexes(point, tolerance, len(selected.polygons))
	_, err := projectPolygonIndexes(selected, point, ProjectionOptions{
		PlanLayer: planLayer, MaxDistance: tolerance, ComponentID: componentID, IsComponentConstrained: true,
	}, indexes)
	return !errors.Is(err, ErrProjectionUnavailable)
}

// CreatePath permits authored jumps only for callers that explicitly consume
// Traversals. Forced and direct movement retain walk-only paths by default.
func (e *Mesh) CreatePath(start Vec3, goal Vec3, options PathOptions) (Path, error) {
	edgeLimit := options.MaxObstacleEdges
	if edgeLimit <= 0 {
		edgeLimit = defaultObstacleEdgeLimit
	}
	linkLimit := max(1, edgeLimit/linkSearchShare)
	walkingBudget := edgeLimit
	best, walkErr := e.walkingPath(start, goal, options, &walkingBudget)
	if !options.IsTraversalAllowed || e == nil {
		if walkErr != nil {
			return Path{}, fmt.Errorf("createWalk: %w", walkErr)
		}
		return best, nil
	}
	bestDistance := float32(math.Inf(1))
	if walkErr == nil {
		bestDistance = best.Distance()
	}
	// A failed walk has used up its own detour search. The links need a separate
	// budget, or nobody finds the gate that leads through the closed fence.
	linkBudget := edgeLimit
	if !options.IsPlayerTraversalAllowed {
		// NPC searches repeat under the gameplay lock while the NPC is blocked.
		linkBudget = max(1, edgeLimit/2)
	}
	for _, link := range e.linksByDetour(start, goal) {
		// A horde gate only leads through a closed fence. An actor that can walk
		// to its goal does not need it, and the search for an approach to a gate
		// at the fence is the most expensive one there is.
		if link.IsHordeGate && walkErr == nil {
			continue
		}
		if !link.isEnabled.Load() || link.IsPlayerOnly && !options.IsPlayerTraversalAllowed {
			continue
		}
		// A route through this gate must walk to its trigger and from its
		// destination. Skip expensive obstacle searches when even those
		// straight-line lower bounds cannot improve the current route.
		center := add(link.Source, link.Offset)
		triggerRadius := link.SphereRadius
		if !link.IsSphere {
			triggerRadius = distance(Vec3{}, link.BoxDimensions) / 2
		}
		approachMinimum := max(float32(0), planarDistance(start, center)-triggerRadius-options.MaxDistance)
		departureMinimum := max(float32(0), planarDistance(link.Destination, goal)-2*options.MaxDistance)
		if approachMinimum+departureMinimum > bestDistance {
			continue
		}
		if linkBudget <= 0 {
			break
		}
		searchLimit := min(linkLimit, linkBudget)
		searchBudget := searchLimit
		entry := link.approach(start)
		approach, err := e.walkingPath(start, entry, options, &searchBudget)
		linkBudget -= searchLimit - searchBudget
		if err != nil {
			continue // An authored source must have a real unobstructed approach.
		}
		if !link.contains(approach.Goal.Position) {
			continue
		}
		approachDistance := approach.Distance()
		if approachDistance+departureMinimum >= bestDistance {
			continue
		}
		departureOptions := options
		departureOptions.IsComponentConstrained = false
		searchLimit = searchBudget
		departure, err := e.walkingPath(link.Destination, goal, departureOptions, &searchBudget)
		linkBudget -= searchLimit - searchBudget
		if err != nil {
			continue
		}
		travelDistance := approachDistance + departure.Distance()
		if travelDistance >= bestDistance {
			continue
		}
		points := append([]Vec3(nil), approach.Points...)
		entryIndex := len(points) - 1
		points = append(points, link.Destination)
		points = append(points, departure.Points...)
		best = Path{
			Start: approach.Start, Goal: departure.Goal,
			Corridor: append(append([]uint32(nil), approach.Corridor...), departure.Corridor...),
			Points:   points, Traversals: []Traversal{{MarkerID: link.MarkerID, PointIndex: entryIndex,
				Source: approach.Goal.Position, Destination: link.Destination, IsEnabled: true, IsHordeGate: link.IsHordeGate}},
		}
		bestDistance = travelDistance
	}
	if math.IsInf(float64(bestDistance), 1) {
		return Path{}, fmt.Errorf("createRoute: %w", walkErr)
	}
	return best, nil
}

// linksByDetour orders the links by their straight-line detour, so a bounded
// search tries the useful ones first.
func (e *Mesh) linksByDetour(start Vec3, goal Vec3) []TraversalLink {
	if len(e.links) < 2 {
		return e.links
	}
	detour := func(link TraversalLink) float32 {
		return planarDistance(start, add(link.Source, link.Offset)) + planarDistance(link.Destination, goal)
	}
	links := slices.Clone(e.links)
	slices.SortStableFunc(links, func(left TraversalLink, right TraversalLink) int {
		return cmp.Compare(detour(left), detour(right))
	})
	return links
}

func (e Path) Distance() float32 {
	total := float32(0)
	for index := 1; index < len(e.Points); index++ {
		if e.TraversalAt(index-1).MarkerID == 0 {
			total += distance(e.Points[index-1], e.Points[index])
		}
	}
	return total
}

func (e Path) TraversalAt(pointIndex int) Traversal {
	for _, traversal := range e.Traversals {
		if traversal.PointIndex == pointIndex {
			return traversal
		}
	}
	return Traversal{}
}

// TraversalSegment recognizes only an ordered jump ending at the selected
// destination. Companion path adapters preserve these exact endpoint pairs.
func (e *Mesh) TraversalSegment(start Vec3, end Vec3) Traversal {
	if e == nil {
		return Traversal{}
	}
	for _, link := range e.links {
		if !link.IsPlayerOnly && end == link.Destination && link.contains(start) {
			return Traversal{MarkerID: link.MarkerID, Source: start, Destination: end,
				IsEnabled: link.isEnabled.Load(), IsHordeGate: link.IsHordeGate}
		}
	}
	return Traversal{}
}

// TraverseSegment evaluates trigger entry using authored geometry, independently
// of path planning. Actors already occupying the trigger do not re-enter it.
func (e *Mesh) TraverseSegment(start Vec3, end Vec3) Traversal {
	if e == nil {
		return Traversal{}
	}
	bestFraction := float32(math.Inf(1))
	best := Traversal{}
	for _, link := range e.links {
		if link.IsPlayerOnly || !link.isEnabled.Load() || link.contains(start) {
			continue
		}
		fraction, isCrossed := link.contactFraction(start, end)
		if isCrossed && fraction < bestFraction {
			bestFraction = fraction
			best = Traversal{MarkerID: link.MarkerID, Source: add(start, scale(subtract(end, start), fraction)),
				Destination: link.Destination, IsEnabled: true, IsHordeGate: link.IsHordeGate}
		}
	}
	return best
}

// HordeGateContact also handles a fence closing around an actor after it
// passed the entrance trigger, when there is no remaining walkable approach.
func (e *Mesh) HordeGateContact(position Vec3, actor ActorNavigation) Traversal {
	if e == nil || !actor.IsPresent || int(actor.PlanLayer) >= len(e.layers) {
		return Traversal{}
	}
	isGateActive := false
	for _, link := range e.links {
		if !link.IsHordeGate || link.IsPlayerOnly || !link.isEnabled.Load() {
			continue
		}
		isGateActive = true
		if link.overlapsFootprint(position, actor.Radius) {
			return Traversal{MarkerID: link.MarkerID, Source: position, Destination: link.Destination,
				IsEnabled: true, IsHordeGate: true}
		}
	}
	if !isGateActive {
		return Traversal{}
	}
	layer := e.layers[actor.PlanLayer].info
	for index := range e.obstacles {
		box := &e.obstacles[index]
		if box.HordeMarkerSet == "" || !box.intersects(position, position, layer.Radius, layer.Height) {
			continue
		}
		best := Traversal{}
		nearest := float32(math.Inf(1))
		for _, link := range e.links {
			if link.HordeMarkerSet != box.HordeMarkerSet || !link.IsHordeGate || link.IsPlayerOnly || !link.isEnabled.Load() {
				continue
			}
			separation := distance(box.Position, link.Source)
			if separation < nearest {
				nearest = separation
				best = Traversal{MarkerID: link.MarkerID, Source: position, Destination: link.Destination,
					IsEnabled: true, IsHordeGate: true}
			}
		}
		return best
	}
	return Traversal{}
}

func (e TraversalLink) overlapsFootprint(position Vec3, radius float32) bool {
	local := e.local(position)
	if e.IsSphere {
		return distance(local, Vec3{}) <= e.SphereRadius+radius
	}
	half := scale(e.BoxDimensions, 0.5)
	closest := Vec3{
		X: min(half.X, max(-half.X, local.X)),
		Y: min(half.Y, max(-half.Y, local.Y)),
		Z: min(half.Z, max(-half.Z, local.Z)),
	}
	return distance(local, closest) <= radius
}

func (e *Mesh) IsInsideTraversal(markerID uint32, position Vec3) bool {
	if e == nil || markerID == 0 {
		return false
	}
	for _, link := range e.links {
		if link.MarkerID == markerID {
			return link.isEnabled.Load() && link.contains(position)
		}
	}
	return false
}

func (e TraversalLink) local(point Vec3) Vec3 {
	local := subtract(subtract(point, e.Source), e.Offset)
	if e.IsSphere {
		return local
	}
	sx, cx := math.Sincos(float64(e.Rotation.X) * math.Pi / 180)
	sy, cy := math.Sincos(float64(e.Rotation.Y) * math.Pi / 180)
	sz, cz := math.Sincos(float64(e.Rotation.Z) * math.Pi / 180)
	x := float64(local.X)*cz + float64(local.Y)*sz
	y := -float64(local.X)*sz + float64(local.Y)*cz
	z := float64(local.Z)
	x, z = x*cy-z*sy, x*sy+z*cy
	y, z = y*cx+z*sx, -y*sx+z*cx
	return Vec3{X: float32(x), Y: float32(y), Z: float32(z)}
}

func (e TraversalLink) contains(point Vec3) bool {
	local := e.local(point)
	if e.IsSphere {
		return dot(local, local) <= e.SphereRadius*e.SphereRadius
	}
	return float32(math.Abs(float64(local.X))) <= e.BoxDimensions.X/2 &&
		float32(math.Abs(float64(local.Y))) <= e.BoxDimensions.Y/2 &&
		float32(math.Abs(float64(local.Z))) <= e.BoxDimensions.Z/2
}

func (e TraversalLink) contactFraction(start Vec3, end Vec3) (float32, bool) {
	start, end = e.local(start), e.local(end)
	delta := subtract(end, start)
	if e.IsSphere {
		a := dot(delta, delta)
		if a == 0 {
			return 0, e.contains(add(e.Source, add(e.Offset, start)))
		}
		b := dot(start, delta)
		c := dot(start, start) - e.SphereRadius*e.SphereRadius
		discriminant := b*b - a*c
		if discriminant < 0 {
			return 0, false
		}
		fraction := (-b - float32(math.Sqrt(float64(discriminant)))) / a
		return max(float32(0), fraction), fraction <= 1 && (-b+float32(math.Sqrt(float64(discriminant))))/a >= 0
	}
	minimum, maximum := float32(0), float32(1)
	axes := [3][3]float32{{start.X, delta.X, e.BoxDimensions.X / 2}, {start.Y, delta.Y, e.BoxDimensions.Y / 2}, {start.Z, delta.Z, e.BoxDimensions.Z / 2}}
	for _, axis := range axes {
		if axis[1] == 0 {
			if axis[0] < -axis[2] || axis[0] > axis[2] {
				return 0, false
			}
			continue
		}
		first, last := (-axis[2]-axis[0])/axis[1], (axis[2]-axis[0])/axis[1]
		minimum = max(minimum, min(first, last))
		maximum = min(maximum, max(first, last))
		if minimum > maximum {
			return 0, false
		}
	}
	return minimum, true
}

func (e TraversalLink) approach(start Vec3) Vec3 {
	if e.contains(start) {
		return start
	}
	center := add(e.Source, e.Offset)
	// Keep the actor's terrain height while approaching the upright trigger.
	center.Z = start.Z
	fraction, isCrossed := e.contactFraction(start, center)
	if !isCrossed {
		return center
	}
	// Round toward the trigger's interior without inventing a contact margin.
	fraction = math.Nextafter32(fraction, 1)
	return add(start, scale(subtract(center, start), fraction))
}
