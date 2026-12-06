//go:build scenario

package gameplay

import (
	"errors"
	"fmt"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
	zonenavigation "github.com/darkspinnet/darkspin/server/zone/navigation"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// Scenario combat fixtures must start on their own installed footprint layer.
// Hero X+5 is only a requested nearby point, not evidence of NPC clearance.
func (e gameplayPendingRuntime) placeScenarioSpawnPlanLocked(
	requestID string, member gameplayPeerSession, plan zonenpc.SpawnPlan,
) (zonenpc.SpawnPlan, error) {
	if requestID == "" {
		return plan, nil
	}
	receipt, isFound := e.registry.spawnReceipts[requestID]
	if !isFound {
		return plan, errors.New("scenario spawn placement request unavailable")
	}
	// Explicit creator and fixture operations retain their own placement owner.
	if receipt.Owner != nil || receipt.IsFixture || receipt.IsSpoffitCrystal {
		return plan, nil
	}
	mesh := member.zone.Navigation()
	if mesh == nil {
		return plan, errors.New("scenario spawn navigation unavailable")
	}
	// Use the same asset-instance lookup as the live NPC navigation owner.
	// Programs.NavigationFootprintsByNoun is a different, full-filename key space.
	footprint, isFootprintFound := member.zone.DirectorDefinition().NavigationFootprintForAsset(plan.NounName)
	if !isFootprintFound {
		return plan, fmt.Errorf("scenario spawn installed navigation footprint unavailable for %q", plan.NounName)
	}
	scale := plan.PlacementScale
	if scale == 0 {
		scale = 1
	}
	radius, err := footprint.ActorRadius(scale)
	if err != nil {
		return plan, fmt.Errorf("placementRadius: %w", err)
	}
	// Match the NPC navigation owner's minimum radius and campaign/arena mode.
	radius = max(radius, float32(0.1))
	mode := uint8(0)
	if plan.IsArena {
		mode = uint8(game.ModeArena)
	}
	layer, isLayerFound := mesh.SelectFootprintLayer(radius, mode)
	if !isLayerFound {
		return plan, errors.New("scenario spawn footprint layer unavailable")
	}
	options := navigation.ProjectionOptions{
		PlanLayer: layer, MaxDistance: zonenavigation.ProjectionDistance,
	}
	anchor, err := mesh.Project(navigation.Vec3(member.playerPosition), options)
	if err != nil {
		return plan, fmt.Errorf("placementAnchor: %w", err)
	}
	options.ComponentID = anchor.ComponentID
	options.IsComponentConstrained = true
	projection, err := mesh.Project(navigation.Vec3(plan.Position), options)
	if err != nil {
		return plan, fmt.Errorf("placementPoint: %w", err)
	}
	requested := plan.Position
	plan.Position = game.Vec3(projection.Position)
	plan.NPCProfile.ActorFootprint = &footprint
	if e.logger != nil {
		e.logger.Printf("scenario_spawn_placement request=%s noun=%q layer=%d radius=%.6g component=%d requested=(%.6f,%.6f,%.6f) admitted=(%.6f,%.6f,%.6f) distance=%.6g",
			requestID, plan.NounName, layer, radius, projection.ComponentID,
			requested.X, requested.Y, requested.Z,
			plan.Position.X, plan.Position.Y, plan.Position.Z, projection.Distance)
	}
	return plan, nil
}
