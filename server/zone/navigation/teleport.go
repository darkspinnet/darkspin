package navigation

import (
	"errors"
	"fmt"
	"math"

	"github.com/darkspinnet/darkspin/server/game"
	basenavigation "github.com/darkspinnet/darkspin/server/navigation"
	"github.com/darkspinnet/darkspin/server/sim"
)

type ConnectedTeleportRequest struct {
	SourcePosition  game.Vec3
	FootprintRadius float32
	Radius          float32
	MinimumDistance float32
	AttemptCount    uint32
}

type RandomTeleportRequest struct {
	SourcePosition  game.Vec3
	FootprintRadius float32
	MinimumDistance float32
	NormalDistance  float32
	MaximumDistance float32
}

func ProjectPosition(
	mesh *basenavigation.Mesh, position game.Vec3, footprintRadius float32,
) (game.Vec3, bool, error) {
	if footprintRadius < 0 {
		return game.Vec3{}, false, errors.New("position projection input invalid")
	}
	if mesh == nil {
		return position, false, nil
	}
	planLayer, isLayerFound := mesh.SelectFootprintLayer(footprintRadius)
	if !isLayerFound {
		return position, false, nil
	}
	projection, err := mesh.Project(
		basenavigation.Vec3{X: position.X, Y: position.Y, Z: position.Z},
		basenavigation.ProjectionOptions{
			PlanLayer: planLayer, MaxDistance: ProjectionDistance,
		},
	)
	if err != nil {
		return position, false, nil
	}
	return game.Vec3{
		X: projection.Position.X,
		Y: projection.Position.Y,
		Z: projection.Position.Z,
	}, true, nil
}

// RandomTeleportDestination follows build 103 FindRandomPosition (chunk 827) for Scaldron.
func RandomTeleportDestination(
	mesh *basenavigation.Mesh,
	random *sim.SimulatorRandom,
	req RandomTeleportRequest,
) (game.Vec3, bool, error) {
	if random == nil || req.FootprintRadius < 0 ||
		req.MinimumDistance <= 0 || req.MaximumDistance < req.MinimumDistance {
		return game.Vec3{}, false, errors.New("random teleport input invalid")
	}
	if mesh == nil {
		return req.SourcePosition, false, nil
	}
	planLayer, isLayerFound := mesh.SelectFootprintLayer(req.FootprintRadius)
	if !isLayerFound {
		return req.SourcePosition, false, nil
	}
	start, err := mesh.Project(
		basenavigation.Vec3{
			X: req.SourcePosition.X,
			Y: req.SourcePosition.Y,
			Z: req.SourcePosition.Z,
		},
		basenavigation.ProjectionOptions{
			PlanLayer: planLayer, MaxDistance: ProjectionDistance,
		},
	)
	if err != nil {
		return req.SourcePosition, false, nil
	}
	angle := random.Float64() * 2 * math.Pi
	distance := req.MinimumDistance + float32(random.Float64())*(req.MaximumDistance-req.MinimumDistance)
	// Allow projection back to the target's ground even when the sample is beyond a ledge.
	candidate, err := mesh.Project(
		basenavigation.Vec3{
			X: req.SourcePosition.X + float32(math.Cos(angle))*distance,
			Y: req.SourcePosition.Y + float32(math.Sin(angle))*distance,
			Z: req.SourcePosition.Z,
		},
		basenavigation.ProjectionOptions{
			PlanLayer: planLayer, MaxDistance: distance + ProjectionDistance,
			ComponentID: start.ComponentID, IsComponentConstrained: true,
		},
	)
	if err != nil {
		return req.SourcePosition, false, nil
	}
	return game.Vec3{
		X: candidate.Position.X,
		Y: candidate.Position.Y,
		Z: candidate.Position.Z,
	}, true, nil
}

// RandomTargetTeleportDestination mirrors NavigationUtils.GetRandomReachablePosition:
// sample around the target, but require a landing reachable by the casting actor.
func RandomTargetTeleportDestination(
	mesh *basenavigation.Mesh, random *sim.SimulatorRandom,
	source game.Vec3, req RandomTeleportRequest,
) (game.Vec3, bool, error) {
	if random == nil || req.FootprintRadius < 0 || req.MinimumDistance <= 0 ||
		req.NormalDistance < req.MinimumDistance ||
		req.NormalDistance > req.MaximumDistance {
		return game.Vec3{}, false, errors.New("target teleport input invalid")
	}
	if mesh == nil {
		return source, false, nil
	}
	for range 20 {
		angle := random.Float64() * 2 * math.Pi
		desired := game.Vec3{
			X: req.SourcePosition.X + float32(math.Cos(angle))*req.NormalDistance,
			Y: req.SourcePosition.Y + float32(math.Sin(angle))*req.NormalDistance,
			Z: req.SourcePosition.Z,
		}
		destination, isFound, err := reachableTeleportLanding(
			mesh, source, desired, req.FootprintRadius, float32(math.Sqrt(5*5+0.01)),
		)
		if err != nil {
			return game.Vec3{}, false, fmt.Errorf("targetLanding: %w", err)
		}
		if !isFound {
			continue
		}
		delta := destination.Sub(desired)
		// Native IsPositionReachable allows 0.01 squared horizontal error and
		// five units of vertical projection error; do not snap across an edge.
		if delta.X*delta.X+delta.Y*delta.Y >= 0.01 || math.Abs(float64(delta.Z)) > 5 {
			continue
		}
		return desired, true, nil
	}
	return source, false, nil
}

