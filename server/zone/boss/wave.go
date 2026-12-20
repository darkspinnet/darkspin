package boss

import (
	"errors"
	"fmt"
	"math/rand/v2"

	"github.com/darkspinnet/darkspin/server/game"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// PreWaveTarget uses a separate run-seeded draw so retries cannot reroll the arena.
func PreWaveTarget(seed uint64, difficulty, markerID uint32, partySize int) int {
	chances := [...]int{10, 30, 50, 80}
	chance := chances[min(max(partySize, 1), len(chances))-1]
	random := rand.New(rand.NewPCG(seed, uint64(difficulty)<<32|uint64(markerID)))
	if random.IntN(100) >= chance {
		return 3
	}
	if random.IntN(100) < chance/2 {
		return 5
	}
	return 4
}

func (e *Session) finalWaveCount() int {
	if e.isInitialChain {
		return int(e.spawnRules.Resolved().InitialBossAddCount)
	}
	return len(e.firstWaveAddObjectIDs)
}

// PendingWaveOrdinal includes leader entry and the one reinforcement wave.
func (e *Session) PendingWaveOrdinal(leaderID uint32) int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if leaderID != e.leaderObjectID || !e.isLeaderDeferred || !e.isFollowupRequested ||
		e.phase == PhaseComplete || e.isFinalWaveAdmitted {
		return 0
	}
	if e.isLeaderAdmitted {
		return e.preWaveCount + 2
	}
	if e.phase == PhaseArming {
		return e.preWaveCount + 1
	}
	return 0
}

// PlanFollowup reuses the arena's opening anchors with fresh roster draws.
func (e *Session) PlanFollowup(director game.CampaignDirector, gameID uint32) ([]zonenpc.SpawnPlan, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if !e.isLeaderDeferred || !e.isFollowupRequested || e.isFinalWaveAdmitted {
		return nil, errors.New("boss wave unavailable")
	}
	count := len(e.firstWaveAddObjectIDs)
	ordinal := e.preWaveCount + 1
	if e.isLeaderAdmitted {
		if e.phase != PhaseActive {
			return nil, errors.New("boss inactive")
		}
		count = e.finalWaveCount()
		ordinal++
		if e.isInitialChain {
			plans, err := planInitialReinforcements(director, e.publication, gameID, uint32(ordinal), count)
			if err != nil {
				return nil, fmt.Errorf("initialReinforcements: %w", err)
			}
			return plans, nil
		}
	} else if e.phase != PhaseArming {
		return nil, errors.New("boss wave pending clear")
	} else if e.preWaveCount == e.preWaveTarget {
		return []zonenpc.SpawnPlan{e.plans[0].Clone()}, nil
	}
	entries := bossAddEntries(director)
	if len(entries) == 0 || len(e.firstWaveAddObjectIDs) == 0 {
		return nil, errors.New("boss wave roster unavailable")
	}
	random := initialAddRandom(director, gameID, e.publication.TriggerMarkerID, uint32(ordinal))
	plans := make([]zonenpc.SpawnPlan, count)
	for index := range plans {
		anchor := e.plans[1+index]
		choice, err := random.Index(uint32(len(entries)))
		if err != nil {
			return nil, fmt.Errorf("waveChoice[%d]: %w", index, err)
		}
		entry := entries[choice]
		plans[index] = zonenpc.SpawnPlan{
			Position: anchor.Position, Rotation: anchor.Rotation, LocusID: anchor.LocusID,
			MarkerSetName: anchor.MarkerSetName, Kind: anchor.Kind, Introduction: anchor.Introduction,
			NounName: entry.NounName, NPCProfile: entry.NPCProfile,
		}
	}
	return plans, nil
}
