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
	packets, err := securityraknet.State(
		objectID, tutorialBossTeleport, isActive, isActive,
	)
	if err != nil {
		return nil, fmt.Errorf("tutorialTeleporterActivate: %w", err)
	}
	e.isTutorialTeleporterActive = isActive
	e.isTutorialTeleporterPresentationPending = false
	return packets, nil
}

func (e *gameplayPeerSession) observeTutorialTeleporter(
	previous game.Vec3, current game.Vec3, orientation raknet.Quaternion,
	timestamp uint64, now time.Time,
) ([][]byte, bool, error) {
	packets, err := e.activateTutorialTeleporter()
	if err != nil {
		return nil, false, fmt.Errorf("tutorialTeleporterObserve: %w", err)
	}
	if !e.isTutorialTeleporterActive || e.isTutorialTeleporterUsed ||
		!isTutorialTeleporterContact(previous, current, e.deployedCampaignFootprintRadius()) {
		return packets, false, nil
	}
	isAccepted, err := e.admitTutorialTeleporter()
	if err != nil {
		return nil, false, fmt.Errorf("tutorialTeleporterAdmission: %w", err)
	}
	if !isAccepted {
		return packets, false, nil
	}
	teleportPackets, err := securityraknet.Teleport(securityraknet.TeleportRequest{
		ObjectID: e.deployedObjectID, Teleport: tutorialBossTeleport,
		Orientation: orientation, Timestamp: timestamp,
	})
	if err != nil {
		e.tutorialTeleporterModifier.Stop()
		return nil, false, fmt.Errorf("tutorialTeleporterMarshal: %w", err)
	}
	destination := raknet.Vector3{
		X: tutorialBossTeleport.Destination.X,
		Y: tutorialBossTeleport.Destination.Y,
		Z: tutorialBossTeleport.Destination.Z,
	}
	err = e.teleportPlayer(now, destination)
	if err != nil {
		e.tutorialTeleporterModifier.Stop()
		return nil, false, fmt.Errorf("tutorialTeleporterMove: %w", err)
	}
	companionPackets, err := e.teleportOwnedCompanions(
		game.Vec3(destination),
		game.Quaternion{
			X: orientation.X, Y: orientation.Y,
			Z: orientation.Z, W: orientation.W,
		},
	)
	if err != nil {
		e.tutorialTeleporterModifier.Stop()
		return nil, false, fmt.Errorf("tutorialTeleporterCompanion: %w", err)
	}
	err = e.syncZoneHeroPose()
	if err != nil {
		e.tutorialTeleporterModifier.Stop()
		return nil, false, fmt.Errorf("tutorialTeleporterPose: %w", err)
	}
	e.isTutorialTeleporterUsed = true
	teleportPackets = append(teleportPackets, companionPackets...)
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
