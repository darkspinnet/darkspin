package gameplay

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
	"github.com/darkspinnet/darkspin/server/util"
	zonecontent "github.com/darkspinnet/darkspin/server/zone/content"
)

func attachArenaScenery(program zonecontent.Programs, mesh *navigation.Mesh, markers []game.CampaignDirectorMarker) (*navigation.Mesh, error) {
	if len(markers) == 0 {
		return mesh, nil
	}
	obstacles := make([]navigation.Obstacle, 0, len(markers))
	for _, marker := range markers {
		if !marker.IsCollisionEnabled {
			continue
		}
		footprint, isFound := program.NavigationFootprintsByNoun[util.HashID(marker.NounName)]
		if !isFound {
			return nil, fmt.Errorf("arena scenery bounds unavailable for %q", marker.NounName)
		}
		obstacle := footprint.PlacedSceneryObstacle(marker.MarkerID, marker.Position, marker.Rotation, marker.Scale)
		obstacles = append(obstacles, navigation.Obstacle{
			MarkerID: obstacle.MarkerID, Position: navigation.Vec3(obstacle.Position),
			Minimum: navigation.Vec3(obstacle.Minimum), Maximum: navigation.Vec3(obstacle.Maximum), Yaw: obstacle.Yaw, Rotation: navigation.Vec3(obstacle.Rotation),
			IsStaticProjectileBlocker: true,
		})
	}
	mesh, err := mesh.WithObstacles(obstacles)
	if err != nil {
		return nil, fmt.Errorf("sceneryObstacles: %w", err)
	}
	return mesh, nil
}
