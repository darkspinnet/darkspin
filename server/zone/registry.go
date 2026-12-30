package zone

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/darkspinnet/darkspin/server/game"
)

type Registry struct {
	mu             sync.RWMutex
	zones          map[uint64]*Zone
	nextGeneration uint64
}

func NewRegistry() *Registry {
	return &Registry{zones: make(map[uint64]*Zone)}
}

func (r *Registry) Resolve(
	id uint64, member Member, info ZoneInfo,
) (*Zone, bool, error) {
	if r == nil {
		return nil, false, errors.New("nil campaign zone registry")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	previous, isFound := r.zones[id]
	if isFound && previous.MatchesStage(info.Level, info.Difficulty, info.DirectorDefinition.StarLevel) {
		err := previous.Join(member)
		if err != nil {
			return nil, false, fmt.Errorf("instanceJoin: %w", err)
		}
		return previous, false, nil
	}
	if isFound && !previous.canAdvance(info) {
		return nil, false, errors.New("campaign zone stage mismatch")
	}
	r.nextGeneration++
	if r.nextGeneration == 0 {
		r.nextGeneration++
	}
	current, err := New(id, r.nextGeneration, info)
	if err != nil {
		return nil, false, fmt.Errorf("instanceCreate: %w", err)
	}
	current.registry = r
	err = current.Join(member)
	if err != nil {
		return nil, false, fmt.Errorf("instanceJoin: %w", err)
	}
	if isFound {
		previous.supersede()
	}
	r.zones[id] = current
	return current, true, nil
}

// MatchesStage prevents a continuing party from inheriting the previous
// mission's zone or authored rules while other players collect rewards there.
func (e *Zone) MatchesStage(level string, difficulty, starLevel uint32) bool {
	return e != nil && e.info.DirectorDefinition.StarLevel == starLevel && e.info.Difficulty == difficulty && strings.EqualFold(e.info.Level, level)
}

func (e *Zone) canAdvance(info ZoneInfo) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.info.RunSeed != info.RunSeed || !e.info.ResultVote.Snapshot().IsResolved {
		return false
	}
	if info.DirectorDefinition.StarLevel != 0 {
		return info.Difficulty == game.FinalCampaignStage && e.info.Difficulty == info.Difficulty &&
			info.ChainLevelIndex == e.info.ChainLevelIndex && info.Level != "" &&
			info.DirectorDefinition.StarLevel == e.info.DirectorDefinition.StarLevel+1
	}
	return info.Difficulty == e.info.Difficulty+1 && info.ChainLevelIndex == e.info.ChainLevelIndex+1
}

func (e *Zone) supersede() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.isSuperseded = true
	if e.info.Checkpoint != nil {
		e.info.Checkpoint.Discard(e.id)
	}
}

func (r *Registry) Get(id uint64) (*Zone, bool) {
	if r == nil || id == 0 {
		return nil, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	zone, isFound := r.zones[id]
	return zone, isFound
}

// Discard removes and stops one live zone regardless of retained membership.
// Launcher Start Fresh uses this boundary before deleting its durable
// checkpoint so an in-memory rejoin cannot resurrect the retired mission.
func (r *Registry) Discard(id uint64) bool {
	if r == nil || id == 0 {
		return false
	}
	r.mu.Lock()
	current, isFound := r.zones[id]
	if isFound {
		delete(r.zones, id)
	}
	r.mu.Unlock()
	if !isFound {
		return false
	}
	current.Discard()
	return true
}

func (r *Registry) retire(expected *Zone) {
	if r == nil || expected == nil {
		return
	}
	snapshot := expected.Snapshot()
	if snapshot.ID == 0 || len(snapshot.Members) != 0 {
		return
	}
	r.mu.Lock()
	if r.zones[snapshot.ID] == expected {
		delete(r.zones, snapshot.ID)
	}
	r.mu.Unlock()
}
