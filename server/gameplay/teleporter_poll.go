package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/zone"
	zoneboss "github.com/darkspinnet/darkspin/server/zone/boss"
	zonehorde "github.com/darkspinnet/darkspin/server/zone/horde"
	horderaknet "github.com/darkspinnet/darkspin/server/zone/horde/raknet103"
)

// Check continuous movement and newly cleared gates between player commands.
func (e gameplayPendingRuntime) pollTeleporters(packet raknet.Packet) ([][]byte, error) {
	sessionKey := packet.Address.String()
	e.registry.mutex.Lock()
	peerSession, isFound := e.registry.sessions[sessionKey]
	if !isFound || peerSession.transportGeneration != packet.TransportGeneration {
		e.registry.mutex.Unlock()
		return nil, nil
	}
	now := e.now()
	if peerSession.isCampaignPortalTransferActive() &&
		(peerSession.deployedObjectID != peerSession.campaignTunnelTransfer.objectID ||
			peerSession.deployedHitPoint() <= 0 || peerSession.isZoneTerminal()) {
		// TeleporterModifier does not grant immunity. A death or replacement
		// cancels the old entrant's animation hold instead of moving its heir.
		peerSession.campaignTunnelTransfer = nil
		controlPackets, controlErr := peerSession.refreshEnemyImmobilizedAttributes(now)
		if controlErr != nil {
			e.registry.mutex.Unlock()
			return nil, fmt.Errorf("portalCancel: %w", controlErr)
		}
		peerSession.queueCampaignPackets(controlPackets)
	}
	if peerSession.zone == nil || !peerSession.stage.IsDungeon() ||
		!peerSession.dungeonSetup.IsCommitted() || peerSession.isRejoinPending ||
		peerSession.isZoneTerminal() || peerSession.isHeroSelectionPending ||
		peerSession.isHeroArrivalProtected(now) ||
		peerSession.deployedObjectID == 0 || peerSession.deployedHitPoint() <= 0 ||
		(peerSession.binding.Mode != game.ModeChain && peerSession.binding.Mode != game.ModeTutorial) {
		peerSession.teleporterSample = teleporterContactSample{}
		e.registry.sessions[sessionKey] = peerSession
		e.registry.mutex.Unlock()
		return nil, nil
	}
	orientation := peerSession.deployedOrientation()
	packets, route, isTeleported, err := peerSession.pollTeleporterContacts(now, packet.SourceTime, orientation)
	publications := make([]game.CampaignDirectorPublication, 0)
	if err == nil && isTeleported && peerSession.binding.Mode == game.ModeChain {
		arrival := game.Vec3(peerSession.playerPosition)
		arrivals, advanceErr := e.registry.advanceCampaignTriggersLocked(peerSession, arrival, arrival, now, packet.SourceTime)
		if advanceErr != nil {
			if e.logger != nil {
				e.logger.Printf("RakNet teleporter arrival trigger deferred for %s: %v", packet.Address, advanceErr)
			}
		} else {
			for _, publication := range arrivals {
				if publication.CallbackName == zoneboss.GenericCallback {
					publications = append(publications, publication)
				}
			}
		}
	}
	e.registry.sessions[sessionKey] = peerSession
	if err != nil {
		e.registry.mutex.Unlock()
		return nil, fmt.Errorf("teleporterContact: %w", err)
	}
	if isTeleported {
		followPackets, followCount, followErr := e.registry.followPlayerAITeleporterLocked(
			sessionKey, peerSession, route, orientation, packet.SourceTime, now,
		)
		packets = append(packets, followPackets...)
		if followErr != nil && e.logger != nil {
			e.logger.Printf("RakNet teleporter ally follow completed=%d: %v", followCount, followErr)
		}
	}
	e.registry.mutex.Unlock()
	if len(publications) != 0 {
		err = e.action.movement.campaign.encounter.scheduleNamedBossTriggers(
			sessionKey, peerSession, publications,
		)
		if err != nil {
			if e.logger != nil {
				e.logger.Printf("RakNet teleporter boss scheduling deferred for %s: %v", packet.Address, err)
			}
		}
	}
	err = publishCampaignPeersAfterCommit(e.registry, packet, packets)
	if err != nil {
		return nil, fmt.Errorf("teleporterPublish: %w", err)
	}
	return packets, nil
}

