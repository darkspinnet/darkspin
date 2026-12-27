package game

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/darkspinnet/darkspin/server/util"
)

type CampaignSceneryObstacle struct {
	MarkerID                    uint32
	Position                    Vec3
	Minimum                     Vec3
	Maximum                     Vec3
	Yaw                         float32
	Rotation                    Vec3
	IsBoundaryProjectionEnabled bool
	IsStaticProjectileBlocker   bool
	IsNavigationOnly            bool
	IsInitiallyDisabled         bool
}

// SceneryObstacles projects selected static collision placements.
// Visual scenery with physicsType0 is deliberately excluded: maps author
// separate PHYS objects for irregular machinery rather than blocking its AABB.
func (e CampaignDirector) SceneryObstacles() ([]CampaignSceneryObstacle, error) {
	if !e.IsInitialLayoutSelected {
		return nil, errors.New("scenery layout unavailable")
	}
	obstacles := make([]CampaignSceneryObstacle, 0)
	for _, set := range e.MarkerSets {
		for _, definition := range set.Definitions {
			// This static noun uses CloseDoor's collision/GFX fallback rather
			// than a door component. The horde owns its dynamic lifetime.
			if strings.EqualFold(definition.NounName, "TestDoor_design_blockin_horde_open.Noun") {
				continue
			}
			stem := strings.TrimSuffix(strings.ToLower(definition.NounName), ".noun")
			isPlacedDoor := e.isPlacedDoorNoun(definition.NounName)
			if (!definition.IsCollisionEnabled && !isPlacedDoor) || !e.StaticBlockersByInstance[util.HashID(stem)] {
				continue
			}
			obstacle, err := e.placedObstacle(definition.MarkerID, definition.NounName,
				definition.Position, definition.Rotation, definition.Scale)
			if err != nil {
				return nil, fmt.Errorf("sceneryObstacle: %w", err)
			}
			obstacle.IsStaticProjectileBlocker = !isPlacedDoor && !definition.IsInteractable
			obstacle.IsInitiallyDisabled = !definition.IsCollisionEnabled
			obstacle.IsBoundaryProjectionEnabled = strings.EqualFold(e.Level, "nocturna_1") &&
				strings.EqualFold(definition.NounName, "PHYS_design_object_block_3x3.Noun")
			obstacles = append(obstacles, obstacle)
		}
	}
	return obstacles, nil
}

// DestructibleObstacles projects the selected fixtures that the server will
// own as combatants. Their hitboxes remain in the combat collision system.
func (e CampaignDirector) DestructibleObstacles(markers []CampaignDirectorMarker) ([]CampaignSceneryObstacle, error) {
	obstacles := make([]CampaignSceneryObstacle, 0)
	for _, marker := range markers {
		if !marker.IsCollisionEnabled || !e.IsDestructibleNavigationBlocker(marker.NounName) {
			continue
		}
		obstacle, err := e.placedObstacle(marker.MarkerID, marker.NounName,
			marker.Position, marker.Rotation, marker.Scale)
		if err != nil {
			return nil, fmt.Errorf("destructibleObstacle: %w", err)
		}
		obstacle.IsNavigationOnly = true
		obstacles = append(obstacles, obstacle)
	}
	return obstacles, nil
}

func (e CampaignDirector) IsDestructibleNavigationBlocker(nounName string) bool {
	stem := strings.TrimSuffix(strings.ToLower(nounName), ".noun")
	return e.DestructibleBlockersByInstance[util.HashID(stem)]
}

func (e CampaignDirector) placedObstacle(
	markerID uint32, nounName string, position, rotation Vec3, scale float32,
) (CampaignSceneryObstacle, error) {
	footprint, isFound := e.NavigationFootprintForAsset(nounName)
	if !isFound {
		return CampaignSceneryObstacle{}, fmt.Errorf("sceneryBounds[%d]: noun unavailable", markerID)
	}
	return footprint.PlacedSceneryObstacle(markerID, position, rotation, scale), nil
}

func (e NavigationFootprint) PlacedSceneryObstacle(markerID uint32, position, rotation Vec3, scale float32) CampaignSceneryObstacle {
	minimum, maximum := e.Minimum, e.Maximum
	if e.SizeClass == 0 {
		minimum, maximum = minimum.Scale(scale), maximum.Scale(scale)
	} else {
		// Native preset ObjectExtents are full, unscaled dimensions.
		minimum, maximum = e.Extents.Scale(-0.5), e.Extents.Scale(0.5)
	}
	// Build 103 9D88A0 adds the scaled bounds center in world space. The
	// navigation obstacle uses only the planar rotation of the object's quaternion.
	center := minimum.Add(maximum).Scale(0.5)
	halfSize := maximum.Sub(minimum).Scale(0.5)
	return CampaignSceneryObstacle{
		MarkerID: markerID, Position: position.Add(center),
		Minimum: halfSize.Scale(-1), Maximum: halfSize, Yaw: campaignSceneryYaw(rotation), Rotation: rotation,
	}
}

// Build 103 5389B0 constructs Rz*Ry*Rx; navigation keeps only Z/W,
// including for tilted objects. Preserve the resulting heading rather than
// using the authored Z angle or dropping those placements entirely.
func campaignSceneryYaw(rotation Vec3) float32 {
	// Preserve 9D1DF0/5389B0's float32 stages. Near an upside-down
	// rotation Z/W can both approach zero; computing in float64 first
	// changes the normalized heading substantially for shipped rock piles.
	const tau = float32(2 * math.Pi)
	const degreeScale = float32(1.0 / 360)
	x := float32(rotation.X*tau) * degreeScale
	y := float32(rotation.Y*tau) * degreeScale
	z := float32(rotation.Z*tau) * degreeScale
	sineX, cosineX := math.Sincos(float64(x) * 0.5)
	sineY, cosineY := math.Sincos(float64(y) * 0.5)
	sineZ, cosineZ := math.Sincos(float64(z) * 0.5)
	sx, cx := float32(sineX), float32(cosineX)
	sy, cy := float32(sineY), float32(cosineY)
	sz, cz := float32(sineZ), float32(cosineZ)
	quaternionZ := float32(float32(sz*cx)*cy) - float32(float32(cz*sx)*sy)
	quaternionW := float32(float32(sz*sx)*sy) + float32(float32(cz*cx)*cy)
	return float32(2 * math.Atan2(float64(quaternionZ), float64(quaternionW)) * 180 / math.Pi)
}
