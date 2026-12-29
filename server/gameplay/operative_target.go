package gameplay

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/zone"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// Approximate camera reach with the revealed Haunt's build-103 search radius.
// Random selection replaces its isolated/nearest scoring (chunks 804 and 733).
const operativeViewRadius = 30

type operativeTarget struct {
	generation uint64
	objectID   uint32
}

func (e campaignNPCActionRuntime) selectOperativeTarget(sessionKey string, generation uint64, objectID uint32) error {
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	member, isFound := e.registry.sessions[sessionKey]
	if !isFound || !member.isCampaignNPCSourceActive(generation, objectID) {
		return nil
	}
	enemy, isLive := member.zone.NPCs().LiveNPC(objectID)
	if !isLive || !enemy.IsScenarioAIEnabled() {
		return nil
	}
	switch campaignDifficultyNounFamily(enemy.Plan.NounName) {
	case "nomadcyberone", "nomadspacetimeagent", "nocturnaspecialhaunt", "nomadlightningpet", "nomadspecialfour":
	default:
		return nil
	}
	previous := member.operativeTargets[objectID]
	var candidates []zone.NPCTarget
	for _, hero := range member.zone.LiveNPCTargetsForNPC(objectID) {
		if !hero.IsHero || hero.HitPoint <= 0 || enemy.Plan.Position.Sub(hero.Position).Length() > operativeViewRadius ||
			!e.canCageTargetLocked(member, objectID, hero.ObjectID) {
			continue
		}
		if previous.generation == enemy.ActionGeneration && previous.objectID == hero.ObjectID &&
			enemy.TargetObjectID == hero.ObjectID {
			return nil
		}
		candidates = append(candidates, hero)
	}
	delete(member.operativeTargets, objectID)
	if len(candidates) == 0 {
		return nil
	}
	selected := candidates[0]
	if len(candidates) > 1 {
		random, err := member.abilityRandom()
		if err != nil {
			return fmt.Errorf("operativeRandom: %w", err)
		}
		index, err := random.Index(uint32(len(candidates)))
		if err != nil {
			return fmt.Errorf("operativeIndex: %w", err)
		}
		selected = candidates[index]
	}
	if selected.ObjectID != enemy.TargetObjectID {
		replaced, isReplaced, err := member.zone.NPCs().Retarget(objectID, zonenpc.Target{
			ObjectID: selected.ObjectID, Position: selected.Position, FootprintRadius: selected.ActorFootprintRadius,
			Faction: zonenpc.FactionPlayerAligned, IsAlive: true,
			Owner: zonenpc.ActionOwner{UserID: selected.UserID, PeerGeneration: selected.PeerGeneration},
		})
		if err != nil {
			return fmt.Errorf("operativeRetarget: %w", err)
		}
		if !isReplaced || replaced.TargetObjectID != selected.ObjectID {
			return nil
		}
	}
	if member.operativeTargets == nil {
		member.operativeTargets = make(map[uint32]operativeTarget)
	}
	member.operativeTargets[objectID] = operativeTarget{generation: enemy.ActionGeneration, objectID: selected.ObjectID}
	e.registry.sessions[sessionKey] = member
	return nil
}
