package gameplay

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
	zonesecurity "github.com/darkspinnet/darkspin/server/zone/security"
)

// Build 103 9EC2E0 registers links for immediate TeleporterDefs whose
// destination marker resolves. Each supported direction keeps its own entry
// marker so the existing campaign observer commits the actual arrival.
func configureCampaignTeleportLinks(mesh *navigation.Mesh, director game.CampaignDirector) (*navigation.Mesh, error) {
	links := make([]navigation.TraversalLink, 0)
	for _, route := range director.TeleportRoutes() {
		definition, isFound := director.SelectedMarkerDefinition(route.MarkerID)
		if !isFound || definition.Teleporter == nil || definition.Teleporter.IsTriggerCreationDeferred {
			continue
		}
		link := navigation.TraversalLink{
			MarkerID: route.MarkerID, Source: navigation.Vec3(route.Source), Destination: navigation.Vec3(route.Destination),
			IsPlayerOnly: true, IsInitiallyEnabled: !route.IsSecurity,
		}
		volume := route.TriggerVolume
		switch {
		case route.IsSecurity || volume == nil:
			link.IsSphere = true
			link.SphereRadius = route.TriggerRadius
			if link.SphereRadius <= 0 {
				link.SphereRadius = zonesecurity.TriggerRadius
			}
		case volume.Shape == uint32(game.TriggerBox) || volume.Shape == uint32(game.TriggerSphere):
			link.Rotation = navigation.Vec3(route.Rotation)
			link.Offset = navigation.Vec3(volume.Offset)
			link.IsSphere = volume.Shape == uint32(game.TriggerSphere)
			link.BoxDimensions = navigation.Vec3(volume.BoxDimensions)
			link.SphereRadius = volume.SphereRadius
		default:
			continue
		}
		links = append(links, link)
	}
	configured, err := mesh.WithAdditionalTraversalLinks(links)
	if err != nil {
		return nil, fmt.Errorf("campaignTeleportLinks: %w", err)
	}
	return configured, nil
}
