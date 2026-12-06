package game

import (
	"errors"
	"fmt"
	"strings"

	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
)

// Extra science selection is replay policy, not recovered native behavior.
// Installed maps leave both extra fields at Cyber. Preserve their primary and
// secondary themes, but draw distinct eligible extras at the unlocked tiers.
func selectReplayScienceTypes(director CampaignDirector, runSeed uint64) (CampaignDirector, error) {
	if !director.IsReplay || director.Difficulty < 25 {
		return director, nil
	}
	seed := uint32(runSeed) ^ uint32(runSeed>>32) ^
		util.HashID(strings.ToLower(director.Level)) ^ director.Difficulty*0x9e3779b9 ^ 0x53434945
	random := sim.NewSimulatorRandom(seed)
	excludedTypes := map[uint32]bool{director.PrimaryType: true, director.SecondaryType: true}
	configKind := "special"
	if director.Difficulty >= 49 {
		configKind = "minion"
	}
	tertiaryTypes, err := replayScienceTypes(director, excludedTypes, configKind, director.Difficulty >= 49)
	if err != nil {
		return CampaignDirector{}, fmt.Errorf("tertiaryPool: %w", err)
	}
	if len(tertiaryTypes) == 0 {
		return CampaignDirector{}, errors.New("replay tertiary science pool unavailable")
	}
	index, err := random.Index(uint32(len(tertiaryTypes)))
	if err != nil {
		return CampaignDirector{}, fmt.Errorf("tertiaryDraw: %w", err)
	}
	director.TertiaryType = tertiaryTypes[index]
	if director.Difficulty < 49 {
		return director, nil
	}
	excludedTypes[director.TertiaryType] = true
	quaternaryTypes, err := replayScienceTypes(director, excludedTypes, "special", false)
	if err != nil {
		return CampaignDirector{}, fmt.Errorf("quaternaryPool: %w", err)
	}
	if len(quaternaryTypes) == 0 {
		return CampaignDirector{}, errors.New("replay quaternary science pool unavailable")
	}
	index, err = random.Index(uint32(len(quaternaryTypes)))
	if err != nil {
		return CampaignDirector{}, fmt.Errorf("quaternaryDraw: %w", err)
	}
	director.QuaternaryType = quaternaryTypes[index]
	return director, nil
}

func replayScienceTypes(director CampaignDirector, excludedTypes map[uint32]bool, configKind string, isPlanet bool) ([]uint32, error) {
	types := make([]uint32, 0, 5)
	for scienceType := uint32(0); scienceType < 5; scienceType++ {
		if excludedTypes[scienceType] {
			continue
		}
		configName, err := campaignScienceConfig(scienceType, isPlanet)
		if err != nil {
			return nil, fmt.Errorf("scienceConfig[%d]: %w", scienceType, err)
		}
		isEligible := false
		for _, pool := range director.ExternalPools {
			if !strings.EqualFold(pool.ConfigurationName, configName) || !strings.EqualFold(pool.ConfigKind, configKind) {
				continue
			}
			for _, entry := range pool.Entries {
				if entry.NounName != "" && director.Difficulty >= entry.MinimumDifficulty && director.Difficulty <= entry.MaximumDifficulty {
					isEligible = true
					break
				}
			}
			if isEligible {
				break
			}
		}
		if isEligible {
			types = append(types, scienceType)
		}
	}
	return types, nil
}
