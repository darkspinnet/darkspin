package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	zonesecurity "github.com/darkspinnet/darkspin/server/zone/security"
	securityraknet "github.com/darkspinnet/darkspin/server/zone/security/raknet103"
)

const tutorialBossTeleporterSourceID = uint32(28)

var tutorialBossTeleport = zonesecurity.Teleport{
	Source:      game.Vec3{X: 260.83334, Y: 232.78407, Z: 20.16802},
	Destination: game.Vec3{X: -347.57553, Y: -224.60829, Z: 10.08803},
	IsBoss:      true,
}

// Build-103 Darkspore_Tutorial_cryos_1_design.Markerset, marker 495984414.
// Keep the server-owned anchor aligned with the installed portal placement.
var tutorialBossTeleporterRotation = raknet.Vector3{
	X: -0.0000004281176, Y: -0.000001772168, Z: 35.049183,
}

func (e *gameplayPeerSession) tutorialTeleporterInitialState() ([][]byte, error) {
	if e == nil || e.binding.Mode != game.ModeTutorial || e.zone == nil ||
		e.zone.Security() == nil {
		return nil, nil
	}
	isActive := e.isTutorialTeleporterActive &&
		!hasTutorialTeleporterThreat(e.zone.SecurityThreats())
	objectID, err := e.teleporterAnchorObjectID(tutorialBossTeleporterSourceID)
	if err != nil {
		return nil, fmt.Errorf("tutorialAnchorOwner: %w", err)
	}
	anchorPacket, err := securityraknet.AnchorWithRotation(objectID, tutorialBossTeleport, tutorialBossTeleporterRotation)
	if err != nil {
		return nil, fmt.Errorf("tutorialAnchor: %w", err)
	}
	packets, err := securityraknet.State(
		objectID, tutorialBossTeleport,
		isActive, false,
	)
	if err != nil {
		return nil, fmt.Errorf("tutorialTeleporterState: %w", err)
	}
	e.isTutorialTeleporterActive = isActive
	delete(e.campaignTeleporterTransitions, tutorialBossTeleporterSourceID)
	return append([][]byte{anchorPacket}, packets...), nil
}

func (e *gameplayPeerSession) activateTutorialTeleporter() ([][]byte, error) {
	if e == nil || e.binding.Mode != game.ModeTutorial || e.zone == nil ||
		e.zone.Security() == nil {
		return nil, nil
	}
	isActive := !hasTutorialTeleporterThreat(e.zone.SecurityThreats())
	if e.isTutorialTeleporterActive == isActive && !e.isTutorialTeleporterPresentationPending {
		return nil, nil
	}
	objectID, isFound := e.zone.Security().AnchorObjectID(tutorialBossTeleporterSourceID)
	if !isFound {
		return nil, nil
	}
	packets, err := e.beginCampaignTeleporterTransition(tutorialBossTeleporterSourceID, objectID, tutorialBossTeleport, isActive)
	if err != nil {
		return nil, fmt.Errorf("tutorialTeleporterActivate: %w", err)
	}
	e.isTutorialTeleporterActive = isActive
	if e.campaignTeleporterStates == nil {
		e.campaignTeleporterStates = make(map[uint32]bool)
	}
	e.campaignTeleporterStates[tutorialBossTeleporterSourceID] = isActive
	e.isTutorialTeleporterPresentationPending = false
	return packets, nil
}

func (e *gameplayPeerSession) observeTutorialTeleporter(
	previous game.Vec3, current game.Vec3,
	timestamp uint64, now time.Time,
) ([][]byte, bool, error) {
	packets, err := e.activateTutorialTeleporter()
	if err != nil {
		return nil, false, fmt.Errorf("tutorialTeleporterObserve: %w", err)
	}
	if e.campaignTunnelTransfer != nil || !e.isTutorialTeleporterActive || e.isTutorialTeleporterUsed ||
		e.campaignTeleporterTransitions[tutorialBossTeleporterSourceID] != nil ||
		!isTutorialTeleporterContact(previous, current, e.deployedCampaignActorFootprintRadius()) {
		return packets, false, nil
	}
	isAccepted, err := e.admitTutorialTeleporter()
	if err != nil {
		return nil, false, fmt.Errorf("tutorialTeleporterAdmission: %w", err)
	}
	if !isAccepted {
		return packets, false, nil
	}
	teleportPackets, err := e.beginCampaignPortal(game.CampaignTeleportRoute{
		MarkerID: tutorialBossTeleporterSourceID,
		Source:   tutorialBossTeleport.Source, Destination: tutorialBossTeleport.Destination,
		IsSecurity: true, IsBoss: true,
	}, timestamp, now)
	if err != nil {
		return nil, false, fmt.Errorf("tutorialTeleporterStart: %w", err)
	}
	return append(packets, teleportPackets...), true, nil
}

func hasTutorialTeleporterThreat(threats []zonesecurity.Threat) bool {
	return zonesecurity.HasThreat(tutorialBossTeleport, threats)
}

func isTutorialTeleporterContact(
	previous game.Vec3, current game.Vec3, footprintRadius float32,
) bool {
	return zonesecurity.IsInsideTrigger(
		previous, current, tutorialBossTeleport.Source, zonesecurity.TriggerRadius, footprintRadius,
	)
}
