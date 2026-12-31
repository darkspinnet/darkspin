package sqlstore

import (
	"context"
	"fmt"
	"strings"

	"github.com/darkspinnet/darkspin/server/activity"
)

func (e *Store) RecordMissionProgress(ctx context.Context, req activity.MissionProgress) error {
	tx, err := e.db.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("roundBegin: %w", err)
	}
	defer rollback(tx)
	if req.CashOutCount > 0 {
		err = execStatement(ctx, tx, `UPDATE activity_round_stat SET rewards = ?
 WHERE user_id = ? AND result_id = ? AND rewards = 0`, req.CashOutCount, req.UserID, req.ResultID)
		if err != nil {
			return fmt.Errorf("roundRewards: %w", err)
		}
		err = tx.Commit()
		if err != nil {
			return fmt.Errorf("rewardsSave: %w", err)
		}
		return nil
	}
	var completed int
	if req.IsCompleted {
		completed = 1
	}
	result, err := tx.ExecContext(ctx, tx.Rebind(`UPDATE activity_mode_round SET
 elapsed_second = CASE WHEN elapsed_second < ? THEN ? ELSE elapsed_second END,
 kill_count = CASE WHEN kill_count < ? THEN ? ELSE kill_count END,
 boss_count = CASE WHEN boss_count < ? THEN ? ELSE boss_count END,
 equipment_count = CASE WHEN equipment_count < ? THEN ? ELSE equipment_count END,
 dna_earned = CASE WHEN dna_earned < ? THEN ? ELSE dna_earned END, is_completed = ?
 WHERE user_id = ? AND result_id = ? AND is_completed = 0`),
		req.ElapsedSecond, req.ElapsedSecond, req.KillCount, req.KillCount, req.BossCount, req.BossCount,
		req.EquipmentCount, req.EquipmentCount, req.DNAEarned, req.DNAEarned, completed, req.UserID, req.ResultID)
	if err != nil {
		return fmt.Errorf("modeUpdate: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("modeAffected: %w", err)
	}
	if count > 1 {
		return fmt.Errorf("unexpected mode update count %d", count)
	}
	if count == 0 {
		return nil
	}
	maximum := "MAX"
	if e.isPostgres {
		maximum = "GREATEST"
	}
	// Only source-owned column names appear here. Monotone snapshots tolerate late clock writes.
	columns := []string{"defeat_wave", "peak", "cleared", "clear_ms", "boss_ms", "deaths", "revives", "health", "energy",
		"obelisks", "drops", "catalysts", "xp", "basic_count", "uncommon_count", "rare_count", "epic_count", "unique_count", "rare_unique", "epic_unique"}
	assignments := make([]string, len(columns))
	for index, column := range columns {
		assignments[index] = column + " = " + maximum + "(" + column + ", ?)"
	}
	err = execStatement(ctx, tx, "UPDATE activity_round_stat SET "+strings.Join(assignments, ", ")+" WHERE user_id = ? AND result_id = ?",
		req.DefeatWave, req.Peak, req.Cleared, req.ClearMS, req.BossMS, req.DeathCount, req.Revive, req.Health, req.Energy,
		req.Obelisk, req.EquipmentDrop, req.Catalyst, req.XP, req.Rarities[0], req.Rarities[1], req.Rarities[2], req.Rarities[3],
		req.Rarities[4], req.Rarities[5], req.Rarities[6], req.UserID, req.ResultID)
	if err != nil {
		return fmt.Errorf("roundCounters: %w", err)
	}
	if req.IsCompleted && req.BossMS > 0 {
		err = execStatement(ctx, tx, `INSERT INTO activity_survival_record (user_id,fastest_ms) VALUES (?,?)
 ON CONFLICT (user_id) DO UPDATE SET fastest_ms = excluded.fastest_ms
 WHERE excluded.fastest_ms < activity_survival_record.fastest_ms`, req.UserID, req.BossMS)
		if err != nil {
			return fmt.Errorf("recordTime: %w", err)
		}
	}
	err = tx.Commit()
	if err != nil {
		return fmt.Errorf("roundSave: %w", err)
	}
	return nil
}

