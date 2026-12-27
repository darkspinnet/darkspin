package zone

import (
	"fmt"
	"log"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/squad"
)

// SummonSpawnRadius uses the noun's spawn bounds before its mover exists.
func (e *Zone) SummonSpawnRadius(noun string, fallback float32) (float32, error) {
	footprint, isFound := e.info.DirectorDefinition.NavigationFootprintForAsset(noun)
	if !isFound {
		return fallback, nil
	}
	radius, err := footprint.SpawnRadius()
	if err != nil {
		return 0, fmt.Errorf("spawnRadius: %w", err)
	}
	return radius, nil
}

// CreatureActorFootprintRadius uses the hero's noun bounds at its published
// object scale (one). Authored graphics scale belongs to the noun presentation.
// The retained physics radius is only a missing-content compatibility fallback.
func (e *Zone) CreatureActorFootprintRadius(userID, peerGeneration uint64, creatureIndex uint32) float32 {
	if e == nil || userID == 0 || peerGeneration == 0 || creatureIndex >= squad.Size {
		return 0
	}
	e.mu.RLock()
	member, isFound := e.members[userID]
	e.mu.RUnlock()
	if !isFound || member.PeerGeneration != peerGeneration {
		return 0
	}
	nounID := member.Roster.Creatures[creatureIndex].Noun
	return e.actorFootprintRadius(nounID, member.CreatureFootprints[creatureIndex])
}

func (e *Zone) actorFootprintRadius(nounID uint32, fallback float32) float32 {
	footprint, isFootprintFound := e.info.DirectorDefinition.NounFootprintsByNoun[nounID]
	if !isFootprintFound {
		return fallback
	}
	radius, err := footprint.ActorRadius(1)
	if err != nil {
		log.Printf("hero actor footprint noun=%#x: %v", nounID, err)
		return 0
	}
	return radius
}

// NPCTargetSpatialRadius is the object-tree sphere used by GetObjectsInRadius.
func (e *Zone) NPCTargetSpatialRadius(target NPCTarget) float32 {
	if !target.IsHero {
		actor, isFound := e.info.Companion.Snapshot(target.ObjectID)
		if !isFound || actor.ActorFootprint == nil {
			return target.FootprintRadius
		}
		return npcTargetSpatialRadius(*actor.ActorFootprint, target.FootprintRadius)
	}
	hero, isHeroFound := e.info.Hero.SnapshotByObjectID(target.ObjectID)
	if !isHeroFound || hero.CreatureIndex >= squad.Size {
		return target.FootprintRadius
	}
	e.mu.RLock()
	member, isMemberFound := e.members[hero.UserID]
	e.mu.RUnlock()
	if !isMemberFound || member.PeerGeneration != hero.PeerGeneration {
		return target.FootprintRadius
	}
	footprint, isFootprintFound := e.info.DirectorDefinition.NounFootprintsByNoun[member.Roster.Creatures[hero.CreatureIndex].Noun]
	if !isFootprintFound {
		return target.FootprintRadius
	}
	return npcTargetSpatialRadius(footprint, target.FootprintRadius)
}

func npcTargetSpatialRadius(footprint game.NavigationFootprint, fallback float32) float32 {
	// Companion BodyScale is an additive visual bonus, not the creation scale.
	radius, err := footprint.SpatialRadius(1)
	if err != nil {
		return fallback
	}
	return radius
}
