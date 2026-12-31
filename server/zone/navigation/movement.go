package navigation

import (
	"errors"
	"fmt"
	"math"

	"github.com/darkspinnet/darkspin/server/game"
	basenavigation "github.com/darkspinnet/darkspin/server/navigation"
)

// ResolveMovementGoal keeps a blocked click at a walkable contact point instead
// of rejecting the actor's entire movement. This uses the server collision-box
// overlay; it does not reproduce native topology splitting around obstacles.
func ResolveMovementGoal(
	mesh *basenavigation.Mesh, start game.Vec3, goal game.Vec3,
	footprintRadius float32, actor basenavigation.ActorNavigation,
) (game.Vec3, error) {
	if mesh == nil {
		return goal, nil
	}
	if footprintRadius < 0 {
		return game.Vec3{}, errors.New("navigation footprint invalid")
	}
	planLayer, isLayerFound := mesh.ActorLayer(footprintRadius, actor)
	if !isLayerFound {
		return game.Vec3{}, errors.New("navigation layer unavailable")
	}
	options := basenavigation.ProjectionOptions{
		PlanLayer: planLayer, MaxDistance: ProjectionDistance,
	}
	startProjection, err := mesh.Project(basenavigation.Vec3(start), options)
	if err != nil {
		return game.Vec3{}, fmt.Errorf("movementStart: %w", err)
	}
	options.ComponentID = startProjection.ComponentID
	options.IsComponentConstrained = true
	// Build 103 9E82C0 probes the next 15 units first. Keep the full
	// destination for longer orders because Motion owns the entire route.
	delta := goal.Sub(game.Vec3(startProjection.Position))
	distance := delta.Length()
	if distance <= 15 {
		planar := float32(math.Hypot(float64(delta.X), float64(delta.Y)))
		if planar > 0 {
			probe, probeErr := mesh.Probe(startProjection.Position, basenavigation.Vec3(delta), planar, planLayer)
			if probeErr != nil && !errors.Is(probeErr, basenavigation.ErrProjectionUnavailable) {
				return game.Vec3{}, fmt.Errorf("movementProbe: %w", probeErr)
			}
			if probeErr == nil && !probe.IsBlocked && mesh.IsSegmentClear(startProjection.Position, probe.Position, planLayer) {
				return game.Vec3(probe.Position), nil
			}
		}
		options.MaxDistance = 1 + 0.3*distance
	}
	// Ramp clicks can carry the current height. Recover Z on the connected surface.
	options.IsPlanar = true
	goalProjection, err := mesh.Project(basenavigation.Vec3(goal), options)
	if errors.Is(err, basenavigation.ErrProjectionObstructed) {
		goalProjection, err = mesh.ProjectMovementTarget(
			startProjection, basenavigation.Vec3(goal), options,
		)
	}
	if errors.Is(err, basenavigation.ErrProjectionUnavailable) || errors.Is(err, basenavigation.ErrProjectionObstructed) {
		// A selected teleporter connects different ground components. The move
		// owner walks only to the entry and lets the contact observer commit it.
		traversal, traversalErr := mesh.CreatePath(startProjection.Position, basenavigation.Vec3(goal), basenavigation.PathOptions{
			ProjectionOptions: options, MaxVisitedPolygon: 2048, MaxObstacleEdges: 32,
			IsTraversalAllowed: true, IsPlayerTraversalAllowed: true,
		})
		if traversalErr == nil && len(traversal.Traversals) != 0 {
			return game.Vec3(traversal.Goal.Position), nil
		}
		approach, err := partialMovementGoal(mesh, startProjection, basenavigation.Vec3(goal), options)
		if err != nil {
			return game.Vec3{}, fmt.Errorf("movementPartial: %w", err)
		}
		return game.Vec3(approach), nil
	}
	if err != nil {
		return game.Vec3{}, fmt.Errorf("movementGoal: %w", err)
	}
	if !mesh.IsReachable(startProjection, goalProjection, planLayer) {
		return game.Vec3{}, errors.New("navigation goal unreachable")
	}
	// The authored component can span a closed gate. Keep valid detours and
	// traversal links before falling back to build 103's partial approach. A
	// clear straight line is not enough: the ground can lead around a drop or a
	// corner and meet the closed fence there. The walk would then fail right
	// after its admission and stop the hero.
	route, routeErr := mesh.CreatePath(startProjection.Position, goalProjection.Position, basenavigation.PathOptions{
		ProjectionOptions: basenavigation.ProjectionOptions{PlanLayer: planLayer, MaxDistance: ProjectionDistance},
		MaxVisitedPolygon: 2048, MaxObstacleEdges: 128, IsTraversalAllowed: true, IsPlayerTraversalAllowed: true,
	})
	if routeErr == nil {
		return game.Vec3(route.Goal.Position), nil
	}
	approach, partialErr := partialMovementGoal(mesh, startProjection, goalProjection.Position, options)
	if partialErr != nil {
		return game.Vec3{}, fmt.Errorf("blockedApproach: %w", partialErr)
	}
	return game.Vec3(approach), nil
}