const modeColumns = `SUM(CASE WHEN round_number = 1 THEN 1 ELSE 0 END) AS run_count,
 COUNT(*) AS round_count, SUM(is_completed) AS completed_count, MAX(round_number) AS highest_round,
 SUM(elapsed_second) AS elapsed_second, SUM(kill_count) AS kill_count, SUM(boss_count) AS boss_count,
 SUM(equipment_count) AS equipment_count, SUM(dna_earned) AS dna_earned`

// Keep only per-map personal totals after the mission detail retention window.
const archiveSurvival = `INSERT INTO activity_survival_archive
 (user_id, map_name, run_count, round_count, completed_count, highest_round, elapsed_second,
 kill_count, boss_count, equipment_count, dna_earned)
 SELECT user_id, map_name, ` + modeColumns + ` FROM activity_mode_round
 WHERE started_at < ? AND mode_name = 'survival' GROUP BY user_id, map_name
 ON CONFLICT (user_id, map_name) DO UPDATE SET
 run_count = activity_survival_archive.run_count + excluded.run_count,
 round_count = activity_survival_archive.round_count + excluded.round_count,
 completed_count = activity_survival_archive.completed_count + excluded.completed_count,
 highest_round = CASE WHEN activity_survival_archive.highest_round > excluded.highest_round
 THEN activity_survival_archive.highest_round ELSE excluded.highest_round END,
 elapsed_second = activity_survival_archive.elapsed_second + excluded.elapsed_second,
 kill_count = activity_survival_archive.kill_count + excluded.kill_count,
 boss_count = activity_survival_archive.boss_count + excluded.boss_count,
 equipment_count = activity_survival_archive.equipment_count + excluded.equipment_count,
 dna_earned = activity_survival_archive.dna_earned + excluded.dna_earned`

type modeRow struct {
	Mode           string `db:"mode_name"`
	Map            string `db:"arena"`
	RunCount       uint64 `db:"run_count"`
	RoundCount     uint64 `db:"round_count"`
	CompletedCount uint64 `db:"completed_count"`
	HighestRound   uint64 `db:"highest_round"`
	ElapsedSecond  uint64 `db:"elapsed_second"`
	KillCount      uint64 `db:"kill_count"`
	BossCount      uint64 `db:"boss_count"`
	EquipmentCount uint64 `db:"equipment_count"`
	DNAEarned      uint64 `db:"dna_earned"`
	IsLifetime     bool   `db:"is_lifetime"`
}

func readModeTotals(ctx context.Context, reader campaignSampleReader, req activity.Window, userID int64) ([]activity.ModeTotal, error) {
	query := `SELECT mode_name, CASE WHEN mode_name = 'survival' THEN map_name ELSE '' END AS arena,
 FALSE AS is_lifetime, ` + modeColumns + ` FROM activity_mode_round WHERE started_at >= ? AND started_at <= ?`
	args := []any{req.Since.Unix(), req.Until.Unix()}
	if userID > 0 {
		query += " AND user_id = ?"
		args = append(args, userID)
	}
	query += " GROUP BY 1, 2"
	if userID > 0 {
		query += ` UNION ALL SELECT mode_name, map_name, TRUE, ` + modeColumns + `
 FROM activity_mode_round WHERE user_id = ? AND mode_name = 'survival' AND started_at <= ? GROUP BY 1, 2
 UNION ALL SELECT 'survival', map_name, TRUE, run_count, round_count, completed_count, highest_round,
 elapsed_second, kill_count, boss_count, equipment_count, dna_earned FROM activity_survival_archive WHERE user_id = ?`
		args = append(args, userID, req.Until.Unix(), userID)
	}
	var rows []modeRow
	err := reader.SelectContext(ctx, &rows, reader.Rebind(query+" ORDER BY 1, 2, 3"), args...)
	if err != nil {
		return nil, fmt.Errorf("modeRead: %w", err)
	}
	totals := make([]activity.ModeTotal, 0, len(rows))
	for _, row := range rows {
		totals = append(totals, activity.ModeTotal(row))
	}
	return totals, nil
}
