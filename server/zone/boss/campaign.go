package boss

import (
	"maps"
	"slices"
	"strings"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
)

// Static endings use the mission number; replay endings use a separate seeded
// twenty-percent Destructor draw. The eligible variant follows the destination.
func campaignEndingLeader(director game.CampaignDirector, stage uint32) (string, bool) {
	if stage == 0 || stage > 72 || director.Difficulty == 0 || director.Difficulty > 72 {
		return "", false
	}
	if !isDestructorEnding(director, stage) {
		nounName, isFound := eligibleCaptain(director)
		return nounName, isFound && !IsFinalBossNoun(nounName)
	}
	family := ""
	switch strings.ToLower(director.PlanetConfigName) {
	case "zelem.levelconfig":
		family = "zelemboss"
	case "nocturna.levelconfig":
		family = "shadowboss"
	case "verdanth.levelconfig":
		family = "verdanthboss"
	case "cryos.levelconfig":
		family = "cryosboss"
	case "sentios.levelconfig":
		family = "citadelboss"
	case "scaldron.levelconfig":
		if director.StarLevel != 0 {
			return "", false
		}
		family = "scaldronboss"
	default:
		return "", false
	}
	return eligiblePlanetLeader(director, family, stage)
}

func isDestructorEnding(director game.CampaignDirector, stage uint32) bool {
	if director.StarLevel != 0 {
		return true
	}
	if !director.IsReplay {
		return stage%4 == 0
	}
	if !isReplayBossUnlocked(director.PlanetConfigName, stage) {
		return false
	}
	// Recreate a private stream so preparation, admission and rejoin agree
	// without consuming map-layout, population or loot draws.
	return sim.NewSimulatorRandom(replayBossSeed(director, stage)).Float64() < 0.2
}

func isReplayBossUnlocked(planet string, stage uint32) bool {
	// Build 103's first six chapter finales establish the story order.
	// A randomized destination can belong to a later chapter.
	switch strings.ToLower(planet) {
	case "nocturna.levelconfig":
		return stage >= 4
	case "zelem.levelconfig":
		return stage >= 8
	case "verdanth.levelconfig":
		return stage >= 12
	case "cryos.levelconfig":
		return stage >= 16
	case "sentios.levelconfig":
		return stage >= 20
	case "scaldron.levelconfig":
		return stage > 0 && stage%24 == 0
	default:
		return false
	}
}

func replayBossSeed(director game.CampaignDirector, stage uint32) uint32 {
	return uint32(director.RunSeed) ^ uint32(director.RunSeed>>32) ^
		stage*0x9e3779b9 ^ util.HashID(strings.ToLower(director.Level)) ^ 0x424f5353
}

func eligiblePlanetLeader(director game.CampaignDirector, family string, stage uint32) (string, bool) {
	nouns := make(map[string]string)
	for _, pool := range director.ExternalPools {
		if !strings.EqualFold(pool.ConfigurationName, director.PlanetConfigName) ||
			!strings.EqualFold(pool.ConfigKind, "boss") {
			continue
		}
		for _, entry := range pool.Entries {
			if director.Difficulty < entry.MinimumDifficulty || director.Difficulty > entry.MaximumDifficulty {
				continue
			}
			name := strings.TrimSuffix(strings.ToLower(entry.NounName), ".noun")
			name = strings.TrimSuffix(strings.TrimSuffix(name, "_2"), "_3")
			if name != family || !entry.NPCProfile.IsKnown || entry.NPCProfile.HitPoint <= 0 {
				continue
			}
			identity, isIdentityFound := namedBossIdentity(director, entry.NounName)
			if !isIdentityFound || !identity.IsKnown {
				continue
			}
			nouns[strings.ToLower(entry.NounName)] = entry.NounName
		}
	}
	if len(nouns) == 0 || (!director.IsReplay && len(nouns) > 1) {
		return "", false
	}
	nounKeys := slices.Sorted(maps.Keys(nouns))
	if len(nounKeys) == 1 {
		return nouns[nounKeys[0]], true
	}
	// Build 103 can choose either variant at an authored overlap. Use a
	// separate replay draw so the variant is stable across director lookups.
	random := sim.NewSimulatorRandom(replayBossSeed(director, stage) ^ 0x56415249)
	index, err := random.Index(uint32(len(nounKeys)))
	if err != nil {
		return "", false
	}
	return nouns[nounKeys[index]], true
}
