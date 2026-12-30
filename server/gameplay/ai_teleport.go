package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
	"github.com/darkspinnet/darkspin/server/raknet"
	zonehorde "github.com/darkspinnet/darkspin/server/zone/horde"
	zonenavigation "github.com/darkspinnet/darkspin/server/zone/navigation"
)

// A closed fence rejects a walk to the ally. Walk only to the authored
// entrance and let ordinary gate contact handle the inward displacement.
func (e *gameplayPeerSession) botHordeGateApproach(ally game.Vec3) (raknet.Vector3, bool) {
	mesh := e.zone.Navigation()
	if mesh == nil {
		return raknet.Vector3{}, false
	}
	start := game.Vec3(e.playerPosition)
	for _, link := range e.zone.Horde().GateLinks(e.zone.DirectorDefinition()) {
		route := link.Route
		if route.MarkerID == e.hordeGateContactMarkerID ||
			start.Sub(route.Source).Length() > playerAIAllyLeash ||
			ally.Sub(route.Destination).LengthSquared() >= start.Sub(route.Destination).LengthSquared() ||
			!route.CrossesTrigger(start, ally, e.deployedCampaignActorFootprintRadius()) {
			continue
		}
		layer, isFound := mesh.SelectFootprintLayer(e.deployedCampaignNavigationRadius(), uint8(e.binding.Mode))
		if !isFound {
			continue
		}
		path, err := mesh.CreatePath(navigation.Vec3(start), navigation.Vec3(route.Source), navigation.PathOptions{
			ProjectionOptions: navigation.ProjectionOptions{PlanLayer: layer, MaxDistance: zonenavigation.ProjectionDistance},
			MaxVisitedPolygon: 2048,
		})
		if err != nil || len(path.Points) == 0 {
			continue
		}
		goal := game.Vec3(path.Goal.Position)
		if route.CrossesTrigger(start, goal, e.deployedCampaignActorFootprintRadius()) {
			return raknet.Vector3(goal), true
		}
	}
	return raknet.Vector3{}, false
}

// Socketless heroes do not run the human transport's teleporter poll.
func (e *gameplayPeerSession) pollBotHordeGate(now time.Time) ([][]byte, error) {
	if e.zone == nil || e.deployedHitPoint() <= 0 || e.isHeroArrivalProtected(now) ||
		e.isHeroSelectionPending || e.isOperativeCaged(now) || e.heroKnockbackLanding.objectID != 0 ||
		e.isKnockbackActive(now) || e.isCampaignPortalTransferActive() {
		e.teleporterSample = teleporterContactSample{}
		return nil, nil
	}
	current := game.Vec3(e.playerPosition)
	if e.playerMotion != nil {
		position, err := e.playerMotion.SamplePosition(now)
		if err != nil {
			return nil, fmt.Errorf("gateSample: %w", err)
		}
		current = game.Vec3(position)
	}
	previous := e.previousTeleporterSample(current)
	e.retainTeleporterSample(current)
	movement, err := e.constrainTeleporterRoute(previous, current)
	if err != nil {
		return nil, fmt.Errorf("gateRoute: %w", err)
	}
	contact := movement.GateContact
	if contact.MarkerID == 0 {
		mesh := e.zone.Navigation()
		if mesh == nil || e.hordeGateContactMarkerID != 0 {
			return nil, nil
		}
		radius := e.deployedCampaignNavigationRadius()
		layer, isFound := mesh.SelectFootprintLayer(radius, uint8(e.binding.Mode))
		if !isFound {
			return nil, nil
		}
		gate := mesh.HordeGateContact(navigation.Vec3(current), navigation.ActorNavigation{
			PlanLayer: layer, Radius: radius, IsPresent: true,
		})
		if gate.MarkerID == 0 {
			return nil, nil
		}
		for _, link := range e.zone.Horde().GateLinks(e.zone.DirectorDefinition()) {
			if link.Route.MarkerID != gate.MarkerID {
				continue
			}
			contact.MarkerSetName, contact.MarkerID = link.MarkerSetName, gate.MarkerID
			contact.Position, contact.ContactPosition = link.Route.Source, current
			contact.ReturnPosition, contact.IsDisplacementCapped = zonehorde.GateDisplacement(current, link.Route.Destination)
			break
		}
		if contact.MarkerID == 0 {
			return nil, nil
		}
	}
	packets, destination, err := e.enterHordeGate(e.deployedObjectID, previous, contact, now)
	if err != nil {
		return nil, fmt.Errorf("gateEnter: %w", err)
	}
	e.playerAI.isMoving = false
	e.playerAI.combatGoal = raknet.Vector3(destination)
	e.playerAI.moveUntil = time.Time{}
	err = e.syncZoneHeroPose()
	if err != nil {
		return nil, fmt.Errorf("gatePose: %w", err)
	}
	return packets, nil
}

