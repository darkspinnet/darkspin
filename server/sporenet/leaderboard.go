package sporenet

import (
	"context"
	"errors"
	"fmt"
)

// LeaderboardEntry contains only public identity and ranking data.
type LeaderboardEntry struct {
	ID               int64
	DisplayName      string
	XP               uint32
	ChainProgression uint32
	StarLevel        uint32
	Stats            PlayerStats
}

type LeaderboardRepository interface {
	ListLeaderboardEntries(context.Context) ([]LeaderboardEntry, error)
}

func LeaderboardEntryFromRecord(record UserRecord) LeaderboardEntry {
	return leaderboardEntry(record.Account, record.DisplayName, record.Stats)
}

func (e *User) LeaderboardEntry() LeaderboardEntry {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return leaderboardEntry(e.Account, e.DisplayName, e.Stats)
}

func leaderboardEntry(account Account, displayName string, stats PlayerStats) LeaderboardEntry {
	return LeaderboardEntry{
		ID: account.ID, DisplayName: displayName, XP: account.XP,
		ChainProgression: account.ChainProgression, StarLevel: account.StarLevel, Stats: stats,
	}
}

// LeaderboardEntries reads every unarchived profile and overlays the current
// live record for those players who are signed in.
func (e *UserManager) LeaderboardEntries(ctx context.Context) ([]LeaderboardEntry, error) {
	if e == nil || e.repository == nil || ctx == nil {
		return nil, errors.New("leaderboard store unavailable")
	}
	repository, isSupported := e.repository.(LeaderboardRepository)
	if !isSupported {
		return nil, errors.New("leaderboard query unavailable")
	}
	entries, err := repository.ListLeaderboardEntries(ctx)
	if err != nil {
		return nil, fmt.Errorf("leaderboardRead: %w", err)
	}
	activeEntriesByID := make(map[int64]LeaderboardEntry)
	for _, user := range e.Users() {
		if user != nil {
			entry := user.LeaderboardEntry()
			activeEntriesByID[entry.ID] = entry
		}
	}
	for index, entry := range entries {
		active, isActive := activeEntriesByID[entry.ID]
		if isActive {
			entries[index] = active
		}
	}
	return entries, nil
}
