package gameplay

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const rewindCooldownScale = float32(0.33000001311302185)

// LightspeedTempestSupport's OnHitTarget scales friendly cooldowns around the
// projectile, after standard damage. Radius uses the accepted caster snapshot.
func (e campaignProjectileSchedule) applyLightspeedCooldownsLocked(center game.Vec3) ([][]byte, error) {
	if e.definition.Name != "LightspeedTempestSupport" {
		return nil, nil
	}
	radius, err := zoneability.ProjectAreaRadius(e.creature, 10)
	if err != nil {
		return nil, fmt.Errorf("cooldownRadius: %w", err)
	}
	source, isSourceFound := e.runtime.registry.sessions[e.sessionKey]
	if !isSourceFound || source.generation != e.generation {
		return nil, nil
	}
	at := e.runtime.now()
	packets := make([][]byte, 0)
	for sessionKey, candidate := range e.runtime.registry.sessions {
		if !isActivePartyRecipient(candidate, source) {
			continue
		}
		companionErr := e.scaleCompanionCooldownsLocked(sessionKey, candidate, center, radius, at)
		if companionErr != nil {
			return nil, fmt.Errorf("companionScale: %w", companionErr)
		}
		if candidate.deployedHitPoint() <= 0 || candidate.isHeroIntangible(at) ||
			candidate.deployedCreatureIndex >= uint32(len(candidate.binding.Creatures)) {
			continue
		}
		positionErr := candidate.advancePlayerPosition(at, raknet.Vector3{})
		if positionErr != nil {
			if e.runtime.logger != nil {
				e.runtime.logger.Printf("Rewind position unavailable object=%d: %v", candidate.deployedObjectID, positionErr)
			}
			continue
		}
		if !e.rewindContainsActor(center, game.Vec3(candidate.playerPosition), radius,
			candidate.binding.Creatures[candidate.deployedCreatureIndex].Noun, candidate.deployedCampaignActorFootprintRadius()) {
			continue
		}
		snapshots, scaleErr := candidate.abilityCooldownSession().ScaleRemaining(at, rewindCooldownScale, candidate.abilityReleaseSession().Snapshot().End)
		if scaleErr != nil {
			return nil, fmt.Errorf("cooldownScale: %w", scaleErr)
		}
		candidatePackets := make([][]byte, 0, len(snapshots))
		for _, snapshot := range snapshots {
			abilityID := snapshot.AbilityID
			if !snapshot.IsHeroAbility {
				if snapshot.Key != zoneability.CooldownProjectileBasic {
					continue
				}
				basic, isBasicFound := e.runtime.program.PlayerBasicAbility[candidate.binding.Creatures[candidate.deployedCreatureIndex].Noun]
				if !isBasicFound {
					continue
				}
				abilityID = util.HashID(basic.Name)
			}
			packet, marshalErr := abilityraknet.Cooldown(abilityraknet.CooldownRequest{
				ObjectID: candidate.deployedObjectID, AbilityID: abilityID, Duration: max(0, snapshot.End.Sub(at)), StartTime: advanceHeroArrivalTimestamp(e.packet.SourceTime, e.startedAt, at),
			})
			if marshalErr != nil {
				return nil, fmt.Errorf("cooldownPacket: %w", marshalErr)
			}
			candidatePackets = append(candidatePackets, packet)
		}
		if sessionKey == e.sessionKey {
			packets = append(packets, candidatePackets...)
		} else {
			candidate.queueCampaignPackets(candidatePackets)
		}
		e.runtime.registry.sessions[sessionKey] = candidate
	}
	return packets, nil
}

func (e campaignProjectileSchedule) rewindContainsActor(
	center, position game.Vec3, radius float32, noun uint32, footprintRadius float32,
) bool {
	profile := game.CampaignNPCProfile{FootprintRadius: footprintRadius}
	if footprint, isFound := e.runtime.program.NavigationFootprintsByNoun[noun]; isFound {
		profile.ActorFootprint = &footprint
	}
	plan := zonenpc.SpawnPlan{NPCProfile: profile}
	return zonegeometry.ContainsSphereStrict(position, center, radius+plan.SpatialRadius())
}
