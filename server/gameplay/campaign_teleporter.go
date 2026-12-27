package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	actionraknet "github.com/darkspinnet/darkspin/server/zone/action/raknet103"
	zonesecurity "github.com/darkspinnet/darkspin/server/zone/security"
	securityraknet "github.com/darkspinnet/darkspin/server/zone/security/raknet103"
)

func (e *gameplayPeerSession) observeCampaignTunnel(
	previous game.Vec3, current game.Vec3, orientation raknet.Quaternion,
	timestamp uint64, now time.Time,
) ([][]byte, game.CampaignTeleportRoute, bool, error) {
	// Server bots follow the human crossing. They have no client poll to
	// finish a portal or tunnel hold started by their own movement.
	if e == nil || e.binding.IsServerBot || e.binding.Mode != game.ModeChain || e.zone == nil ||
		e.zone.Security() == nil {
		return nil, game.CampaignTeleportRoute{}, false, nil
	}
	statePackets, err := e.syncCampaignTeleporterStates()
	if err != nil {
		return nil, game.CampaignTeleportRoute{}, false,
			fmt.Errorf("campaignTunnelState: %w", err)
	}
	routes := e.zone.DirectorDefinition().TeleportRoutes()
	transferRoutes := routes
	isTunnelReady := e.campaignTunnelTransfer != nil
	if isTunnelReady {
		if e.isCampaignPortalTransferActive() || now.Before(e.campaignTunnelTransfer.readyAt) {
			return statePackets, game.CampaignTeleportRoute{}, false, nil
		}
		transferRoutes = []game.CampaignTeleportRoute{e.campaignTunnelTransfer.route}
	}
	exitRoute := e.campaignTunnelExitRoute
	footprintRadius := e.deployedCampaignActorFootprintRadius()
	if exitRoute != nil && !isCampaignTeleportRouteContact(current, current, *exitRoute, footprintRadius) {
		e.campaignTunnelExitRoute = nil
	}
	for _, route := range transferRoutes {
		if exitRoute != nil && route.MarkerID == exitRoute.MarkerID {
			continue
		}
		teleport := zonesecurity.Teleport{
			Source: route.Source, Destination: route.Destination,
			IsBoss: route.IsBoss,
		}
		if route.IsSecurity && (e.campaignTeleporterTransitions[route.MarkerID] != nil ||
			zonesecurity.HasThreat(teleport, e.zone.SecurityThreats())) {
			continue
		}
		if !isTunnelReady && !isCampaignTeleportRouteContact(previous, current, route, footprintRadius) {
			continue
		}
		if route.IsTunnel && !isTunnelReady {
			entryPackets, entryErr := e.beginCampaignTunnel(route, current, orientation, now)
			if entryErr != nil {
				return nil, game.CampaignTeleportRoute{}, false, fmt.Errorf("tunnelEntry: %w", entryErr)
			}
			return append(statePackets, entryPackets...), game.CampaignTeleportRoute{}, false, nil
		}
		if !route.IsTunnel && !isTunnelReady {
			entryPackets, entryErr := e.beginCampaignPortal(route, timestamp, now)
			if entryErr != nil {
				return nil, game.CampaignTeleportRoute{}, false, fmt.Errorf("portalEntry: %w", entryErr)
			}
			return append(statePackets, entryPackets...), game.CampaignTeleportRoute{}, false, nil
		}
		packets, err := campaignTeleportPackets(e.deployedObjectID, route, orientation, timestamp)
		if err != nil {
			return nil, game.CampaignTeleportRoute{}, false,
				fmt.Errorf("campaignTunnelMarshal: %w", err)
		}
		if isTunnelReady && route.IsTunnel {
			exitPacket, exitErr := e.campaignTunnelEvent("PlayerExitedTunnel")
			if exitErr != nil {
				return nil, game.CampaignTeleportRoute{}, false, fmt.Errorf("tunnelExit: %w", exitErr)
			}
			packets = append(packets, exitPacket)
		}
		destination := raknet.Vector3{
			X: route.Destination.X, Y: route.Destination.Y, Z: route.Destination.Z,
		}
		err = e.teleportPlayer(now, destination)
		if err != nil {
			return nil, game.CampaignTeleportRoute{}, false,
				fmt.Errorf("campaignTunnelMove: %w", err)
		}
		companionPackets, err := e.teleportOwnedCompanions(
			game.Vec3(destination),
			game.Quaternion{
				X: orientation.X, Y: orientation.Y,
				Z: orientation.Z, W: orientation.W,
			},
		)
		if err != nil {
			return nil, game.CampaignTeleportRoute{}, false,
				fmt.Errorf("campaignTunnelCompanion: %w", err)
		}
		destinationStatePackets, err := e.syncCampaignTeleporterStates()
		if err != nil {
			return nil, game.CampaignTeleportRoute{}, false,
				fmt.Errorf("campaignTunnelDestinationState: %w", err)
		}
		e.campaignTunnelExitRoute = campaignTunnelExitRoute(routes, route, footprintRadius)
		packets = append(packets, companionPackets...)
		packets = append(packets, destinationStatePackets...)
		e.campaignTunnelTransfer = nil
		if isTunnelReady && route.IsTunnel {
			swapPacket, swapErr := e.tunnelSwapAttribute(now)
			if swapErr != nil {
				return nil, game.CampaignTeleportRoute{}, false, fmt.Errorf("exitSwap: %w", swapErr)
			}
			packets = append(packets, swapPacket)
		}
		return append(statePackets, packets...), route, true, nil
	}
	return statePackets, game.CampaignTeleportRoute{}, false, nil
}

