package gameplay

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/zone"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const droneSearchRadius = 15
const nomadDroneTargetRetry = 250 * time.Millisecond

func isAutonomousNomadDrone(drone zonenpc.Snapshot) bool {
	return campaignDifficultyNounFamily(drone.Plan.NounName) == "nomaddrone" && drone.IsScenarioAIEnabled()
}

// Build 103 DroneTargeting (chunk 785) excludes the horizontal cone toward the owner.
func isDroneTargetDirection(ownerDirection, delta game.Vec3) bool {
	lengths := math.Hypot(float64(ownerDirection.X), float64(ownerDirection.Y)) * math.Hypot(float64(delta.X), float64(delta.Y))
	dot := float64(ownerDirection.X)*float64(delta.X) + float64(ownerDirection.Y)*float64(delta.Y)
	return lengths == 0 || dot < 0.5*lengths
}

func (e campaignNPCActionRuntime) selectNomadDroneTargetLocked(member *gameplayPeerSession, drone zonenpc.Snapshot) (zone.NPCTarget, bool, error) {
	owner, isOwnerFound := member.zone.NPCs().NPC(drone.Plan.OwnerObjectID)
	_, isInvincitron := zonenpc.NomadWithDroneShieldDuration(owner.Plan.NounName)
	if !isOwnerFound || owner.IsDefeated || !isInvincitron {
		return zone.NPCTarget{}, false, nil
	}
	if drone.IsSpawnStealthActive || member.zone.NPCs().IsStealthed(drone.Plan.ObjectID) {
		return zone.NPCTarget{}, true, nil
	}
	now := e.now()
	targets, err := e.registry.sampleNPCTargetsLocked(member.zone, member.zone.LiveNPCTargets(), now)
	if err != nil {
		return zone.NPCTarget{}, true, fmt.Errorf("droneTargetPoses: %w", err)
	}
	ownerDirection := owner.Plan.Position.Sub(drone.Plan.Position)
	var closest zone.NPCTarget
	var closestDistance float32
	for _, target := range targets {
		delta := target.Position.Sub(drone.Plan.Position)
		distance := delta.Length()
		if distance >= droneSearchRadius+target.FootprintRadius ||
			e.isNPCTargetIntangibleLocked(member, target, now) {
			continue
		}
		if !isDroneTargetDirection(ownerDirection, delta) {
			continue
		}
		if closest.ObjectID == 0 || distance < closestDistance ||
			distance == closestDistance && target.ObjectID < closest.ObjectID {
			closest, closestDistance = target, distance
		}
	}
	if closest.ObjectID == 0 || closest.ObjectID == drone.TargetObjectID {
		return closest, true, nil
	}
	retargeted, isAccepted, err := member.zone.NPCs().Retarget(drone.Plan.ObjectID, zonenpc.Target{
		ObjectID: closest.ObjectID, Position: closest.Position, FootprintRadius: closest.FootprintRadius,
		Faction: zonenpc.FactionPlayerAligned, IsAlive: true,
		Owner: zonenpc.ActionOwner{UserID: closest.UserID, PeerGeneration: closest.PeerGeneration},
	})
	if err != nil {
		return zone.NPCTarget{}, true, fmt.Errorf("droneRetarget: %w", err)
	}
	if !isAccepted || retargeted.TargetObjectID != closest.ObjectID {
		return zone.NPCTarget{}, true, nil
	}
	return closest, true, nil
}

func (e campaignNPCFirstActionStep) waitForNomadDroneTarget() ([][]byte, error) {
	e.timestamp += uint64(nomadDroneTargetRetry / time.Millisecond)
	cancel, err := scheduleNPCProducers(e.runtime.registry, e.packet, []raknet.ScheduledPacketProducer{{
		Delay: nomadDroneTargetRetry, Produce: e.produce,
	}})
	if err != nil {
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.objectID, e.actionGeneration)
		return nil, fmt.Errorf("droneTargetRetry: %w", err)
	}
	if cancel == nil {
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.objectID, e.actionGeneration)
		return nil, errors.New("drone target retry cancellation unavailable")
	}
	return nil, nil
}
