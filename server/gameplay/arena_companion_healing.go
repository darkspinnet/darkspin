package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

type arenaCompanionHealing struct {
	zoneSquadHealing
	previousHitPoint float32
}

func (e *gameplaySessionRegistry) arenaFriendlyCompanionsLocked(source gameplayPeerSession,
	program *Programs, center game.Vec3, radius float32, at time.Time,
) []zonecompanion.Actor {
	match := e.arenaMatches[source.binding.GameID]
	if match == nil || !match.isCombatActive || match.abilityWorld == nil || match.abilityWorld.companion == nil {
		return nil
	}
	world := match.abilityWorld
	var targets []zonecompanion.Actor
	for _, snapshot := range world.companion.MotionSnapshots(at) {
		actor := snapshot.Actor
		if actor.HitPoint <= 0 || !actor.IsTargetable {
			continue
		}
		var owner gameplayPeerSession
		var isCurrent bool
		if pet := world.combatPets[actor.ObjectID]; pet != nil && pet.isPublished {
			owner, _, isCurrent = pet.currentLocked()
		} else if sprite := world.sprites[actor.ObjectID]; sprite != nil && sprite.isPublished {
			owner, isCurrent = sprite.isCurrentLocked()
		}
		if !isCurrent || owner.binding.Team != source.binding.Team {
			continue
		}
		profile := game.CampaignNPCProfile{FootprintRadius: actor.FootprintRadius}
		if footprint, isFound := program.NavigationFootprintsByNoun[actor.Noun]; isFound {
			profile.ActorFootprint = &footprint
		}
		plan := zonenpc.SpawnPlan{NPCProfile: profile}
		if center.Sub(actor.Position).Length() < radius+plan.SpatialRadius() {
			targets = append(targets, actor)
		}
	}
	return targets
}

func (e *gameplaySessionRegistry) healArenaCompanionsLocked(runtime campaignAbilityCommandRuntime,
	source gameplayPeerSession, center game.Vec3, radius float32, roll heroHealingRoll,
) ([]arenaCompanionHealing, error) {
	targets := e.arenaFriendlyCompanionsLocked(source, runtime.program, center, radius, runtime.now())
	if len(targets) == 0 {
		return nil, nil
	}
	companions := e.arenaMatches[source.binding.GameID].abilityWorld.companion
	healings := make([]arenaCompanionHealing, 0, len(targets))
	for _, target := range targets {
		critical, err := roll.resolve()
		if err != nil {
			return healings, fmt.Errorf("arenaCompanionHealRoll: %w", err)
		}
		hitPoint := min(target.HitPoint+critical.Damage, target.MaximumHitPoint)
		if hitPoint <= target.HitPoint {
			continue
		}
		_, _, err = companions.SetHitPoint(target.ObjectID, hitPoint)
		if err != nil {
			return healings, fmt.Errorf("arenaCompanionHealCommit: %w", err)
		}
		healings = append(healings, arenaCompanionHealing{zoneSquadHealing: zoneSquadHealing{
			objectID: target.ObjectID, hitPoint: hitPoint, amount: hitPoint - target.HitPoint,
			requestedAmount: critical.Damage, isCompanion: true, isCritical: critical.IsCritical,
		}, previousHitPoint: target.HitPoint})
	}
	return healings, nil
}

func arenaCompanionHealingPackets(sourceObjectID uint32, healings []arenaCompanionHealing) ([][]byte, error) {
	packets := make([][]byte, 0, len(healings)*2)
	for _, healing := range healings {
		feedback, err := supportHealerHealingPackets(sourceObjectID, healing.objectID, healing.previousHitPoint,
			healing.hitPoint, healing.requestedAmount, healing.isCritical)
		if err != nil {
			return packets, fmt.Errorf("arenaCompanionHealFeedback: %w", err)
		}
		resource, err := arenaCompanionHealthPacket(healing.zoneSquadHealing)
		if err != nil {
			return packets, fmt.Errorf("arenaCompanionHealResource: %w", err)
		}
		packets = append(packets, feedback...)
		packets = append(packets, resource)
	}
	return packets, nil
}

func arenaCompanionHealthPacket(healing zoneSquadHealing) ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.CombatantDataDeltaMessage{
		ObjectID: healing.objectID, HitPoints: healing.hitPoint, IsHitPointChanged: true,
	})
	if err != nil {
		return nil, fmt.Errorf("arenaCompanionHealth: %w", err)
	}
	return packet, nil
}