// followPlayerAITeleporterLocked moves every AI-controlled co-op ally through
// the route that a human party member just used. The registry lock must be held.
func (e *gameplaySessionRegistry) followPlayerAITeleporterLocked(
	sourceKey string, source gameplayPeerSession, route game.CampaignTeleportRoute,
	orientation raknet.Quaternion, timestamp uint64, now time.Time,
) ([][]byte, int, error) {
	if e == nil || source.playerAI.isEnabled || source.binding.Mode != game.ModeChain ||
		source.zone == nil {
		return nil, 0, nil
	}
	destination := raknet.Vector3{
		X: route.Destination.X, Y: route.Destination.Y, Z: route.Destination.Z,
	}
	packets := make([][]byte, 0)
	var followErrors []error
	followCount := 0
	for sessionKey, member := range e.sessions {
		if sessionKey == sourceKey || !member.playerAI.isEnabled ||
			member.binding.GameID != source.binding.GameID || member.zone != source.zone ||
			!isPlayerAISession(member) || member.isZoneTerminal() {
			continue
		}
		memberPackets, err := campaignTeleportPackets(member.deployedObjectID, route, orientation, timestamp)
		if err != nil {
			followErrors = append(followErrors, fmt.Errorf("aiTeleportMarshal[%d]: %w", member.binding.UserID, err))
			continue
		}
		err = member.stopPlayerMovement(now)
		if err != nil {
			followErrors = append(followErrors, fmt.Errorf("aiTeleportStop[%d]: %w", member.binding.UserID, err))
			continue
		}
		member.basicSequenceSession().ReleaseHeld()
		member.campaignPlayerPursuitSession().Cancel()
		e.clearActionLeasesLocked(sessionKey, member.transportGeneration)
		err = member.teleportPlayer(now, destination)
		if err != nil {
			followErrors = append(followErrors, fmt.Errorf("aiTeleportMove[%d]: %w", member.binding.UserID, err))
			continue
		}
		member.playerAI.isMoving = false
		member.playerAI.combatGoal = destination
		member.playerAI.moveUntil = time.Time{}
		member.playerAI.nextDecisionAt = now.Add(playerAIInterval)
		member.followTargetUserID = 0
		member.campaignTunnelExitRoute = campaignTunnelExitRoute(
			member.zone.DirectorDefinition().TeleportRoutes(), route,
			member.deployedCampaignActorFootprintRadius(),
		)
		companionPackets, companionErr := member.teleportOwnedCompanions(
			game.Vec3(destination),
			game.Quaternion{
				X: orientation.X, Y: orientation.Y, Z: orientation.Z, W: orientation.W,
			},
		)
		if companionErr != nil {
			followErrors = append(followErrors, fmt.Errorf(
				"aiTeleportCompanion[%d]: %w", member.binding.UserID, companionErr,
			))
		}
		err = member.syncZoneHeroPose()
		if err != nil {
			followErrors = append(followErrors, fmt.Errorf("aiTeleportPose[%d]: %w", member.binding.UserID, err))
		}
		e.sessions[sessionKey] = member
		packets = append(packets, memberPackets...)
		packets = append(packets, companionPackets...)
		followCount++
	}
	return packets, followCount, errors.Join(followErrors...)
}