func (e *gameplayPeerSession) campaignTeleporterInitialState() ([][]byte, error) {
	if e == nil || e.binding.Mode != game.ModeChain || e.zone == nil ||
		e.zone.Security() == nil {
		return nil, nil
	}
	packets, err := e.retireSecurityTeleporters()
	if err != nil {
		return nil, fmt.Errorf("campaignSecurityRetire: %w", err)
	}
	previousStates := e.campaignTeleporterStates
	e.campaignTeleporterTransitions = nil
	e.campaignTeleporterStates = make(map[uint32]bool)
	threats := e.zone.SecurityThreats()
	routes := e.zone.DirectorDefinition().TeleportRoutes()
	for _, route := range routes {
		if !route.IsSecurity || route.MarkerID == 0 {
			continue
		}
		teleport := zonesecurity.Teleport{
			Source: route.Source, Destination: route.Destination,
			IsBoss: route.IsBoss,
		}
		objectID, err := e.teleporterAnchorObjectID(route.MarkerID)
		if err != nil {
			return nil, fmt.Errorf("campaignInitialOwner: %w", err)
		}
		anchorPacket, err := securityraknet.AnchorWithTransform(objectID, teleport,
			raknet.Vector3{X: route.Rotation.X, Y: route.Rotation.Y, Z: route.Rotation.Z}, route.Scale)
		if err != nil {
			return nil, fmt.Errorf("campaignInitialAnchor: %w", err)
		}
		isActive := previousStates[route.MarkerID] &&
			isCampaignTeleporterLinkActive(route, routes, threats)
		statePackets, err := securityraknet.State(objectID, teleport, isActive, false)
		if err != nil {
			return nil, fmt.Errorf("campaignTeleporterInitial[%d]: %w", route.MarkerID, err)
		}
		e.campaignTeleporterStates[route.MarkerID] = isActive
		packets = append(packets, anchorPacket)
		packets = append(packets, statePackets...)
	}
	return packets, nil
}

