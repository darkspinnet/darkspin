package gameplay

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/game"
	zonenavigation "github.com/darkspinnet/darkspin/server/zone/navigation"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

func (e gameplayPeerSession) wormholeTarget(objectID uint32) (zonenpc.Snapshot, bool) {
	if e.zone == nil || e.zone.NPCs() == nil {
		return zonenpc.Snapshot{}, false
	}
	target, isFound := e.zone.NPCs().LiveNPC(objectID)
	return target, isFound && target.Faction == zonenpc.FactionNonPlayerAligned &&
		target.Plan.NPCProfile.IsTargetable && !target.Plan.IsIntroductionHidden
}

func (e gameplayPeerSession) wormholeLanding(targetID uint32, fallback game.Vec3) (game.Vec3, error) {
	source := game.Vec3(e.playerPosition)
	if e.zone == nil {
		return source, nil
	}
	mesh := e.zone.Navigation()
	radius := e.deployedCampaignNavigationRadius()
	// Build 103 chunk 419 asks for melee contact after the blink-in wait.
	target, isFound := e.wormholeTarget(targetID)
	if isFound {
		contact := target.Plan.Position
		offset := source.Sub(contact)
		offset.Z = 0
		gap := e.deployedCampaignActorFootprintRadius() + target.Plan.ActorFootprintRadius()
		if distance := offset.Length(); distance > 0 && gap > 0 {
			contact = contact.Add(offset.Scale(gap / distance))
			landing, isProjected, err := zonenavigation.MeleeTeleportDestination(mesh, source, contact, radius, gap)
			if err != nil {
				return source, fmt.Errorf("blinkContact: %w", err)
			}
			if isProjected {
				return landing, nil
			}
		}
		fallback = target.Plan.Position
	}
	landing, isProjected, err := zonenavigation.ReachableBlinkDestination(mesh, source, fallback, radius)
	if err != nil {
		return source, fmt.Errorf("blinkGround: %w", err)
	}
	if !isProjected {
		return source, nil
	}
	return landing, nil
}
