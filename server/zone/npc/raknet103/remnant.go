package raknet103

import (
	"fmt"
	"strings"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// Remnants restores permanent wrecks without replaying their destruction or
// making them attackable again. Ordinary enemy corpses are not retained here.
func Remnants(snapshots []zonenpc.Snapshot) ([][]byte, error) {
	packets := make([][]byte, 0)
	for _, snapshot := range snapshots {
		isGeyser := zonenpc.IsCryosGeyser(snapshot.Plan)
		isBossVent := strings.EqualFold(snapshot.Plan.NounName, "DEST_citadel_factoryvent_boss.Noun")
		isPipe := zonenpc.IsFactoryPipe(snapshot.Plan.NounName)
		isTotem := zonenpc.IsWarpTotem(snapshot.Plan) || zonenpc.IsVerdanthTotem(snapshot.Plan)
		isNonCollidingRemnant := snapshot.Plan.IsFixture && (zonenpc.IsFactoryLight(snapshot.Plan.NounName) ||
			zonenpc.IsContagionPustule(snapshot.Plan.NounName) || strings.EqualFold(snapshot.Plan.NounName, zonenpc.NightmareVineNounName))
		replacementNoun := zonenpc.CryosACRemnantNoun(snapshot.Plan)
		if !snapshot.IsPublished || !snapshot.IsDefeated ||
			(!zonenpc.IsGraviticRemnant(snapshot.Plan) && !isGeyser && !isBossVent && !isPipe && !isTotem && !isNonCollidingRemnant && replacementNoun == "") {
			continue
		}
		graphicsState := util.HashID("dead")
		if isGeyser {
			graphicsState = 0
			state := zonenpc.CryosGeyserDeathState(snapshot.Plan)
			if state != "" {
				graphicsState = util.HashID(state)
			}
		}
		plan := snapshot.FacingSpawnPlan()
		if replacementNoun != "" {
			packet, err := raknet.MarshalApplication(raknet.ObjectCreateMessage{
				ObjectID: plan.ObjectID, Noun: util.HashID(replacementNoun),
				PositionX: plan.Position.X, PositionY: plan.Position.Y,
				PositionZ: plan.Position.Z,
				Rotation:  raknet.Vector3{X: plan.Rotation.X, Y: plan.Rotation.Y, Z: plan.Rotation.Z},
				Scale:     plan.RuntimeObjectScale(), IsCollisionEnabled: true,
			})
			if err != nil {
				return nil, fmt.Errorf("remnantReplacement[%d]: %w", plan.ObjectID, err)
			}
			packets = append(packets, packet)
			continue
		}
		spawnPackets, err := spawn(plan, true)
		if err != nil {
			return nil, fmt.Errorf("remnantSpawn[%d]: %w", snapshot.Plan.ObjectID, err)
		}
		packets = append(packets, spawnPackets...)
		messages := []raknet.ApplicationMessage{
			raknet.CombatantDataDeltaMessage{
				ObjectID: snapshot.Plan.ObjectID, HitPoints: 0, IsHitPointChanged: true,
			},
			raknet.AgentBlackboardUpdateMessage{
				ObjectID: snapshot.Plan.ObjectID, IsTargetable: false,
			},
			raknet.ObjectCollisionUpdateMessage{
				ObjectID: snapshot.Plan.ObjectID, IsCollisionEnabled: !isGeyser && !isPipe && !isNonCollidingRemnant,
			},
		}
		if graphicsState != 0 {
			messages = append(messages, raknet.SetObjectGFXStateMessage{
				ObjectID: snapshot.Plan.ObjectID, State: graphicsState,
			})
		}
		for index, message := range messages {
			packet, err := raknet.MarshalApplication(message)
			if err != nil {
				return nil, fmt.Errorf("remnantState[%d]: %w", index, err)
			}
			packets = append(packets, packet)
		}
	}
	return packets, nil
}
