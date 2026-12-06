package gameplay

import (
	"fmt"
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
	return e.campaignTunnelTransfer != nil && !e.campaignTunnelTransfer.route.IsTunnel &&
		!e.campaignTunnelTransfer.route.IsSecurity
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
	}
	controlPackets, err := e.refreshEnemyImmobilizedAttributes(now)
	if err != nil {
		return nil, fmt.Errorf("portalImmobilize: %w", err)
	}
	packets := append([][]byte{stopPacket}, controlPackets...)
	return append(packets, animationPacket), nil
}
