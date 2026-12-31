package zone

import (
	"time"

	"github.com/darkspinnet/darkspin/server/zone/npc"
)

type RoundCounters struct {
	Health, Energy, Obelisk, Revive, EquipmentDrop, Catalyst, XP uint32
	Rarities                                                     [7]uint32
	Peak, Cleared, Wave, BossMS, ClearMS                         uint32
}

type roundActivity struct {
	players                        map[uint64]RoundCounters
	waves                          map[uint32]int
	remaining                      [SurvivalWaveCount + 2]int
	starts                         [SurvivalWaveCount + 2]time.Duration
	peak, cleared, bossMS, clearMS uint32
}

// RegisterSurvivalWave tracks each spawn separately because successive waves can overlap.
func (e *Zone) RegisterSurvivalWave(wave int, plans []npc.SpawnPlan, elapsed time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	a := &e.roundActivity
	if a.waves == nil || wave > SurvivalWaveCount {
		a.waves = make(map[uint32]int)
	}
	a.starts[wave] = elapsed
	a.remaining[wave] = len(plans)
	for _, plan := range plans {
		a.waves[plan.ObjectID] = wave
	}
	a.peak = max(a.peak, uint32(len(a.waves)))
}

func (e *Zone) survivalDefeatLocked(id uint32, now time.Time) {
	a := &e.roundActivity
	wave, isTracked := a.waves[id]
	if !isTracked {
		return
	}
	delete(a.waves, id)
	a.remaining[wave]--
	if wave == 0 || a.remaining[wave] != 0 {
		return
	}
	duration := max(time.Millisecond, now.Sub(e.survival.startedAt)-a.starts[wave])
	ms := uint32(min(duration.Milliseconds(), int64(^uint32(0))))
	if wave > SurvivalWaveCount {
		a.bossMS = ms
		return
	}
	a.cleared++
	a.clearMS += ms
}

func (e *Zone) CountRoundEvent(userID uint64, event RoundCounters) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.roundActivity.players == nil {
		e.roundActivity.players = make(map[uint64]RoundCounters)
	}
	total := e.roundActivity.players[userID]
	total.Health += event.Health
	total.Energy += event.Energy
	total.Obelisk += event.Obelisk
	total.Revive += event.Revive
	total.EquipmentDrop += event.EquipmentDrop
	total.Catalyst += event.Catalyst
	e.roundActivity.players[userID] = total
}

func (e *Zone) RoundCounters(userID uint64) RoundCounters {
	e.mu.RLock()
	defer e.mu.RUnlock()
	a := &e.roundActivity
	total := a.players[userID]
	total.Peak, total.Cleared, total.BossMS, total.ClearMS = a.peak, a.cleared, a.bossMS, a.clearMS
	total.Wave = uint32(max(1, e.survival.Wave))
	if commit := e.experienceCommits[userID]; commit.IsCommitted {
		total.XP = commit.Amount
	}
	return total
}