// RandomStealthMovementDestination samples the StealthAttack movement ring
// around the caster and accepts only a landing reachable from that caster.
func RandomStealthMovementDestination(
	mesh *basenavigation.Mesh, random *sim.SimulatorRandom,
	source, target game.Vec3, footprintRadius float32,
	actor basenavigation.ActorNavigation, isRetreating bool,
) (game.Vec3, bool, error) {
	if random == nil || footprintRadius < 0 {
		return game.Vec3{}, false, errors.New("stealth movement input invalid")
	}
	if mesh == nil {
		return source, false, nil
	}
	planLayer, isLayerFound := mesh.ActorLayer(max(footprintRadius, float32(0.1)), actor)
	if !isLayerFound {
		return source, false, nil
	}
	forward := math.Atan2(float64(target.Y-source.Y), float64(target.X-source.X))
	for range 3 {
		angle := (random.Float64()*90 - 45) * math.Pi / 180
		if isRetreating {
			angle += math.Pi
		}
		distance := 5 + random.Float64()*5
		desired := game.Vec3{
			X: source.X + float32(math.Cos(forward+angle)*distance),
			Y: source.Y + float32(math.Sin(forward+angle)*distance),
			Z: source.Z,
		}
		path, err := mesh.CreatePath(
			basenavigation.Vec3{X: source.X, Y: source.Y, Z: source.Z},
			basenavigation.Vec3{X: desired.X, Y: desired.Y, Z: desired.Z},
			basenavigation.PathOptions{
				ProjectionOptions: basenavigation.ProjectionOptions{
					PlanLayer: planLayer, MaxDistance: 12,
				},
				MaxVisitedPolygon: 2048,
			},
		)
		if err != nil {
			continue
		}
		destination := game.Vec3{
			X: path.Goal.Position.X, Y: path.Goal.Position.Y, Z: path.Goal.Position.Z,
		}
		delta := destination.Sub(desired)
		if delta.X*delta.X+delta.Y*delta.Y >= 0.01 || math.Abs(float64(delta.Z)) > 5 {
			continue
		}
		isProgressing := false
		for _, point := range path.Points {
			if point.X != source.X || point.Y != source.Y || point.Z != source.Z {
				isProgressing = true
				break
			}
		}
		if !isProgressing {
			continue
		}
		return destination, true, nil
	}
	return source, false, nil
}

func ConnectedTeleportDestination(
	mesh *basenavigation.Mesh,
	random *sim.SimulatorRandom,
	req ConnectedTeleportRequest,
) (game.Vec3, bool, error) {
	if random == nil || req.FootprintRadius < 0 || req.Radius <= 0 ||
		req.MinimumDistance < 0 || req.AttemptCount == 0 {
		return game.Vec3{}, false, errors.New("connected teleport input invalid")
	}
	if mesh == nil {
		return req.SourcePosition, false, nil
	}
	planLayer, isLayerFound := mesh.SelectFootprintLayer(req.FootprintRadius)
	if !isLayerFound {
		return req.SourcePosition, false, nil
	}
	start, err := mesh.Project(
		basenavigation.Vec3{
			X: req.SourcePosition.X,
			Y: req.SourcePosition.Y,
			Z: req.SourcePosition.Z,
		},
		basenavigation.ProjectionOptions{
			PlanLayer: planLayer, MaxDistance: ProjectionDistance,
		},
	)
	if err != nil {
		return req.SourcePosition, false, nil
	}
	options := basenavigation.ProjectionOptions{
		PlanLayer: planLayer, MaxDistance: ProjectionDistance,
		ComponentID: start.ComponentID, IsComponentConstrained: true,
	}
	for range req.AttemptCount {
		angle := random.Float64() * 2 * math.Pi
		candidate := game.Vec3{
			X: req.SourcePosition.X + float32(math.Cos(angle))*req.Radius,
			Y: req.SourcePosition.Y + float32(math.Sin(angle))*req.Radius,
			Z: req.SourcePosition.Z,
		}
		projection, projectionErr := mesh.Project(
			basenavigation.Vec3{
				X: candidate.X, Y: candidate.Y, Z: candidate.Z,
			},
			options,
		)
		if projectionErr != nil || !mesh.IsReachable(start, projection, planLayer) {
			continue
		}
		delta := candidate.Sub(req.SourcePosition)
		if delta.Length() <= req.MinimumDistance {
			continue
		}
		return candidate, true, nil
	}
	return req.SourcePosition, false, nil
}

