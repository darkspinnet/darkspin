package gameplay

import (
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	zonenavigation "github.com/darkspinnet/darkspin/server/zone/navigation"
)

// Build-103 Modifier_Teleporter (chunk 349) stops the entrant, plays the
// departure for 0.5 seconds, relocates, then plays the arrival for 0.5 seconds.
const campaignPortalAnimationDuration = 500 * time.Millisecond

func (e gameplayPeerSession) isCampaignPortalTransferActive() bool {
	return e.campaignTunnelTransfer != nil && !e.campaignTunnelTransfer.route.IsTunnel
}

func campaignPortalAnimation(objectID uint32, animationName string, timestamp uint64) ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.SetAnimationStateMessage{
		ObjectID: objectID, State: util.HashID(animationName), Timestamp: timestamp, Scale: 1,
	})
	if err != nil {
		return nil, fmt.Errorf("portalAnimation: %w", err)
	}
	return packet, nil
}

func (e *gameplayPeerSession) beginCampaignPortal(route game.CampaignTeleportRoute, timestamp uint64, now time.Time) ([][]byte, error) {
	err := zonenavigation.ValidateTeleport(e.zone.Navigation(), route.Destination, e.deployedCampaignNavigationRadius())
	if err != nil {
		return nil, fmt.Errorf("portalDestination: %w", err)
	}
	err = e.stopPlayerMovement(now)
	if err != nil {
		return nil, fmt.Errorf("portalMotion: %w", err)
	}
	stopPacket, err := raknet.MarshalApplication(raknet.ObjectPlayerMoveMessage{
		ObjectID: e.deployedObjectID, GoalFlags: 0x20, GoalPosition: e.playerPosition,
	})
	if err != nil {
		return nil, fmt.Errorf("portalStop: %w", err)
	}
	animationPacket, err := campaignPortalAnimation(e.deployedObjectID, "character_teleport_out", timestamp)
	if err != nil {
		return nil, fmt.Errorf("portalDeparture: %w", err)
	}
	e.campaignTunnelTransfer = &campaignTunnelTransfer{
		route: route, readyAt: now.Add(campaignPortalAnimationDuration), objectID: e.deployedObjectID,
		sourceTime: timestamp,
	}
	controlPackets, err := e.refreshEnemyImmobilizedAttributes(now)
	if err != nil {
		e.campaignTunnelTransfer = nil
		return nil, fmt.Errorf("portalImmobilize: %w", err)
	}
	packets := append([][]byte{stopPacket}, controlPackets...)
	return append(packets, animationPacket), nil
}

func (e *gameplayPeerSession) advanceCampaignPortal(now time.Time, orientation raknet.Quaternion) ([][]byte, game.CampaignTeleportRoute, bool, error) {
	transfer := e.campaignTunnelTransfer
	if transfer == nil || now.Before(transfer.readyAt) {
		return nil, game.CampaignTeleportRoute{}, false, nil
	}
	route := transfer.route
	if transfer.isArrivalPending {
		e.campaignTunnelTransfer = nil
		packets, err := e.refreshEnemyImmobilizedAttributes(now)
		if err != nil {
			return nil, route, false, fmt.Errorf("portalRelease: %w", err)
		}
		return packets, route, false, nil
	}
	rotation := game.Quaternion{X: orientation.X, Y: orientation.Y, Z: orientation.Z, W: orientation.W}
	arrivalTime := transfer.sourceTime + uint64(campaignPortalAnimationDuration/time.Millisecond)
	packets, err := campaignTeleportPackets(transfer.objectID, route, orientation, arrivalTime)
	if err != nil {
		return nil, route, false, fmt.Errorf("portalRelocation: %w", err)
	}
	err = e.teleportPlayer(now, raknet.Vector3(route.Destination))
	if err != nil {
		e.campaignTunnelTransfer = nil
		controls, releaseErr := e.refreshEnemyImmobilizedAttributes(now)
		if releaseErr != nil {
			return nil, route, false, fmt.Errorf("portalCancel: %w", errors.Join(err, releaseErr))
		}
		log.Printf("RakNet portal destination unavailable user=%d marker=%d: %v", e.binding.UserID, route.MarkerID, err)
		return controls, route, false, nil
	}
	transfer.isArrivalPending = true
	transfer.readyAt = now.Add(campaignPortalAnimationDuration)
	if transfer.securityRoute != 0 {
		advanceErr := e.zone.Security().Advance(transfer.securityRoute - 1)
		if advanceErr != nil {
			log.Printf("RakNet security route advance user=%d route=%d: %v", e.binding.UserID, transfer.securityRoute-1, advanceErr)
		}
	}
	if e.binding.Mode == game.ModeTutorial {
		e.isTutorialTeleporterUsed = true
	} else {
		exitSource, exitRadius, isExitFound := campaignTunnelExitTrigger(
			e.zone.DirectorDefinition().TeleportRoutes(), route, e.deployedCampaignActorFootprintRadius())
		if isExitFound {
			e.campaignTunnelExitSource = exitSource
			e.campaignTunnelExitRadius = exitRadius
			e.isCampaignTunnelExitPending = true
		}
	}
	poseErr := e.syncZoneHeroPose()
	if poseErr != nil {
		log.Printf("RakNet portal arrival pose user=%d: %v", e.binding.UserID, poseErr)
	}
	companions, companionErr := e.teleportOwnedCompanions(route.Destination, rotation)
	if companionErr != nil {
		log.Printf("RakNet portal companion arrival user=%d marker=%d: %v", e.binding.UserID, route.MarkerID, companionErr)
	}
	return append(packets, companions...), route, true, nil
}
