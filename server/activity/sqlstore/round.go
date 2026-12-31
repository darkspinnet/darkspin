package sqlstore

import (
	"context"
	"fmt"

	"github.com/darkspinnet/darkspin/server/activity"
)

type roundRow struct {
	Mode       string `db:"mode_name"`
	PartySize  uint64 `db:"party_size"`
	Round      uint64 `db:"round_number"`
	DefeatWave uint64 `db:"defeat_wave"`
	Started    uint64 `db:"started"`
	Completed  uint64 `db:"completed"`
	Peak       uint64 `db:"peak"`
	Cleared    uint64 `db:"cleared"`
	ClearMS    uint64 `db:"clear_ms"`
	BossMS     uint64 `db:"boss_ms"`
	BossCount  uint64 `db:"boss_count"`
	FastestMS  uint64 `db:"fastest_ms"`
	Deaths     uint64 `db:"deaths"`
	Revives    uint64 `db:"revives"`
	Health     uint64 `db:"health"`
	Energy     uint64 `db:"energy"`
	Obelisks   uint64 `db:"obelisks"`
	Drops      uint64 `db:"drops"`
	Catalysts  uint64 `db:"catalysts"`
	XP         uint64 `db:"xp"`
	Basic      uint64 `db:"basic_count"`
	Uncommon   uint64 `db:"uncommon_count"`
	Rare       uint64 `db:"rare_count"`
	Epic       uint64 `db:"epic_count"`
	Unique     uint64 `db:"unique_count"`
	RareUnique uint64 `db:"rare_unique"`
	EpicUnique uint64 `db:"epic_unique"`
	CashOuts   uint64 `db:"cash_outs"`
	Rewards    uint64 `db:"rewards"`
}

func readRoundTotals(ctx context.Context, reader campaignSampleReader, req activity.Window, userID int64) ([]activity.RoundTotal, error) {
	query := `SELECT mode_name, party_size, round_number, defeat_wave, COUNT(*) AS started,
 SUM(is_completed) AS completed, MAX(peak) AS peak, SUM(cleared) AS cleared, SUM(clear_ms) AS clear_ms,
 SUM(boss_ms) AS boss_ms, COUNT(NULLIF(boss_ms,0)) AS boss_count, COALESCE(MIN(NULLIF(boss_ms,0)),0) AS fastest_ms,
 SUM(deaths) AS deaths, SUM(revives) AS revives, SUM(health) AS health, SUM(energy) AS energy,
 SUM(obelisks) AS obelisks, SUM(drops) AS drops, SUM(catalysts) AS catalysts, SUM(xp) AS xp,
 SUM(basic_count) AS basic_count, SUM(uncommon_count) AS uncommon_count, SUM(rare_count) AS rare_count,
 SUM(epic_count) AS epic_count, SUM(unique_count) AS unique_count, SUM(rare_unique) AS rare_unique,
 SUM(epic_unique) AS epic_unique, COUNT(NULLIF(rewards,0)) AS cash_outs, SUM(rewards) AS rewards
 FROM activity_mode_round m JOIN activity_round_stat s USING (user_id,result_id)
 WHERE started_at >= ? AND started_at <= ?`
	args := []any{req.Since.Unix(), req.Until.Unix()}
	if userID > 0 {
		query += " AND m.user_id = ?"
		args = append(args, userID)
	}
	var rows []roundRow
	err := reader.SelectContext(ctx, &rows, reader.Rebind(query+" GROUP BY 1,2,3,4 ORDER BY 1,2,3,4"), args...)
	if err != nil {
		return nil, fmt.Errorf("roundRead: %w", err)
	}
	totals := make([]activity.RoundTotal, len(rows))
	for index, row := range rows {
		totals[index] = activity.RoundTotal(row)
	}
	return totals, nil
}

type leaderRow struct {
	Player     string `db:"display_name"`
	Squad      string `db:"squad"`
	Map        string `db:"map_name"`
	PartySize  uint64 `db:"party_size"`
	Round      uint64 `db:"round_number"`
	Difficulty uint64 `db:"difficulty"`
	BossMS     uint64 `db:"boss_ms"`
	Deaths     uint64 `db:"deaths"`
}

func readSurvivalLeaders(ctx context.Context, reader campaignSampleReader, req activity.Window) ([]activity.SurvivalLeader, error) {
	const query = `WITH attempts AS (
 SELECT m.user_id, u.display_name, s.squad, m.map_name, s.party_size, m.round_number, s.difficulty,
 s.boss_ms, s.deaths, CASE WHEN s.party_size > 1 THEN 1 ELSE 0 END AS bracket,
 ROW_NUMBER() OVER (PARTITION BY m.user_id, CASE WHEN s.party_size > 1 THEN 1 ELSE 0 END
 ORDER BY m.round_number DESC, s.boss_ms, s.deaths, m.started_at, m.result_id) AS personal_rank
 FROM activity_mode_round m JOIN activity_round_stat s USING (user_id,result_id)
 JOIN "user" u ON u.id = m.user_id
 WHERE m.mode_name = 'survival' AND m.started_at >= ? AND m.started_at <= ? AND m.is_completed = 1
 AND s.boss_ms > 0 AND u.trmt_id = 0
 ), ranked AS (
 SELECT attempts.*, ROW_NUMBER() OVER (PARTITION BY bracket ORDER BY round_number DESC, boss_ms, deaths, user_id) AS place
 FROM attempts WHERE personal_rank = 1)
 SELECT display_name,squad,map_name,party_size,round_number,difficulty,boss_ms,deaths
 FROM ranked WHERE place <= 10 ORDER BY bracket,place`
	var rows []leaderRow
	err := reader.SelectContext(ctx, &rows, reader.Rebind(query), req.Since.Unix(), req.Until.Unix())
	if err != nil {
		return nil, fmt.Errorf("leaderRead: %w", err)
	}
	leaders := make([]activity.SurvivalLeader, len(rows))
	for index, row := range rows {
		leaders[index] = activity.SurvivalLeader(row)
	}
	return leaders, nil
}
