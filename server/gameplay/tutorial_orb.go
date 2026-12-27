package gameplay

import (
	"errors"
	"fmt"
	"strings"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	zoneinteract "github.com/darkspinnet/darkspin/server/zone/interact"
	zoneobject "github.com/darkspinnet/darkspin/server/zone/object"
)

type tutorialCapsulePlan struct {
	objectID uint32
	nounName string
	position game.Vec3
	rotation game.Vec3
	kind     sim.OrbDropKind
}

func planTutorialCapsules(director game.CampaignDirector, firstObjectID uint32) ([]tutorialCapsulePlan, uint32, error) {
	plans := make([]tutorialCapsulePlan, 0, 10)
	for _, set := range director.MarkerSets {
		for _, marker := range set.Definitions {
			var kind sim.OrbDropKind
			switch strings.ToLower(marker.NounName) {
			case "healthorbplaced.noun":
				kind = sim.HealthOrbDrop
			case "manaorbplaced.noun":
				kind = sim.ManaOrbDrop
			default:
				continue
			}
			plans = append(plans, tutorialCapsulePlan{
				nounName: marker.NounName, position: marker.Position, rotation: marker.Rotation, kind: kind,
			})
		}
	}
	if firstObjectID == 0 || uint64(firstObjectID)+uint64(len(plans)) > uint64(zoneobject.ProjectileIDStart) {
		return nil, firstObjectID, errors.New("tutorial capsule object ids unavailable")
	}
	for index := range plans {
		plans[index].objectID = firstObjectID + uint32(index)
	}
	return plans, firstObjectID + uint32(len(plans)), nil
}

func registerTutorialCapsules(orbRegistry *zoneinteract.OrbRegistry, pickupRegistry *zoneinteract.PickupRegistry, plans []tutorialCapsulePlan) error {
	for index, plan := range plans {
		position := sim.Position{
			X: plan.position.X, Y: plan.position.Y, Z: plan.position.Z,
		}
		request := sim.OrbPickupRequest{
			Role: sim.Role(fmt.Sprintf("tutorialCapsule.%d", plan.objectID)),
			Kind: plan.kind, NounName: plan.nounName,
			Position: position, Destination: position,
		}
		err := orbRegistry.Add(zoneinteract.Orb{
			ObjectID: plan.objectID, Request: request,
		})
		if err != nil {
			return fmt.Errorf("tutorialCapsuleTrack[%d]: %w", index, err)
		}
		// Build 103's placed capsule nouns have no lifetime. Ordinary dropped
		// orbs expire after 30 seconds, before later tutorial areas are reached.
		err = pickupRegistry.Register(zoneinteract.Pickup{
			ObjectID: plan.objectID, Kind: zoneinteract.PickupOrb,
			Position: plan.position, SourcePosition: plan.position,
			IsSourcePositionKnown: true,
		})
		if err != nil {
			return fmt.Errorf("tutorialCapsuleRegister[%d]: %w", index, err)
		}
	}
	return nil
}

func marshalTutorialCapsule(plan tutorialCapsulePlan) ([][]byte, error) {
	position := raknet.Vector3{
		X: plan.position.X, Y: plan.position.Y, Z: plan.position.Z,
	}
	messages := []raknet.ApplicationMessage{
		raknet.EnemyObjectCreateMessage{
			ObjectID: plan.objectID, Noun: util.HashID(plan.nounName),
			Position: position, Rotation: raknet.Vector3(plan.rotation), Scale: 1, IsCollidable: true,
		},
		raknet.ObjectUpdateMessage{
			ObjectID: plan.objectID, PositionX: position.X,
			PositionY: position.Y, PositionZ: position.Z, IsVisible: true,
		},
		raknet.ObjectPlayerMoveMessage{
			ObjectID: plan.objectID, GoalFlags: 0x20, GoalPosition: position,
		},
	}
	packets := make([][]byte, 0, len(messages))
	for index, message := range messages {
		packet, err := raknet.MarshalApplication(message)
		if err != nil {
			return nil, fmt.Errorf("tutorialCapsuleState[%d]: %w", index, err)
		}
		packets = append(packets, packet)
	}
	return packets, nil
}
