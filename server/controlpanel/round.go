package controlpanel

import "github.com/darkspinnet/darkspin/server/activity"

type roundTotalDTO struct {
	Mode       string `json:"mode"`
	PartySize  uint64 `json:"party_size"`
	Round      uint64 `json:"round"`
	DefeatWave uint64 `json:"defeat_wave"`
	Started    uint64 `json:"started"`
	Completed  uint64 `json:"completed"`
	Peak       uint64 `json:"peak"`
	Cleared    uint64 `json:"cleared"`
	ClearMS    uint64 `json:"clear_ms"`
	BossMS     uint64 `json:"boss_ms"`
	BossCount  uint64 `json:"boss_count"`
	FastestMS  uint64 `json:"fastest_ms"`
	Deaths     uint64 `json:"deaths"`
	Revives    uint64 `json:"revives"`
	Health     uint64 `json:"health"`
	Energy     uint64 `json:"energy"`
	Obelisks   uint64 `json:"obelisks"`
	Drops      uint64 `json:"drops"`
	Catalysts  uint64 `json:"catalysts"`
	XP         uint64 `json:"xp"`
	Basic      uint64 `json:"basic"`
	Uncommon   uint64 `json:"uncommon"`
	Rare       uint64 `json:"rare"`
	Epic       uint64 `json:"epic"`
	Unique     uint64 `json:"unique"`
	RareUnique uint64 `json:"rare_unique"`
	EpicUnique uint64 `json:"epic_unique"`
	CashOuts   uint64 `json:"cash_outs"`
	Rewards    uint64 `json:"rewards"`
}

func roundTotalDTOs(rows []activity.RoundTotal) []roundTotalDTO {
	responses := make([]roundTotalDTO, len(rows))
	for i, row := range rows {
		responses[i] = roundTotalDTO{
			Mode: row.Mode, PartySize: row.PartySize, Round: row.Round, DefeatWave: row.DefeatWave,
			Started: row.Started, Completed: row.Completed, Peak: row.Peak, Cleared: row.Cleared,
			ClearMS: row.ClearMS, BossMS: row.BossMS, BossCount: row.BossCount, FastestMS: row.FastestMS,
			Deaths: row.Deaths, Revives: row.Revives, Health: row.Health, Energy: row.Energy,
			Obelisks: row.Obelisks, Drops: row.Drops, Catalysts: row.Catalysts, XP: row.XP,
			Basic: row.Basic, Uncommon: row.Uncommon, Rare: row.Rare, Epic: row.Epic,
			Unique: row.Unique, RareUnique: row.RareUnique, EpicUnique: row.EpicUnique, CashOuts: row.CashOuts,
			Rewards: row.Rewards,
		}
	}
	return responses
}

type survivalLeaderDTO struct {
	Player     string `json:"player"`
	Squad      string `json:"squad"`
	Map        string `json:"map"`
	PartySize  uint64 `json:"party_size"`
	Round      uint64 `json:"round"`
	Difficulty uint64 `json:"difficulty"`
	BossMS     uint64 `json:"boss_ms"`
	Deaths     uint64 `json:"deaths"`
}

func survivalLeaderDTOs(rows []activity.SurvivalLeader) []survivalLeaderDTO {
	responses := make([]survivalLeaderDTO, len(rows))
	for i, row := range rows {
		responses[i] = survivalLeaderDTO{
			Player: row.Player, Squad: row.Squad, Map: row.Map, PartySize: row.PartySize,
			Round: row.Round, Difficulty: row.Difficulty, BossMS: row.BossMS, Deaths: row.Deaths,
		}
	}
	return responses
}
