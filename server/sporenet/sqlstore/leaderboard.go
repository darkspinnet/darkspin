package sqlstore

import (
	"context"
	"errors"
	"fmt"

	"github.com/darkspinnet/darkspin/server/sporenet"
)

// ListLeaderboardEntries includes profiles without a stats row and excludes
// archived accounts. This query is shared by SQLite and PostgreSQL.
func (e *Repository) ListLeaderboardEntries(ctx context.Context) ([]sporenet.LeaderboardEntry, error) {
	if ctx == nil {
		return nil, errors.New("nil context")
	}
	rows, err := e.db.QueryxContext(ctx, `SELECT player.id, player.display_name, player.xp,
		player.chain_progression, player.star_level, COALESCE(stat.pve_total_kill, 0), COALESCE(stat.pve_death, 0),
		COALESCE(stat.pve_damage_maximum, 0), COALESCE(stat.pve_healing_maximum, 0),
		COALESCE(stat.pvp_win, 0), COALESCE(stat.pvp_player_kill, 0),
		COALESCE(stat.pvp_damage_maximum, 0), COALESCE(stat.pvp_healing_maximum, 0)
		FROM "user" AS player LEFT JOIN user_stat AS stat ON stat.user_id = player.id
		WHERE player.trmt_id = 0`)
	if err != nil {
		return nil, fmt.Errorf("leaderboardQuery: %w", err)
	}
	entries := make([]sporenet.LeaderboardEntry, 0)
	for rows.Next() {
		var entry sporenet.LeaderboardEntry
		stats := &entry.Stats
		err = rows.Scan(&entry.ID, &entry.DisplayName, &entry.XP, &entry.ChainProgression, &entry.StarLevel,
			&stats.PVETotalKill, &stats.PVEDeath, &stats.PVEDamageMaximum, &stats.PVEHealingMaximum,
			&stats.PVPWin, &stats.PVPPlayerKill, &stats.PVPDamageMaximum, &stats.PVPHealingMaximum)
		if err != nil {
			closeErr := rows.Close()
			return nil, fmt.Errorf("leaderboardScan: %w", errors.Join(err, closeErr))
		}
		entries = append(entries, entry)
	}
	err = rows.Err()
	closeErr := rows.Close()
	if err != nil || closeErr != nil {
		return nil, fmt.Errorf("leaderboardRows: %w", errors.Join(err, closeErr))
	}
	return entries, nil
}
