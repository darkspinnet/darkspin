package gameplay

import (
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
)

func (e campaignDamageRuntime) recallStrandedBeastLocked(
	packet raknet.Packet, sessionKey string, member *gameplayPeerSession,
	owner game.Vec3, at time.Time, timestamp uint64,
) ([][]byte, error) {
	mesh := member.zone.Navigation()
	if mesh == nil || member.deployedHitPoint() <= 0 || member.zone.NPCRandom() == nil {
		return nil, nil
	}
	if run := member.beastPetResurrection; run != nil && (run.state.IsCasting || run.state.IsBurrowing) {
		return nil, nil
	}
	companions := member.zone.Companion()
	pet, isFound := companions.RefreshMovement(member.beastPetObjectID, at)
	if !isFound || pet.OwnerObjectID != member.deployedObjectID || pet.UserID != member.binding.UserID ||
		pet.PeerGeneration != member.generation || pet.HitPoint <= 0 || !pet.Navigation.IsPresent ||
		pet.IsAbilityControlled || pet.IsIntangible || pet.TargetObjectID != 0 || pet.IsCinematicImmobilized(at) {
		return nil, nil
	}
	activation, isActive := member.sagePassiveActivations[pet.ObjectID]
	if !isActive || activation.Attack != nil {
		return nil, nil
	}
	// Build 103 OwnerUnreachable measures the gap to reachable ground, not
	// the distance the pet would have to walk around an obstacle.
	footprint := pet.ActorFootprintRadius() + member.deployedCampaignActorFootprintRadius()
	if pet.Position.Sub(owner).Length() <= footprint+1 {
		return nil, nil
	}
	options := navigation.ProjectionOptions{PlanLayer: pet.Navigation.PlanLayer, MaxDistance: 3}
	start, err := mesh.Project(navigation.Vec3(pet.Position), options)
	if err != nil {
		return nil, nil
	}
	goal, err := mesh.Project(navigation.Vec3(owner), options)
	if err != nil || !mesh.IsGroundSeparated(start, goal, options.PlanLayer, navigation.Vec3(owner), footprint+1) {
		return nil, nil
	}
	angle := member.zone.NPCRandom().Float64() * 2 * math.Pi
	offset := game.Vec3{X: float32(math.Cos(angle)), Y: float32(math.Sin(angle))}
	options.ComponentID, options.IsComponentConstrained = goal.ComponentID, true
	landing, err := mesh.Project(navigation.Vec3(owner.Add(offset.Scale(footprint+3))), options)
	if err != nil || game.Vec3(landing.Position).Sub(owner).Length() < footprint {
		return nil, nil
	}
	destination := raknet.Vector3(landing.Position)
	messages := []raknet.ApplicationMessage{
		raknet.AttributeDataUpdateMessage{ObjectID: pet.ObjectID, Value: map[uint8]float32{
			11: 0, 12: 0, enemyImmobilizedAttribute: 1, beastPetSpawnIntangibleAttribute: 1,
		}},
		raknet.SetAnimationStateMessage{ObjectID: pet.ObjectID, State: util.HashID("beastsentinel_pet_spawn"),
			Timestamp: timestamp, Scale: 1},
		raknet.ObjectTeleportMessage{ObjectID: pet.ObjectID, Position: destination, Orientation: raknet.Quaternion{W: 1}},
	}
	packets := make([][]byte, 0, len(messages))
	for index, message := range messages {
		encoded, marshalErr := raknet.MarshalApplication(message)
		if marshalErr != nil {
			return nil, fmt.Errorf("beastRecallPacket[%d]: %w", index, marshalErr)
		}
		packets = append(packets, encoded)
	}
	release := beastPetSpawnReleaseStep{
		runtime: e, packet: packet, sessionKey: sessionKey, generation: member.generation, objectID: pet.ObjectID,
		sourceTime: timestamp + uint64(beastPetSpawnReleaseDelay/time.Millisecond),
	}
	cancel, err := scheduleNPCProducers(e.registry, packet, []raknet.ScheduledPacketProducer{{
		Delay: beastPetSpawnReleaseDelay, Produce: release.produce,
	}})
	if err != nil {
		return nil, fmt.Errorf("beastRecallSchedule: %w", err)
	}
	err = companions.Reemerge(pet.ObjectID, game.Vec3(landing.Position), at, at.Add(beastPetSpawnReleaseDelay))
	if err != nil {
		cancel()
		return nil, fmt.Errorf("beastRecallMove: %w", err)
	}
	activation.Position = destination
	activation.TargetObjectID = 0
	member.sagePassiveActivations[pet.ObjectID] = activation
	return packets, nil
}
