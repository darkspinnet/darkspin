package gameplay

import (
	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
)

type botAcidCloud struct {
	center game.Vec3
	radius float32
}

func (e gameplayPendingRuntime) botAcidCloudsLocked(member *gameplayPeerSession) []botAcidCloud {
	if !member.binding.IsServerBot || member.binding.Mode != game.ModeChain || member.zone == nil {
		return nil
	}
	var clouds []botAcidCloud
	for _, peer := range e.registry.sessions {
		if peer.zone != member.zone {
			continue
		}
		for _, modifier := range peer.campaignNPCModifiers {
			run := modifier.turtle
			if run == nil {
				continue
			}
			clouds = append(clouds, botAcidCloud{
				center: run.center, radius: run.profile.Radius + member.deployedSpatialRadius(),
			})
		}
	}
	return clouds
}

func (e *gameplayPeerSession) isInsideAcid(position game.Vec3) bool {
	for _, cloud := range e.playerAI.acidClouds {
		if zonegeometry.ContainsSphere(position, cloud.center, cloud.radius) {
			return true
		}
	}
	return false
}

func (e *gameplayPeerSession) acidEscapeGoal() (raknet.Vector3, bool) {
	var goal raknet.Vector3
	var longest float32
	for _, cloud := range e.playerAI.acidClouds {
		distance := zonegeometry.Distance(game.Vec3(e.playerPosition), cloud.center)
		if distance <= cloud.radius && cloud.radius+1-distance > longest {
			longest = cloud.radius + 1 - distance
			goal = playerAIFlee(e.playerPosition, raknet.Vector3(cloud.center), longest)
		}
	}
	return goal, longest > 0
}

func (e *gameplayPeerSession) avoidAcidGoal(goal raknet.Vector3) raknet.Vector3 {
	start := game.Vec3(e.playerPosition)
	for _, cloud := range e.playerAI.acidClouds {
		if zonegeometry.ContainsSphere(start, cloud.center, cloud.radius) {
			continue
		}
		fraction, isEntering := zonegeometry.SegmentSphereEntryFraction(start, game.Vec3(goal), cloud.center, cloud.radius)
		if isEntering {
			distance := zonegeometry.Distance(start, game.Vec3(goal))
			goal = playerAIApproach(e.playerPosition, goal, distance*(1-fraction)+0.5)
		}
	}
	return goal
}
