package population

import (
	"fmt"
	"math"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
)

// MapArea identifies a route color within a navigation component. Component
// IDs match the web seeded map, not its display order after teleport sorting.
// Route colors approximate authored areas; they are not client boundaries.
type MapArea struct {
	Key             string
	Section         string
	ComponentID     uint32
	AnchorMarkerSet string
}

// MapAreaAt follows scripts/level/seeded_map.go and seeded_areas.go in the web
// repository: layer zero, projection distance twenty, and the closest XY
// marker belonging to a named A/B/C route set on the same component. Using
// world XY avoids making the diagnostic identity depend on PNG resolution.
func MapAreaAt(mesh *navigation.Mesh, director game.CampaignDirector, position game.Vec3) MapArea {
	if mesh == nil {
		return MapArea{}
	}
	options := navigation.ProjectionOptions{MaxDistance: 20}
	projection, err := mesh.ProjectTerrain(navigation.Vec3(position), options)
	if err != nil {
		// Missing walkable coverage is an expected absence of map context.
		return MapArea{}
	}
	// The web renders static terrain. Runtime fences and collision blockers
	// must not change which terrain component owns a diagnostic location.
	area := MapArea{ComponentID: projection.ComponentID}
	nearestDistance := float32(math.Inf(1))
	for _, markerSet := range director.MarkerSets {
		section := SectionLabel(Section(markerSet.Name))
		if section != "A" && section != "B" && section != "C" {
			continue
		}
		for _, marker := range markerSet.Markers {
			anchor, anchorErr := mesh.ProjectTerrain(navigation.Vec3(marker.Position), options)
			if anchorErr != nil {
				// The web map also omits markers outside projectable geometry.
				continue
			}
			if anchor.ComponentID != projection.ComponentID {
				continue
			}
			dx, dy := position.X-marker.Position.X, position.Y-marker.Position.Y
			distance := dx*dx + dy*dy
			if distance >= nearestDistance {
				continue
			}
			nearestDistance = distance
			area.Section = section
			area.AnchorMarkerSet = markerSet.Name
		}
	}
	if area.Section != "" {
		area.Key = fmt.Sprintf("%s.%d", area.Section, area.ComponentID)
	}
	return area
}
