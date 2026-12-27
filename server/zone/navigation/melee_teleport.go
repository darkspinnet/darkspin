package navigation

import (
	"errors"
	"fmt"
	"math"

	"github.com/darkspinnet/darkspin/server/game"
	basenavigation "github.com/darkspinnet/darkspin/server/navigation"
)

// RideLanding tries the near side first, then the build 103 melee search
// ring (0xa0cd66) before falling back to FindBallRollPosition.
func RideLanding(mesh *basenavigation.Mesh, source, target game.Vec3, footprintRadius, separation float32) (game.Vec3, bool, error) {
	landing, isFound, err := FindMeleePosition(mesh, source, target, footprintRadius, separation)
	if err != nil {
		return source, false, fmt.Errorf("rideApproach: %w", err)
	}
	if isFound {
		return landing, true, nil
	}
	landing, isFound, err = ReachableBlinkDestination(mesh, source, target, footprintRadius)
	if err != nil {
		return source, false, fmt.Errorf("rideFallback: %w", err)
	}
	return landing, isFound, nil
}

// FindMeleePosition searches the walkable ring from build 103's FindGoodMeleePosition.
func FindMeleePosition(mesh *basenavigation.Mesh, source, target game.Vec3, footprintRadius, separation float32) (game.Vec3, bool, error) {
	if mesh == nil {
		return source, false, nil
	}
	direction := source.Sub(target)
	heading := math.Atan2(float64(direction.Y), float64(direction.X))
	for index := 0; index < 8; index++ {
		angle := heading + float64(index)*math.Pi/4
		desired := target.Add(game.Vec3{X: separation * float32(math.Cos(angle)), Y: separation * float32(math.Sin(angle))})
		landing, isFound, err := ReachableTeleportDestination(mesh, source, desired, footprintRadius)
		if err != nil {
			return source, false, fmt.Errorf("meleeApproach: %w", err)
		}
		offset := landing.Sub(desired)
		if !isFound || offset.X*offset.X+offset.Y*offset.Y >= 0.01 || math.Abs(float64(offset.Z)) > 5 {
			continue
		}
		return landing, true, nil
	}
	return source, false, nil
}

// MeleeTeleportDestination resolves a selected target's authored position to
// a walkable contact point. A destructible's center can be inside its collider.
func MeleeTeleportDestination(
	mesh *basenavigation.Mesh, source game.Vec3, target game.Vec3,
	footprintRadius float32, strikeRange float32,
) (game.Vec3, bool, error) {
	if footprintRadius < 0 || strikeRange <= 0 {
		return game.Vec3{}, false, errors.New("melee teleport input invalid")
	}
	if mesh == nil {
		return source, false, nil
	}
	planLayer, isLayerFound := mesh.SelectFootprintLayer(footprintRadius)
	if !isLayerFound {
		return source, false, nil
	}
	// The blink may cross disconnected terrain. The source supplies only the
	// approach direction for contact with the target's collider.
	landing, err := mesh.ProjectInteractionTarget(
		basenavigation.Projection{Position: basenavigation.Vec3(source)},
		basenavigation.Vec3(target),
		basenavigation.ProjectionOptions{
			PlanLayer: planLayer, MaxDistance: strikeRange,
		},
	)
	if err != nil {
		return source, false, nil
	}
	return game.Vec3(landing.Position), true, nil
}
