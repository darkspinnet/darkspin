package navigation

import (
	"errors"
	"fmt"
)

// ProjectTerrain locates a point on authored terrain without runtime collision
// blockers. It is for map identities and diagnostics, not movement admission.
func (e *Mesh) ProjectTerrain(point Vec3, options ProjectionOptions) (Projection, error) {
	if e == nil || !isFinite(point) || !isFiniteScalar(options.MaxDistance) ||
		options.MaxDistance < 0 || int(options.PlanLayer) >= len(e.layers) {
		return Projection{}, errors.New("terrain location invalid")
	}
	selected := e.layers[options.PlanLayer]
	polygonIndexes := selected.spatial.candidatePolygonIndexes(point, options.MaxDistance, len(selected.polygons))
	projection, err := projectPolygonIndexes(selected, point, options, polygonIndexes)
	if err != nil {
		return Projection{}, fmt.Errorf("terrainLocation: %w", err)
	}
	return projection, nil
}