func DirectMovementDestination(
	mesh *basenavigation.Mesh,
	source game.Vec3,
	desired game.Vec3,
	footprintRadius float32,
) (game.Vec3, bool, error) {
	if footprintRadius < 0 {
		return game.Vec3{}, false, errors.New("direct movement input invalid")
	}
	if mesh == nil {
		return source, false, nil
	}
	planLayer, isLayerFound := mesh.SelectFootprintLayer(footprintRadius)
	if !isLayerFound {
		return source, false, nil
	}
	path, err := mesh.CreatePath(
		basenavigation.Vec3{X: source.X, Y: source.Y, Z: source.Z},
		basenavigation.Vec3{X: desired.X, Y: desired.Y, Z: desired.Z},
		basenavigation.PathOptions{
			ProjectionOptions: basenavigation.ProjectionOptions{
				PlanLayer: planLayer, MaxDistance: ProjectionDistance,
			},
			MaxVisitedPolygon: 4096, IsDetourDisabled: true,
		},
	)
	if err != nil || len(path.Points) != 2 {
		return source, false, nil
	}
	return game.Vec3{
		X: path.Goal.Position.X,
		Y: path.Goal.Position.Y,
		Z: path.Goal.Position.Z,
	}, true, nil
}

// ReachableBlinkDestination follows build 103's FindBallRollPosition fallback
// for blocked ground casts without enabling traversal links.
func ReachableBlinkDestination(
	mesh *basenavigation.Mesh, source, desired game.Vec3, footprintRadius float32,
) (game.Vec3, bool, error) {
	landing, isFound, err := ReachableTeleportDestination(mesh, source, desired, footprintRadius)
	if err != nil {
		return source, false, fmt.Errorf("blinkPath: %w", err)
	}
	if isFound || mesh == nil {
		return landing, isFound, nil
	}
	distance := float64(desired.Sub(source).Length())
	if math.IsNaN(distance) || math.IsInf(distance, 0) {
		return source, false, nil
	}
	layer, isLayerFound := mesh.SelectFootprintLayer(footprintRadius)
	if !isLayerFound {
		return source, false, nil
	}
	options := basenavigation.ProjectionOptions{PlanLayer: layer, MaxDistance: ProjectionDistance}
	start, err := mesh.Project(basenavigation.Vec3(source), options)
	if err != nil {
		return source, false, nil
	}
	options.ComponentID = start.ComponentID
	options.IsComponentConstrained = true
	options.IsPlanar = true
	approach, err := partialMovementGoal(mesh, start, basenavigation.Vec3(desired), options)
	if err != nil {
		return source, false, fmt.Errorf("blinkApproach: %w", err)
	}
	if approach == start.Position {
		return source, false, nil
	}
	return game.Vec3(approach), true, nil
}

func ReachableTeleportDestination(
	mesh *basenavigation.Mesh,
	source game.Vec3,
	desired game.Vec3,
	footprintRadius float32,
) (game.Vec3, bool, error) {
	landing, isFound, err := reachableTeleportLanding(mesh, source, desired, footprintRadius, ProjectionDistance)
	if err != nil {
		return game.Vec3{}, false, fmt.Errorf("reachableLanding: %w", err)
	}
	return landing, isFound, nil
}

func reachableTeleportLanding(mesh *basenavigation.Mesh, source, desired game.Vec3, footprintRadius, maxDistance float32) (game.Vec3, bool, error) {
	if footprintRadius < 0 {
		return game.Vec3{}, false, errors.New("reachable teleport input invalid")
	}
	if mesh == nil {
		return source, false, nil
	}
	planLayer, isLayerFound := mesh.SelectFootprintLayer(footprintRadius)
	if !isLayerFound {
		return source, false, nil
	}
	path, err := mesh.CreatePath(
		basenavigation.Vec3{X: source.X, Y: source.Y, Z: source.Z},
		basenavigation.Vec3{X: desired.X, Y: desired.Y, Z: desired.Z},
		basenavigation.PathOptions{
			ProjectionOptions: basenavigation.ProjectionOptions{
				PlanLayer: planLayer, MaxDistance: maxDistance,
			},
			MaxVisitedPolygon: 4096,
		},
	)
	if err != nil {
		return source, false, nil
	}
	return game.Vec3{
		X: path.Goal.Position.X,
		Y: path.Goal.Position.Y,
		Z: path.Goal.Position.Z,
	}, true, nil
}