func partialMovementGoal(mesh *basenavigation.Mesh, start basenavigation.Projection, goal basenavigation.Vec3,
	options basenavigation.ProjectionOptions,
) (basenavigation.Vec3, error) {
	// Build 103 steps back toward the start from at most 50 units along the
	// requested line. A candidate needs a reachable area less than one unit
	// away in XY. The server still routes to the recovered surface.
	const stepDistance = 1
	const searchDistance = 50
	// Every candidate behind a closed fence costs a full detour search. After a
	// few failures take larger steps; the forward probe below closes the gap.
	const fineSearchLimit = 8
	const coarseStepDistance = 4
	failedSearchCount := 0
	deltaX := float64(goal.X) - float64(start.Position.X)
	deltaY := float64(goal.Y) - float64(start.Position.Y)
	deltaZ := float64(goal.Z) - float64(start.Position.Z)
	distance := math.Hypot(math.Hypot(deltaX, deltaY), deltaZ)
	if distance <= stepDistance {
		return start.Position, nil
	}
	pathOptions := basenavigation.PathOptions{
		ProjectionOptions: options, MaxVisitedPolygon: 2048, MaxObstacleEdges: 32,
	}
	pathOptions.IsPlanar = false
	options.MaxDistance = stepDistance
	for travel := min(searchDistance, distance); travel > stepDistance; travel -= stepDistance {
		fraction := travel / distance
		candidate := basenavigation.Vec3{
			X: float32(float64(start.Position.X) + deltaX*fraction),
			Y: float32(float64(start.Position.Y) + deltaY*fraction),
			Z: float32(float64(start.Position.Z) + deltaZ*fraction),
		}
		projection, err := mesh.Project(candidate, options)
		if errors.Is(err, basenavigation.ErrProjectionUnavailable) || errors.Is(err, basenavigation.ErrProjectionObstructed) {
			continue
		}
		if err != nil {
			return basenavigation.Vec3{}, fmt.Errorf("partialProject: %w", err)
		}
		if projection.Distance >= stepDistance || !mesh.IsReachable(start, projection, options.PlanLayer) {
			continue
		}
		path, err := mesh.CreatePath(start.Position, projection.Position, pathOptions)
		if err != nil {
			// The collision overlay can disconnect a terrain component.
			// Try a nearer endpoint with a route that clears the overlay.
			failedSearchCount++
			if failedSearchCount > fineSearchLimit && travel > coarseStepDistance+stepDistance {
				travel -= coarseStepDistance - stepDistance
			}
			continue
		}
		return probePartialMovementGoal(mesh, path.Goal, goal, options)
	}
	return start.Position, nil
}

func probePartialMovementGoal(mesh *basenavigation.Mesh, anchor basenavigation.Projection, goal basenavigation.Vec3,
	options basenavigation.ProjectionOptions,
) (basenavigation.Vec3, error) {
	// Build 103 9E7F50 runs NavProbe forward from the first reachable area
	// with a 15-unit limit. Stop at the requested XY goal if it is closer.
	deltaX := float64(goal.X) - float64(anchor.Position.X)
	deltaY := float64(goal.Y) - float64(anchor.Position.Y)
	length := math.Hypot(deltaX, deltaY)
	if length == 0 {
		return anchor.Position, nil
	}
	direction := basenavigation.Vec3{X: float32(deltaX / length), Y: float32(deltaY / length)}
	probe, err := mesh.Probe(anchor.Position, direction, float32(min(15, length)), options.PlanLayer)
	if errors.Is(err, basenavigation.ErrProjectionUnavailable) {
		return anchor.Position, nil
	}
	if err != nil {
		return basenavigation.Vec3{}, fmt.Errorf("partialProbe: %w", err)
	}
	options.MaxDistance = 0.01
	options.IsPlanar = false
	projection, err := mesh.Project(probe.Position, options)
	if errors.Is(err, basenavigation.ErrProjectionUnavailable) || errors.Is(err, basenavigation.ErrProjectionObstructed) {
		return anchor.Position, nil
	}
	if err != nil {
		return basenavigation.Vec3{}, fmt.Errorf("partialProbeGoal: %w", err)
	}
	if !mesh.IsSegmentClear(anchor.Position, projection.Position, options.PlanLayer) {
		return anchor.Position, nil
	}
	return projection.Position, nil
}