func (e *gameplayPeerSession) pollTeleporterContacts(
	now time.Time, timestamp uint64, orientation raknet.Quaternion,
) ([][]byte, game.CampaignTeleportRoute, bool, error) {
	if e.isHeroArrivalProtected(now) {
		// A voluntary switch selects the incoming actor before its delayed
		// arrival presentation commits. Portal polling must not relocate that
		// actor and then let the captured arrival packet place it back again.
		return nil, game.CampaignTeleportRoute{}, false, nil
	}
	if e.isCampaignPortalTransferActive() {
		packets, route, isTeleported, err := e.advanceCampaignPortal(now, orientation)
		if err != nil {
			return nil, route, false, fmt.Errorf("teleporterPortalAdvance: %w", err)
		}
		return packets, route, isTeleported, nil
	}
	current := game.Vec3(e.playerPosition)
	if e.playerMotion != nil {
		position, err := e.playerMotion.SamplePosition(now)
		if err != nil {
			return nil, game.CampaignTeleportRoute{}, false, fmt.Errorf("teleporterSample: %w", err)
		}
		current = game.Vec3(position)
	}
	previous := e.previousTeleporterSample(current)
	// Consume each real segment once, including polls with no accepted route.
	// Successful relocation reseeds the sample at its destination instead.
	e.retainTeleporterSample(current)
	gate, err := e.constrainTeleporterRoute(previous, current)
	if err != nil {
		return nil, game.CampaignTeleportRoute{}, false, fmt.Errorf("teleporterHordeRoute: %w", err)
	}
	if gate.GateContact.MarkerID != 0 {
		route := game.CampaignTeleportRoute{
			MarkerID: gate.GateContact.MarkerID, Source: gate.GateContact.Position,
			Destination: gate.Current,
		}
		packets, destination, err := e.enterHordeGate(e.deployedObjectID, previous, gate.GateContact, now)
		if err != nil {
			return nil, route, false, fmt.Errorf("teleporterHordeEnter: %w", err)
		}
		route.Destination = destination
		err = e.syncZoneHeroPose()
		if err != nil {
			return nil, route, false, fmt.Errorf("teleporterHordePose: %w", err)
		}
		return packets, route, true, nil
	}
	packets, route, isTeleported, err := e.observeCampaignTunnel(previous, current, orientation, timestamp, now)
	if err != nil {
		return nil, route, false, fmt.Errorf("teleporterTunnel: %w", err)
	}
	if !isTeleported && e.campaignTunnelTransfer == nil {
		securityPackets, securityErr := e.observeSecurityTeleporter(previous, raknet.Vector3(current), now, timestamp)
		if securityErr != nil {
			return nil, route, false, fmt.Errorf("teleporterSecurity: %w", securityErr)
		}
		packets = append(packets, securityPackets...)
	}
	if !isTeleported {
		tutorialPackets, isTutorialStarted, tutorialErr := e.observeTutorialTeleporter(previous, current, timestamp, now)
		if tutorialErr != nil {
			return nil, route, false, fmt.Errorf("teleporterTutorial: %w", tutorialErr)
		}
		packets = append(packets, tutorialPackets...)
		if isTutorialStarted {
			return packets, route, false, nil
		}
	}
	if isTeleported {
		e.playerMovementGoal = e.playerPosition
		err = e.syncZoneHeroPose()
		if err != nil {
			return nil, route, false, fmt.Errorf("teleporterPose: %w", err)
		}
	}
	securityStatePackets, err := e.syncSecurityTeleporterStates()
	if err != nil {
		return nil, route, false, fmt.Errorf("teleporterPresentation: %w", err)
	}
	packets = append(packets, securityStatePackets...)
	return packets, route, isTeleported, nil
}

func (e *gameplayPeerSession) enterHordeGate(objectID uint32, previous game.Vec3, contact zonehorde.GateContact, now time.Time) ([][]byte, game.Vec3, error) {
	if mesh := e.zone.Navigation(); mesh != nil && contact.IsDisplacementCapped {
		var actor navigation.ActorNavigation
		if e.playerMotion != nil {
			actor = e.playerMotion.NavigationSettings()
		}
		layer, isLayerFound := mesh.ActorLayer(e.deployedCampaignNavigationRadius(), actor)
		if isLayerFound {
			projection, err := mesh.ProjectNearest(navigation.Vec3(contact.ReturnPosition), layer)
			if err != nil && !errors.Is(err, navigation.ErrProjectionUnavailable) && !errors.Is(err, navigation.ErrProjectionObstructed) {
				return nil, previous, fmt.Errorf("hordeGateProjection: %w", err)
			}
			if err != nil {
				contact.ReturnPosition = previous
			} else {
				contact.ReturnPosition = game.Vec3(projection.Position)
			}
		} else {
			contact.ReturnPosition = previous
		}
	}
	packets, err := horderaknet.GateRepel(objectID, contact, e.deployedOrientation())
	if err != nil {
		return nil, previous, fmt.Errorf("hordeGatePackets: %w", err)
	}
	err = e.teleportPlayer(now, raknet.Vector3(contact.ReturnPosition))
	if err != nil {
		return nil, previous, fmt.Errorf("hordeGateMove: %w", err)
	}
	e.hordeGateContactMarkerID = contact.MarkerID
	return packets, contact.ReturnPosition, nil
}

func (e *gameplayPeerSession) constrainTeleporterRoute(previous, current game.Vec3) (zone.RouteMovement, error) {
	if !e.isTeleporterSampleCurrent() {
		e.hordeGateContactMarkerID = 0
	}
	result, err := e.zone.ConstrainRoute(previous, current, e.deployedCampaignActorFootprintRadius())
	if err != nil {
		return result, fmt.Errorf("gateContact: %w", err)
	}
	if result.GateContact.MarkerID == 0 {
		e.hordeGateContactMarkerID = 0
	} else if result.GateContact.MarkerID == e.hordeGateContactMarkerID && result.GateContact.IsPreviousInside {
		// The seven-unit displacement may leave the hero in the same volume.
		// Keep that overlap consumed until the actor leaves it.
		result.Current = current
		result.GateContact = zonehorde.GateContact{}
	}
	return result, nil
}
