package main

type RemoteControlRoundTotal struct {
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
type RemoteControlSurvivalLeader struct {
	Player     string `json:"player"`
	Squad      string `json:"squad"`
	Map        string `json:"map"`
	PartySize  uint64 `json:"party_size"`
	Round      uint64 `json:"round"`
	Difficulty uint64 `json:"difficulty"`
	BossMS     uint64 `json:"boss_ms"`
	Deaths     uint64 `json:"deaths"`
}
