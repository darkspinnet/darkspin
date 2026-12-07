package npc

import (
	"strings"
	"time"
)

const RagetuskEnrageDuration = 30 * time.Second

type RagetuskEnrage struct {
	StackCount uint32
	Rank       uint32
	ExpiresAt  time.Time
}

func (e RagetuskEnrage) DamageBuff() float32 {
	if e.StackCount == 0 {
		return 0
	}
	return float32(e.StackCount) * [...]float32{0.10, 0.15, 0.20}[e.Rank-1]
}

func (e RagetuskEnrage) BodyScale() float32 {
	// Build 103's StackModifier callback uses the full stack count here.
	return float32(e.StackCount) * 0.05
}

func (e Snapshot) RagetuskEnrage(at time.Time) RagetuskEnrage {
	if !at.Before(e.status.ragetuskEnrage.ExpiresAt) {
		return RagetuskEnrage{}
	}
	return e.status.ragetuskEnrage
}

func hasRagetuskEnrage(plan SpawnPlan) bool {
	if graph := plan.NPCProfile.AIGraph; graph != nil && graph.IsResolved {
		return graph.PassiveAbility != nil && strings.EqualFold(*graph.PassiveAbility, "NomadSpecialOnePassiveModifier")
	}
	return nounSpecies(plan.NounName) == "nomadspecialone"
}

func (e *Session) applyNearbyRagetuskEnrages(defeated Snapshot, now time.Time) []uint32 {
	if !defeated.IsDefeated || defeated.Plan.IsFixture {
		return nil
	}
	var objectIDs []uint32
	for _, objectID := range e.objectIDs {
		candidate := e.npcs[objectID]
		if objectID == defeated.Plan.ObjectID || candidate.IsDefeated || candidate.IsBirthPending ||
			!candidate.IsPublished || candidate.Faction != defeated.Faction ||
			!hasRagetuskEnrage(candidate.Plan) || candidate.Plan.Position.Sub(defeated.Plan.Position).Length() > 12 {
			continue
		}
		enrage := candidate.RagetuskEnrage(now)
		if enrage.StackCount == 0 {
			enrage.Rank = uint32(EffectivePassiveRank(candidate.Plan))
		}
		enrage.StackCount = min(enrage.StackCount+1, 50)
		enrage.ExpiresAt = now.Add(RagetuskEnrageDuration)
		candidate.status.ragetuskEnrage = enrage
		e.npcs[objectID] = candidate
		objectIDs = append(objectIDs, objectID)
	}
	return objectIDs
}
