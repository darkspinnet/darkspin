package navigation

import (
	"errors"
	"fmt"
	"math"
)

// ProjectNearest follows build 103's initial mover admission (A41F40): the
// closest point in three dimensions on the selected layer, without a component
// or movement-distance constraint. Ordinary movement uses Project instead.
func (m *Mesh) ProjectNearest(point Vec3, planLayer uint8) (Projection, error) {
	if m == nil || !isFinite(point) || int(planLayer) >= len(m.layers) {
		return Projection{}, errors.New("nearest projection invalid")
	}
	selected := m.layers[planLayer]
	bound := selected.info
	// A successful radius query is already globally nearest: excluded points
	// cannot be closer than its accepted result. The authored layer radius is
	// an optimization only; a miss still searches every layer polygon below.
	if isFiniteScalar(bound.Radius) && bound.Radius > 0 {
		projection, err := m.Project(point, ProjectionOptions{PlanLayer: planLayer, MaxDistance: bound.Radius})
		if err == nil {
			return projection, nil
		}
		if !errors.Is(err, ErrProjectionUnavailable) && !errors.Is(err, ErrProjectionObstructed) {
			return Projection{}, fmt.Errorf("nearestLocal: %w", err)
		}
	}
	dx := max(math.Abs(float64(point.X)-float64(bound.BoundsMin.X)), math.Abs(float64(point.X)-float64(bound.BoundsMax.X)))
	dy := max(math.Abs(float64(point.Y)-float64(bound.BoundsMin.Y)), math.Abs(float64(point.Y)-float64(bound.BoundsMax.Y)))
	dz := max(math.Abs(float64(point.Z)-float64(bound.BoundsMin.Z)), math.Abs(float64(point.Z)-float64(bound.BoundsMax.Z)))
	// FLT_MAX cannot be converted to finite spatial-grid cell coordinates.
	// The farthest layer AABB corner supplies a mathematically covering bound.
	cover := math.Nextafter32(float32(math.Sqrt(dx*dx+dy*dy+dz*dz)), float32(math.Inf(1)))
	if !isFiniteScalar(cover) || cover <= 0 || !isFiniteScalar(cover*cover) {
		return Projection{}, errors.New("nearest layer bound invalid")
	}
	// Iterate the layer once rather than scanning the enormous covering grid.
	polygonIndexes := make([]int, len(selected.polygons))
	for index := range polygonIndexes {
		polygonIndexes[index] = index
	}
	projection, err := m.projectCandidates(point, ProjectionOptions{
		PlanLayer: planLayer, MaxDistance: cover,
	}, polygonIndexes)
	if err != nil {
		return Projection{}, fmt.Errorf("nearestPolygon: %w", err)
	}
	return projection, nil
}

// ProjectSpawnNearest keeps initial NPC placement clear of selected scenery.
// The native nearest-terrain query can land inside an expanded server collider.
// For births only, try the collider faces and nearby terrain before rejection.
// This compatibility fallback retains terrain, component and collision checks;
// it does not change ordinary movement admission or the shared obstacle flags.
func (e *Mesh) ProjectSpawnNearest(point Vec3, planLayer uint8) (Projection, error) {
	projection, err := e.ProjectNearest(point, planLayer)
	if err == nil {
		return projection, nil
	}
	if !errors.Is(err, ErrProjectionObstructed) {
		return Projection{}, fmt.Errorf("spawnNearest: %w", err)
	}
	spawnMesh := *e
	spawnMesh.obstacles = append([]Obstacle(nil), e.obstacles...)
	for index := range spawnMesh.obstacles {
		spawnMesh.obstacles[index].IsBoundaryProjectionEnabled = true
	}
	projection, err = spawnMesh.ProjectNearest(point, planLayer)
	var obstruction *ProjectionObstructionError
	if errors.As(err, &obstruction) {
		return e.projectSpawnAround(point, obstruction)
	}
	if err != nil {
		return Projection{}, fmt.Errorf("spawnBoundary: %w", err)
	}
	return projection, nil
}

func (e *Mesh) projectSpawnAround(point Vec3, obstruction *ProjectionObstructionError) (Projection, error) {
	terrain := *e
	terrain.obstacles = nil
	layer := obstruction.PlanLayer
	blocked, err := terrain.ProjectNearest(point, layer)
	if err != nil {
		return Projection{}, fmt.Errorf("spawnTerrain: %w", err)
	}
	// Overlapping boxes or narrow ledges can block all four face projections.
	span := subtract(obstruction.ObstacleMaximum, obstruction.ObstacleMinimum)
	limit := float32(math.Hypot(float64(span.X), float64(span.Y))) + 2*obstruction.LayerRadius
	step := max(obstruction.LayerRadius, limit/24, 0.5)
	options := ProjectionOptions{
		PlanLayer: layer, MaxDistance: step, ComponentID: blocked.ComponentID, IsComponentConstrained: true,
	}
	best := Projection{Distance: float32(math.Inf(1))}
	for ring := 1; ring <= 24; ring++ {
		radius := float32(ring) * step
		if radius > limit+step || radius > best.Distance+step {
			break
		}
		for index := 0; index < 8*ring; index++ {
			sine, cosine := math.Sincos(2 * math.Pi * float64(index) / float64(8*ring))
			probe := blocked.Position
			probe.X += radius * float32(cosine)
			probe.Y += radius * float32(sine)
			candidate, err := terrain.Project(probe, options)
			if errors.Is(err, ErrProjectionUnavailable) {
				continue
			}
			if err != nil {
				return Projection{}, fmt.Errorf("spawnProbe: %w", err)
			}
			delta := subtract(candidate.Position, blocked.Position)
			distance := float32(math.Sqrt(float64(dot(delta, delta))))
			if distance > limit || distance >= best.Distance || e.isObstructed(candidate.Position, layer) {
				continue
			}
			best = candidate
			best.Distance = distance
		}
	}
	if math.IsInf(float64(best.Distance), 1) {
		return Projection{}, fmt.Errorf("spawnBoundary: %w", obstruction)
	}
	delta := subtract(best.Position, point)
	best.Distance = float32(math.Sqrt(float64(dot(delta, delta))))
	return best, nil
}