func (e *gameplayPeerSession) syncCampaignTeleporterStates() ([][]byte, error) {
	if e == nil || e.binding.Mode != game.ModeChain || e.zone == nil ||
		e.zone.Security() == nil {
		return nil, nil
	}
	if e.campaignTeleporterStates == nil {
		e.campaignTeleporterStates = make(map[uint32]bool)
	}
	threats := e.zone.SecurityThreats()
	routes := e.zone.DirectorDefinition().TeleportRoutes()
	packets := make([][]byte, 0)
	for _, route := range routes {
		if !route.IsSecurity || route.MarkerID == 0 {
			continue
		}
		teleport := zonesecurity.Teleport{
			Source: route.Source, Destination: route.Destination,
			IsBoss: route.IsBoss,
		}
		previousState, isPresented := e.campaignTeleporterStates[route.MarkerID]
		isActive := isCampaignTeleporterLinkActive(route, routes, threats)
		e.zone.Navigation().SetTraversalLinkEnabled(route.MarkerID, isActive)
		if isPresented && previousState == isActive {
			continue
		}
		objectID, isFound := e.zone.Security().AnchorObjectID(route.MarkerID)
		if !isFound {
			// A peer must receive its owner baseline before slot updates.
			continue
		}
		statePackets, err := e.beginCampaignTeleporterTransition(route.MarkerID, objectID, teleport, isActive)
		if err != nil {
			return nil, fmt.Errorf("campaignTeleporterState[%d]: %w", route.MarkerID, err)
		}
		e.campaignTeleporterStates[route.MarkerID] = isActive
		packets = append(packets, statePackets...)
	}
	return packets, nil
}

func isCampaignTeleporterLinkActive(
	route game.CampaignTeleportRoute, routes []game.CampaignTeleportRoute,
	threats []zonesecurity.Threat,
) bool {
	teleport := zonesecurity.Teleport{
		Source: route.Source, Destination: route.Destination, IsBoss: route.IsBoss,
	}
	return !zonesecurity.HasThreat(teleport, threats)
}

func campaignTeleportPackets(
	objectID uint32, route game.CampaignTeleportRoute, orientation raknet.Quaternion,
	timestamp uint64,
) ([][]byte, error) {
	packets, err := actionraknet.Teleport(actionraknet.TeleportRequest{
		ObjectID: objectID,
		Position: route.Destination,
		Orientation: game.Quaternion{
			X: orientation.X, Y: orientation.Y,
			Z: orientation.Z, W: orientation.W,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("campaignTeleport: %w", err)
	}
	if !route.IsTunnel {
		arrivalPacket, arrivalErr := campaignPortalAnimation(objectID, "character_teleport_in", timestamp)
		if arrivalErr != nil {
			return nil, fmt.Errorf("portalArrival: %w", arrivalErr)
		}
		packets = append(packets, arrivalPacket)
	}
	return packets, nil
}

func isCampaignTunnelContact(
	previous game.Vec3, current game.Vec3, source game.Vec3,
	triggerRadius float32, footprintRadius float32,
) bool {
	return zonesecurity.IsInsideTrigger(previous, current, source, triggerRadius, footprintRadius)
}

func isCampaignTeleportRouteContact(
	previous game.Vec3, current game.Vec3, route game.CampaignTeleportRoute, footprintRadius float32,
) bool {
	if !route.IsSecurity && route.TriggerVolume != nil {
		return route.CrossesTrigger(previous, current, footprintRadius)
	}
	return isCampaignTunnelContact(previous, current, route.Source, route.TriggerRadius, footprintRadius)
}

func campaignTunnelExitRoute(
	routes []game.CampaignTeleportRoute, departure game.CampaignTeleportRoute,
	footprintRadius float32,
) *game.CampaignTeleportRoute {
	// Suppress only a portal whose actual trigger already overlaps the arrival.
	for _, route := range routes {
		if route.MarkerID != departure.MarkerID && isCampaignTeleportRouteContact(
			departure.Destination, departure.Destination, route, footprintRadius,
		) {
			return &route
		}
	}
	return nil
}
