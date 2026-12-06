package population

import (
	"fmt"
	"math"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// This is Dark Spin encounter policy, not a recovered client species cap.
// Overlapping awareness spheres may share a target; keep their connected
// groups to pairs, including across separate spawn loci and route sections.
func (e *Session) limitAmbientScarabs(director game.CampaignDirector, plans []zonenpc.SpawnPlan, snapshots []zonenpc.Snapshot) ([]zonenpc.SpawnPlan, error) {
	scarabs := make([]zonenpc.SpawnPlan, 0)
	for _, snapshot := range snapshots {
		if isAmbientScarab(snapshot.Plan) && (!snapshot.IsDefeated || snapshot.IsAffixResurrectionPending) {
			scarabs = append(scarabs, snapshot.Plan)
		}
	}
	limitedPlans := make([]zonenpc.SpawnPlan, 0, len(plans))
	for _, plan := range plans {
		if !isAmbientScarab(plan) {
			limitedPlans = append(limitedPlans, plan)
			continue
		}
		isAllowed, err := scarabPairAllowed(plan, scarabs)
		if err != nil {
			return nil, fmt.Errorf("scarabSpacing: %w", err)
		}
		if isAllowed {
			scarabs = append(scarabs, plan)
			limitedPlans = append(limitedPlans, plan)
			continue
		}
		entries := PoolEntries(director, "minion")
		for _, roster := range e.sectionRosters {
			if roster.Section == e.sectionForLocus(plan.LocusID) {
				entries = roster.Minions
				break
			}
		}
		replacement, isFound := replaceScarab(director, plan, entries, false)
		if !isFound {
			replacement, isFound = replaceScarab(director, plan, PoolEntries(director, "minion"), false)
		}
		if isFound {
			limitedPlans = append(limitedPlans, replacement)
		}
	}
	return limitedPlans, nil
}

func isAmbientScarab(plan zonenpc.SpawnPlan) bool {
	return isExploderScarabNoun(plan.NounName) && plan.Kind != sim.DirectorLocusHorde &&
		!plan.IsCaptain && !plan.IsBoss && !plan.IsFixture && !plan.IsEncounterAuxiliary && plan.OwnerObjectID == 0
}

func scarabPairAllowed(plan zonenpc.SpawnPlan, scarabs []zonenpc.SpawnPlan) (bool, error) {
	neighborIndex := -1
	for index, scarab := range scarabs {
		isNear, err := scarabAwarenessOverlaps(plan, scarab)
		if err != nil {
			return false, fmt.Errorf("candidateRange: %w", err)
		}
		if !isNear {
			continue
		}
		if neighborIndex >= 0 {
			return false, nil
		}
		neighborIndex = index
	}
	if neighborIndex < 0 {
		return true, nil
	}
	for index, scarab := range scarabs {
		if index == neighborIndex {
			continue
		}
		isNear, err := scarabAwarenessOverlaps(scarabs[neighborIndex], scarab)
		if err != nil {
			return false, fmt.Errorf("neighborRange: %w", err)
		}
		if isNear {
			return false, nil
		}
	}
	return true, nil
}

func scarabAwarenessOverlaps(first, second zonenpc.SpawnPlan) (bool, error) {
	firstRadius := float64(max(first.NPCProfile.AggroRange, first.NPCProfile.AlertRange))
	secondRadius := float64(max(second.NPCProfile.AggroRange, second.NPCProfile.AlertRange))
	radius := firstRadius + secondRadius
	if firstRadius <= 0 || secondRadius <= 0 || math.IsNaN(radius) || math.IsInf(radius, 0) {
		return false, fmt.Errorf("invalid awareness radius for %s or %s", first.NounName, second.NounName)
	}
	deltaX := float64(first.Position.X) - float64(second.Position.X)
	deltaY := float64(first.Position.Y) - float64(second.Position.Y)
	deltaZ := float64(first.Position.Z) - float64(second.Position.Z)
	return deltaX*deltaX+deltaY*deltaY+deltaZ*deltaZ <= radius*radius, nil
}

// LimitWaveScarabs counts this wave only. Boss summons use their separate
// encounter planners and do not pass through this ordinary horde policy.
func LimitWaveScarabs(director game.CampaignDirector, plans []zonenpc.SpawnPlan) []zonenpc.SpawnPlan {
	limitedPlans := make([]zonenpc.SpawnPlan, 0, len(plans))
	scarabCount := 0
	for _, plan := range plans {
		if !isExploderScarabNoun(plan.NounName) || plan.IsBoss || plan.IsEncounterAuxiliary || plan.OwnerObjectID != 0 {
			limitedPlans = append(limitedPlans, plan)
			continue
		}
		scarabCount++
		if scarabCount <= 2 {
			limitedPlans = append(limitedPlans, plan)
			continue
		}
		replacement, isFound := replaceScarab(director, plan, PoolEntries(director, "minion"), true)
		if isFound {
			limitedPlans = append(limitedPlans, replacement)
		}
	}
	return limitedPlans
}

// Never increase a budgeted group's cost. If no eligible ordinary minion
// fits, omit the excess Scarab rather than violating the population limit.
// Start at a stable slot-derived offset without consuming the director RNG.
func replaceScarab(director game.CampaignDirector, plan zonenpc.SpawnPlan, entries []game.CampaignDirectorEntry, isWave bool) (zonenpc.SpawnPlan, bool) {
	for index := 0; index < len(entries); index++ {
		entry := entries[(int(plan.ObjectID%uint32(len(entries)))+index)%len(entries)]
		if isExploderScarabNoun(entry.NounName) || entry.NounName == "" ||
			director.Difficulty < entry.MinimumDifficulty || director.Difficulty > entry.MaximumDifficulty ||
			(isWave && !entry.IsHordeLegal) || !entry.NPCProfile.IsKnown || entry.NPCProfile.HitPoint <= 0 ||
			entry.NPCProfile.NPCType != 0 || entry.NPCProfile.ChallengeValue < 0 ||
			entry.NPCProfile.ChallengeValue > plan.NPCProfile.ChallengeValue {
			continue
		}
		replacement := plan
		replacement.NounName, replacement.NPCProfile = entry.NounName, entry.NPCProfile
		replacement.AuthoredNounName = ""
		replacement.ActionProfile = zonenpc.ActionProfile{}
		replacement.IsActionKnown = false
		// Hover Bot pairing has already run for ambient plans. Do not
		// introduce an unpaired partner-dependent enemy as a replacement.
		if isCopterPlan(replacement) {
			continue
		}
		return replacement, true
	}
	return zonenpc.SpawnPlan{}, false
}
