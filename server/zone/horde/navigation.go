package horde

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
	"github.com/darkspinnet/darkspin/server/util"
)

// ConfigureNavigation installs dormant authored colliders before actor
// navigation is configured. Admission and completion own their shared lifetime.
func (e *Session) ConfigureNavigation(director game.CampaignDirector, mesh *navigation.Mesh) (*navigation.Mesh, error) {
	if e == nil {
		return nil, errors.New("horde navigation unavailable")
	}
	if mesh == nil {
		return nil, nil
	}
	sets, err := director.HordeNavigationObstacles()
	if err != nil {
		return nil, fmt.Errorf("navigationBoxes: %w", err)
	}
	obstacles := make([]navigation.Obstacle, 0)
	barrierMarkerIDs := make([]uint32, 0)
	markerSetNames := make([]string, 0, len(sets))
	for markerSetName := range sets {
		markerSetNames = append(markerSetNames, markerSetName)
	}
	slices.Sort(markerSetNames)
	for _, markerSetName := range markerSetNames {
		boxes := sets[markerSetName]
		for _, box := range boxes {
			obstacles = append(obstacles, navigation.Obstacle{
				HordeMarkerSet: markerSetName,
				MarkerID:       box.MarkerID, Position: navigation.Vec3(box.Position),
				Minimum: navigation.Vec3(box.Minimum), Maximum: navigation.Vec3(box.Maximum),
				Yaw: box.Yaw, IsInitiallyDisabled: true, IsBoundaryProjectionEnabled: true,
			})
			barrierMarkerIDs = append(barrierMarkerIDs, box.MarkerID)
		}
	}
	configured, err := mesh.WithAdditionalObstacles(obstacles)
	if err != nil {
		return nil, fmt.Errorf("navigationInstall: %w", err)
	}
	links := make([]navigation.TraversalLink, 0)
	linkMarkerIDs := make([]uint32, 0)
	for _, set := range director.MarkerSets {
		for _, marker := range set.Markers {
			link, isFound := selectedGateLink(director, set.Name, marker)
			if !isFound {
				continue
			}
			volume := link.Route.TriggerVolume
			if volume.Shape != uint32(game.TriggerBox) && volume.Shape != uint32(game.TriggerSphere) {
				return nil, fmt.Errorf("navigationTrigger[%d]: unsupported shape", marker.MarkerID)
			}
			links = append(links, navigation.TraversalLink{
				HordeMarkerSet: set.Name,
				MarkerID:       marker.MarkerID, Source: navigation.Vec3(link.Route.Source),
				Destination: navigation.Vec3(link.Route.Destination), Rotation: navigation.Vec3(link.Route.Rotation),
				Offset: navigation.Vec3(volume.Offset), BoxDimensions: navigation.Vec3(volume.BoxDimensions),
				SphereRadius: volume.SphereRadius, IsSphere: volume.Shape == uint32(game.TriggerSphere),
				IsHordeGate: true,
			})
			linkMarkerIDs = append(linkMarkerIDs, marker.MarkerID)
		}
	}
	configured, err = configured.WithAdditionalTraversalLinks(links)
	if err != nil {
		return nil, fmt.Errorf("navigationLinks: %w", err)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.navigationMesh = configured
	e.barrierMarkerIDs = barrierMarkerIDs
	e.linkMarkerIDs = linkMarkerIDs
	e.setNavigationEnabled(e.areGatesActive())
	return configured, nil
}

func (e *Session) setNavigationEnabled(isEnabled bool) {
	for _, markerID := range e.barrierMarkerIDs {
		e.navigationMesh.SetObstacleEnabled(markerID, isEnabled)
	}
	for _, markerID := range e.linkMarkerIDs {
		e.navigationMesh.SetTraversalLinkEnabled(markerID, isEnabled)
	}
}

// areGatesActive is read under the encounter lock.
func (e *Session) areGatesActive() bool {
	for _, encounter := range e.encountersByMarkerSet {
		if encounter.isGateActive {
			return true
		}
	}
	return false
}

type GateLink struct {
	MarkerSetName string
	Route         game.CampaignTeleportRoute
}

// GateLinks follows build-103 ActivateHordeGateTeleporter: a selected trigger
// placement creates one ordered link to its selected destination. The active
// encounter owns both this link and its associated fence collider lifetime.
func (e *Session) GateLinks(director game.CampaignDirector) []GateLink {
	if e == nil {
		return nil
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	if !e.areGatesActive() {
		return nil
	}
	links := make([]GateLink, 0)
	for _, set := range director.MarkerSets {
		for _, marker := range set.Markers {
			link, isFound := selectedGateLink(director, set.Name, marker)
			if !isFound {
				continue
			}
			links = append(links, link)
		}
	}
	return links
}

func selectedGateLink(director game.CampaignDirector, markerSetName string, marker game.CampaignDirectorMarker) (GateLink, bool) {
	if !strings.EqualFold(marker.NounName, "HordeGateTeleporter.Noun") ||
		!marker.EventListener.Handles("horde triggered", "ActivateHordeGateTeleporter") ||
		!marker.EventListener.Handles("horde complete", "DeactivateHordeGateTeleporter") {
		return GateLink{}, false
	}
	definition, isFound := director.SelectedMarkerDefinition(marker.MarkerID)
	if !isFound ||
		definition.Teleporter == nil || definition.Teleporter.TriggerVolume == nil ||
		definition.Teleporter.TriggerVolume.OnEnterHash != util.HashID("HordeGateTeleporter_OnEnter") {
		return GateLink{}, false
	}
	destination, isFound := director.TeleportDestination(definition.MarkerID)
	if !isFound {
		return GateLink{}, false
	}
	return GateLink{MarkerSetName: markerSetName, Route: game.CampaignTeleportRoute{
		MarkerID: definition.MarkerID, DestinationMarkerID: definition.Teleporter.DestinationMarkerID,
		Source: definition.Position, Destination: destination, Rotation: definition.Rotation,
		TriggerVolume: definition.Teleporter.TriggerVolume,
	}}, true
}
