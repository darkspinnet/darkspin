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
// For births only, try that collider's free faces before rejecting the spawn.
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
	if err != nil {
		return Projection{}, fmt.Errorf("spawnBoundary: %w", err)
	}
	return projection, nil
}
