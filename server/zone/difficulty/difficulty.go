package difficulty

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
)

// ProjectDirector applies the client-proven shared
// non-player difficulty, party-size, and Star Mode stages. Ordinary build-103
// play initializes the Star Mode increment to zero.
func ProjectDirector(
	director game.CampaignDirector, difficulty uint32, participantCount uint16,
	tuning sim.DifficultyCombatTuning,
) (game.CampaignDirector, error) {
	if difficulty == 0 {
		return game.CampaignDirector{}, errors.New("campaign difficulty zero")
	}
	if participantCount == 0 || participantCount > game.MaxGamePlayers {
		return game.CampaignDirector{}, fmt.Errorf(
			"campaign participant count: %d", participantCount,
		)
	}
	healthMultiplier, err := sim.ProjectNonPlayerHealth(1, difficulty, director.StarLevel, tuning)
	if err != nil {
		return game.CampaignDirector{}, fmt.Errorf("difficultyHealthScale: %w", err)
	}
	director.DifficultyHealthMultiplier = healthMultiplier
	director.DifficultyParticipantCount = participantCount
	soloDamageMultiplier, err := sim.ProjectNonPlayerDamage(1, difficulty, director.StarLevel, tuning)
	if err != nil {
		return game.CampaignDirector{}, fmt.Errorf("soloDamageScale: %w", err)
	}
	damagePartyMultiplier := sim.NonPlayerDamagePartyMultiplier(uint32(participantCount))
	damageMultiplier, err := sim.ProjectNonPlayerDamage(damagePartyMultiplier, difficulty, director.StarLevel, tuning)
	if err != nil {
		return game.CampaignDirector{}, fmt.Errorf("partyDamageScale: %w", err)
	}
	partyCoefficient := float32(participantCount - 1)
	rawProfilesByNoun := director.NPCProfilesByNoun
	director.OwnedSummonProfilesByNoun = make(map[string]game.CampaignNPCProfile, len(rawProfilesByNoun))
	director.FixtureProfilesByNoun = make(map[string]game.CampaignNPCProfile, len(rawProfilesByNoun))
	director.Pools = slices.Clone(director.Pools)
	director.StandaloneBossEntries = slices.Clone(director.StandaloneBossEntries)
	profilesByNoun := make(
		map[string]game.CampaignNPCProfile, len(director.NPCProfilesByNoun),
	)
	for nounName, profile := range director.NPCProfilesByNoun {
		profilesByNoun[nounName] = profile
	}
	director.NPCProfilesByNoun = profilesByNoun
	for poolIndex := range director.Pools {
		director.Pools[poolIndex].Entries = slices.Clone(director.Pools[poolIndex].Entries)
	}
	for poolIndex := range director.Pools {
		for entryIndex := range director.Pools[poolIndex].Entries {
			profile := director.Pools[poolIndex].Entries[entryIndex].NPCProfile
			if !profile.IsKnown {
				continue
			}
			hitPoint, err := sim.ProjectNonPlayerHealthForParty(
				profile.HitPoint, difficulty, director.StarLevel, partyCoefficient,
				profile.PlayerCountHealthScale, tuning,
			)
			if err != nil {
				return game.CampaignDirector{}, fmt.Errorf(
					"difficultyHealth[%d:%d]: %w", poolIndex, entryIndex, err,
				)
			}
			profile.HitPoint = hitPoint
			profile.BaseHitPoint = hitPoint
			profile.DifficultyDamageMultiplier = damageMultiplier
			profile.SoloDamageMultiplier = soloDamageMultiplier
			profile.DamagePartyMultiplier = damagePartyMultiplier
			director.Pools[poolIndex].Entries[entryIndex].NPCProfile = profile
		}
	}
	for entryIndex := range director.StandaloneBossEntries {
		profile := director.StandaloneBossEntries[entryIndex].NPCProfile
		if !profile.IsKnown {
			continue
		}
		hitPoint, err := sim.ProjectNonPlayerHealthForParty(
			profile.HitPoint, difficulty, director.StarLevel, partyCoefficient,
			profile.PlayerCountHealthScale, tuning,
		)
		if err != nil {
			return game.CampaignDirector{}, fmt.Errorf(
				"difficultyBossHealth[%d]: %w", entryIndex, err,
			)
		}
		profile.HitPoint = hitPoint
		profile.BaseHitPoint = hitPoint
		profile.DifficultyDamageMultiplier = damageMultiplier
		profile.SoloDamageMultiplier = soloDamageMultiplier
		profile.DamagePartyMultiplier = damagePartyMultiplier
		director.StandaloneBossEntries[entryIndex].NPCProfile = profile
	}
	for nounName, profile := range director.NPCProfilesByNoun {
		if !profile.IsKnown || profile.HitPoint <= 0 {
			continue
		}
		hitPoint, err := sim.ProjectNonPlayerHealthForParty(
			profile.HitPoint, difficulty, director.StarLevel, partyCoefficient,
			profile.PlayerCountHealthScale, tuning,
		)
		if err != nil {
			return game.CampaignDirector{}, fmt.Errorf(
				"difficultyProfileHealth[%s]: %w", nounName, err,
			)
		}
		profile.HitPoint = hitPoint
		profile.BaseHitPoint = hitPoint
		profile.DifficultyDamageMultiplier = damageMultiplier
		profile.SoloDamageMultiplier = soloDamageMultiplier
		profile.DamagePartyMultiplier = damagePartyMultiplier
		director.NPCProfilesByNoun[nounName] = profile
	}
	for nounName, rawProfile := range rawProfilesByNoun {
		if !rawProfile.IsKnown || rawProfile.HitPoint <= 0 {
			continue
		}
		projectedProfile := director.NPCProfilesByNoun[nounName]
		ownedHealth, ownedErr := projectRoleHealth(rawProfile, difficulty, director.StarLevel, participantCount, tuning, director.EnemyPopulationRules.Resolved().OwnedSummonHealthScaling)
		if ownedErr != nil {
			return game.CampaignDirector{}, fmt.Errorf("ownedHealth[%s]: %w", nounName, ownedErr)
		}
		fixtureHealth, fixtureErr := projectRoleHealth(rawProfile, difficulty, director.StarLevel, participantCount, tuning, director.EnemyPopulationRules.Resolved().FixtureHealthScaling)
		if fixtureErr != nil {
			return game.CampaignDirector{}, fmt.Errorf("fixtureHealth[%s]: %w", nounName, fixtureErr)
		}
		ownedProfile, fixtureProfile := projectedProfile, rawProfile
		ownedProfile.HitPoint = ownedHealth
		ownedProfile.BaseHitPoint = ownedHealth
		fixtureProfile.HitPoint = fixtureHealth
		fixtureProfile.BaseHitPoint = fixtureHealth
		director.OwnedSummonProfilesByNoun[nounName] = ownedProfile
		director.FixtureProfilesByNoun[nounName] = fixtureProfile
	}
	for index := range director.OrdinaryAgentEntries {
		entry := &director.OrdinaryAgentEntries[index]
		profile, isFound := director.NPCProfilesByNoun[strings.ToLower(entry.NounName)]
		if isFound {
			entry.NPCProfile = profile
		}
	}
	return director, nil
}

func HasTuning(tuning sim.DifficultyCombatTuning) bool {
	return len(tuning.HealthMultiplier) != 0 && len(tuning.DamageMultiplier) != 0
}
