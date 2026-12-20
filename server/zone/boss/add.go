package boss

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
	zonepopulation "github.com/darkspinnet/darkspin/server/zone/population"
)

type bossAddRoster struct {
	entries          []game.CampaignDirectorEntry
	minionCount      int
	specialRemaining int
}

// Build 103 checks horde eligibility in sub_9F86D0. The majority limit is server policy.
func newBossAddRoster(director game.CampaignDirector, count int) bossAddRoster {
	if count == 0 {
		return bossAddRoster{}
	}
	minions := eligibleBossAdds(director, zonepopulation.PoolEntries(director, "minion"))
	if len(minions) == 0 {
		minions = eligibleBossAdds(director, zonepopulation.HordeEntries(director))
	}
	specials := eligibleBossAdds(director, zonepopulation.PoolEntries(director, "special"))
	return bossAddRoster{entries: append(minions, specials...), minionCount: len(minions), specialRemaining: (count - 1) / 2}
}

func (e *bossAddRoster) draw(random *sim.SimulatorRandom) (game.CampaignDirectorEntry, error) {
	count := len(e.entries)
	if e.specialRemaining <= 0 && e.minionCount > 0 {
		count = e.minionCount
	}
	index, err := random.Index(uint32(count))
	if err != nil {
		return game.CampaignDirectorEntry{}, fmt.Errorf("addIndex: %w", err)
	}
	if int(index) >= e.minionCount {
		e.specialRemaining--
	}
	return e.entries[index], nil
}

func eligibleBossAdds(director game.CampaignDirector, entries []game.CampaignDirectorEntry) []game.CampaignDirectorEntry {
	stage := max(uint32(1), director.Difficulty)
	eligibleEntries := make([]game.CampaignDirectorEntry, 0, len(entries))
	for _, entry := range CompleteEntries(entries, true) {
		if stage < entry.MinimumDifficulty || stage > entry.MaximumDifficulty {
			continue
		}
		eligibleEntries = append(eligibleEntries, entry)
	}
	return eligibleEntries
}

func expandOpeningMarkers(markers []game.CampaignDirectorMarker, count uint32) []game.CampaignDirectorMarker {
	expandedMarkers := make([]game.CampaignDirectorMarker, 0, len(markers)*int(count))
	for _, marker := range markers {
		positions := zonepopulation.GroupPositions([]game.Vec3{marker.Position}, int(count))
		for _, position := range positions {
			copyMarker := marker
			copyMarker.Position = position
			expandedMarkers = append(expandedMarkers, copyMarker)
		}
	}
	return expandedMarkers
}
