package activity

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// MissionStart records accepted campaign participation, independently of its outcome.
type MissionStart struct {
	PartySize      uint16
	Squad          string
	SurvivalRound  uint32
	IsReplay       bool
	UserID         int64
	ResultID       uint64
	At             time.Time
	CampaignNumber uint32
	LevelNumber    uint32
	Map            string
	Difficulty     uint32
}

// MissionProgress is a cumulative observation, so retries cannot add a second kill or pickup.
type MissionProgress struct {
	DeathCount                                                     uint64
	DefeatWave, Peak, Cleared, ClearMS, BossMS                     uint32
	Health, Energy, Obelisk, Revive, EquipmentDrop, Catalyst, XP   uint32
	Rarities                                                       [7]uint32
	CashOutCount                                                   uint32
	UserID                                                         int64
	ResultID                                                       uint64
	ElapsedSecond, KillCount, BossCount, EquipmentCount, DNAEarned uint64
	IsCompleted                                                    bool
}

type RoundTotal struct {
	Mode                                                            string
	PartySize, Round, DefeatWave, Started, Completed                uint64
	Peak, Cleared, ClearMS, BossMS, BossCount, FastestMS            uint64
	Deaths, Revives, Health, Energy, Obelisks, Drops, Catalysts, XP uint64
	Basic, Uncommon, Rare, Epic, Unique, RareUnique, EpicUnique     uint64
	CashOuts, Rewards                                               uint64
}

type SurvivalLeader struct {
	Player, Squad, Map                           string
	PartySize, Round, Difficulty, BossMS, Deaths uint64
}

type ModeTotal struct {
	Mode, Map                                                      string
	RunCount, RoundCount, CompletedCount, HighestRound             uint64
	ElapsedSecond, KillCount, BossCount, EquipmentCount, DNAEarned uint64
	IsLifetime                                                     bool
}

type MissionProgressStore interface {
	RecordMissionProgress(context.Context, MissionProgress) error
}

func (e *Service) RecordMissionProgress(ctx context.Context, req MissionProgress) error {
	if ctx == nil || req.UserID <= 0 || req.ResultID == 0 || req.ResultID > math.MaxInt64 || req.BossCount > req.KillCount {
		return errors.New("invalid mission progress")
	}
	store, isSupported := e.store.(MissionProgressStore)
	if !isSupported {
		return errors.New("mission progress unavailable")
	}
	err := store.RecordMissionProgress(ctx, req)
	if err != nil {
		return fmt.Errorf("missionProgress: %w", err)
	}
	return nil
}

// MissionSample keeps unresolved starts separate from failures or abandonment.
type MissionSample struct {
	At              time.Time
	StartedCount    int64
	CompletedCount  int64
	UnresolvedCount int64
}

type MissionStore interface {
	BeginMission(context.Context, MissionStart) (bool, error)
}

func ValidateMissionStart(req MissionStart) error {
	if req.UserID <= 0 || req.ResultID == 0 || req.ResultID > math.MaxInt64 ||
		req.CampaignNumber == 0 || req.LevelNumber == 0 || req.LevelNumber > 4 ||
		req.At.IsZero() || req.At.Unix() <= 0 || len(req.Map) > 256 || strings.TrimSpace(req.Map) == "" {
		return errors.New("invalid mission start")
	}
	return nil
}

func (e *Service) BeginMission(ctx context.Context, req MissionStart) (bool, error) {
	if ctx == nil {
		return false, errors.New("nil mission context")
	}
	err := ValidateMissionStart(req)
	if err != nil {
		return false, fmt.Errorf("missionStart: %w", err)
	}
	store, isSupported := e.store.(MissionStore)
	if !isSupported {
		return false, errors.New("mission activity unavailable")
	}
	req.At = req.At.UTC()
	isBest, err := store.BeginMission(ctx, req)
	if err != nil {
		return false, fmt.Errorf("missionStore: %w", err)
	}
	return isBest, nil
}
