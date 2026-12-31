package gameplay

import (
	"context"
	"strings"
	"time"

	"github.com/darkspinnet/darkspin/server/activity"
	"github.com/darkspinnet/darkspin/server/game"
)

type campaignMissionProgression interface {
	ObserveCampaignMissionStart(context.Context, activity.MissionStart) (bool, error)
}

// A start describes the accepted server handshake, not measured active time.
// Checkpoint continuations retain CompletionID and therefore the original start.
func (e gameplayStatusRuntime) observeCampaignMissionStart(ctx context.Context, peerSession gameplayPeerSession) bool {
	if peerSession.binding.Mode != game.ModeChain || peerSession.binding.IsServerBot ||
		peerSession.zone == nil || peerSession.binding.UserID == 0 || peerSession.binding.ChainLevelIndex == 0 {
		return false
	}
	progression, isSupported := e.progression.(campaignMissionProgression)
	if !isSupported {
		return false
	}
	levelIndex := peerSession.binding.ChainLevelIndex
	var round uint32
	var heroes []string
	if peerSession.binding.IsSurvival {
		round = max(1, peerSession.binding.SurvivalRound)
		for _, hero := range peerSession.binding.Creatures {
			if hero.Name != "" {
				heroes = append(heroes, hero.Name)
			}
		}
	}
	observationCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	isBest, err := progression.ObserveCampaignMissionStart(observationCtx, activity.MissionStart{
		UserID: int64(peerSession.binding.UserID), ResultID: peerSession.zone.CompletionID(), At: time.Now().UTC(),
		CampaignNumber: (levelIndex-1)/4 + 1, LevelNumber: (levelIndex-1)%4 + 1,
		Map: peerSession.binding.Level, Difficulty: peerSession.binding.Difficulty,
		SurvivalRound: round, IsReplay: peerSession.binding.IsReplay,
		PartySize: max(1, peerSession.binding.CombatParticipantCount), Squad: strings.Join(heroes, " · "),
	})
	if err != nil && e.logger != nil {
		// Metrics never reject an otherwise accepted mission start.
		e.logger.Printf("Campaign participation observation failed: %v", err)
	}
	return err == nil && isBest
}

type missionProgressObserver interface {
	ObserveMissionProgress(context.Context, activity.MissionProgress) error
}

func (e *gameplaySessionRegistry) observeMissionExit(member gameplayPeerSession) {
	if member.binding.Mode != game.ModeChain || !member.stage.IsDungeon() || member.isRejoinPending ||
		member.chainResult != nil || (member.campaignClock != nil && member.campaignClock.isObservationFinished.Load()) {
		return
	}
	e.observeMissionProgress(member, e.now(), false)
}

func (e *gameplaySessionRegistry) observeMissionProgress(member gameplayPeerSession, now time.Time, isCompleted bool) {
	binding := member.binding
	if e.missionObserver == nil || binding.Mode != game.ModeChain || binding.IsServerBot ||
		binding.Slot >= 4 || member.zone == nil {
		return
	}
	stat := e.playerStatRecorder.SnapshotMission(binding)[binding.Slot]
	elapsed, equipment, dna := member.zone.MissionActivity(binding.UserID, now)
	counters := member.zone.RoundCounters(binding.UserID)
	var defeatWave uint32
	if binding.IsSurvival && !isCompleted && member.isZoneGameOver() {
		defeatWave = counters.Wave
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := e.missionObserver.ObserveMissionProgress(ctx, activity.MissionProgress{
		UserID: int64(binding.UserID), ResultID: member.zone.CompletionID(),
		ElapsedSecond: uint64(elapsed / time.Second), KillCount: stat.Kills, BossCount: stat.BossKills,
		EquipmentCount: uint64(equipment), DNAEarned: uint64(dna), IsCompleted: isCompleted,
		DeathCount: stat.Deaths, DefeatWave: defeatWave, Peak: counters.Peak, Cleared: counters.Cleared,
		ClearMS: counters.ClearMS, BossMS: counters.BossMS, Health: counters.Health, Energy: counters.Energy,
		Obelisk: counters.Obelisk, Revive: counters.Revive, EquipmentDrop: counters.EquipmentDrop,
		Catalyst: counters.Catalyst, XP: counters.XP, Rarities: counters.Rarities,
	})
	if err != nil && e.logger != nil {
		e.logger.Printf("Mission progress observation failed: %v", err)
	}
}

func (e *gameplaySessionRegistry) observeCashOut(ctx context.Context, userID int64, resultID uint64, count int) {
	if e.missionObserver == nil || count == 0 {
		return
	}
	err := e.missionObserver.ObserveMissionProgress(ctx, activity.MissionProgress{
		UserID: userID, ResultID: resultID, CashOutCount: uint32(count),
	})
	if err != nil && e.logger != nil {
		e.logger.Printf("Survival Cash Out observation failed: %v", err)
	}
}
