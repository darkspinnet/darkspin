package savebuffer

import (
	"context"
	"errors"
	"fmt"

	"github.com/darkspinnet/darkspin/server/sporenet"
)

// ListLeaderboardEntries overlays accepted writes, including those still
// pending when a player signs out. The gate prevents a write or archive from
// crossing the durable read and its overlay.
func (e *Repository) ListLeaderboardEntries(ctx context.Context) ([]sporenet.LeaderboardEntry, error) {
	repository, isSupported := e.store.(sporenet.LeaderboardRepository)
	if !isSupported {
		return nil, errors.New("leaderboard store unavailable")
	}
	err := e.acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("leaderboardGate: %w", err)
	}
	defer e.release()
	entries, err := repository.ListLeaderboardEntries(ctx)
	if err != nil {
		return nil, fmt.Errorf("leaderboardRead: %w", err)
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	for index, entry := range entries {
		pending, isPending := e.snapshots[entry.ID]
		if !isPending {
			continue
		}
		if pending.record != nil {
			entry = sporenet.LeaderboardEntryFromRecord(*pending.record)
		}
		entry.Stats = pending.statSnapshot
		entries[index] = entry
	}
	return entries, nil
}
