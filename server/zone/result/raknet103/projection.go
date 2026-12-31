package raknet103

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sporenet"
	"github.com/darkspinnet/darkspin/server/util"
	zonepreview "github.com/darkspinnet/darkspin/server/zone/preview"
	zoneresult "github.com/darkspinnet/darkspin/server/zone/result"
)

const (
	maximumCashOutRewards = 4
	// The server already resolved the party's fuel limit before voting.
	bypassContinuationLimit = int32(5)
)

type CashOutReceiptRequest struct {
	PlayerSlot         uint16
	Receipt            zoneresult.CashOutReceipt
	CompletedIndex     uint32
	PlanetsCompleted   uint8
	MedalCounts        [4]zoneresult.MedalCount
	DNAAwards          [4]uint32
	StartingExperience uint32
	FinalExperience    uint32
	PartyMembers       [4]CashOutParticipant
}

type CashOutParticipant struct {
	Receipt            zoneresult.CashOutReceipt
	StartingExperience uint32
	FinalExperience    uint32
}

func VotingEntry(gameTime uint64) ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.GameStateMessage{
		Data: raknet.GameStateData{
			GameTime: gameTime, State: raknet.GameChainVoting,
			Type: raknet.GameTypeChain,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("votingStateMarshal: %w", err)
	}
	return packet, nil
}

func VotingTransition() ([]byte, error) {
	packet, err := raknet.MarshalApplication(
		raknet.ChainGameTransitionMessage{Subtype: 0},
	)
	if err != nil {
		return nil, fmt.Errorf("votingTransitionMarshal: %w", err)
	}
	return packet, nil
}

func Vote(snapshot zoneresult.Snapshot) ([]byte, error) {
	packet, err := VoteWithCountdown(snapshot, float32(zoneresult.VoteDuration.Seconds()))
	if err != nil {
		return nil, fmt.Errorf("voteCountdown: %w", err)
	}
	return packet, nil
}

func VoteWithCountdown(snapshot zoneresult.Snapshot, seconds float32) ([]byte, error) {
	if seconds <= 0 || math.IsNaN(float64(seconds)) || math.IsInf(float64(seconds), 0) {
		return nil, errors.New("vote countdown invalid")
	}
	if snapshot.ResultID == 0 || snapshot.Level == "" ||
		snapshot.CompletedIndex == 0 || snapshot.NextLevel == "" ||
		snapshot.Phase != zoneresult.ChainVoting ||
		snapshot.EnemyNouns == [6]uint32{} ||
		snapshot.PlanetsCompleted == 0 {
		return nil, errors.New("vote snapshot invalid")
	}
	nextDifficulty := snapshot.NextDifficulty()
	continuationLimit := bypassContinuationLimit
	if snapshot.IsTerminal {
		// The client prices completed loot from NextDifficulty-1. Stop
		// continuation through its independent limit, preserving that preview.
		continuationLimit = 0
	}
	presentation := zonepreview.CampaignPresentation(
		snapshot.CompletedIndex, !snapshot.IsReplayRandomized,
	)
	// Build 103 sub_448F70 plays record+0x45 when progression equals
	// record+4 minus one. Narration therefore introduces the offered level;
	// using the completed level repeats its introduction one mission late.
	nextPresentation := zonepreview.CampaignPresentation(nextDifficulty, false)
	if snapshot.IsSurvival || snapshot.IsReplayRandomized || snapshot.StarLevel != 0 {
		presentation.CurrentMovie = 0
		presentation.CurrentVoice = 0
	}
	if snapshot.IsSurvival || snapshot.IsNextReplayRandomized || snapshot.NextStarLevel != 0 {
		// Story scenes belong to authored progression maps. A replay offer
		// retains its sampled destination without introducing another planet.
		presentation.NextMovie = 0
		nextPresentation = zonepreview.Presentation{}
	}
	currentVoice := presentation.CurrentVoice
	if currentVoice == 0 {
		currentVoice = presentation.CurrentMovie
	}
	message := raknet.ChainVoteMessage{
		// Build 103 labels these two wire slots opposite their recovered field
		// names: the current card reads NextLevel and the continue card reads
		// CurrentLevel.
		CurrentLevel:       util.HashID(snapshot.NextLevel + ".Level"),
		NextDifficulty:     nextDifficulty,
		StarLevel:          snapshot.NextStarLevel,
		TimeRemaining:      seconds,
		PlanetsRepresented: snapshot.PlanetsCompleted,
		EnemyNouns:         snapshot.EnemyNouns,
		FirstPresentation: [3]uint32{
			0,
			presentation.CurrentMovie,
			currentVoice,
		},
		FirstVoice:        nextPresentation.CurrentVoice,
		ContinuationLimit: continuationLimit,
		ResultDifficulty:  snapshot.Difficulty,
		DNAAwards:         snapshot.DNAAwards,
		XPAwards:          snapshot.XPAwards,
		ChainStats:        projectPlayerStats(snapshot.ChainStats),
		RoundStats:        projectPlayerStats(snapshot.RoundStats),
		CompletionSeconds: uint32(min(max(0, snapshot.CompletionDuration/time.Second), math.MaxInt32)),
		NextPresentation: [3]uint32{
			// Build 103 sub_449090 reads record+0xd9 as its preferred
			// interlevel camera; the following fields cannot start it.
			presentation.NextMovie,
			presentation.NextMovie,
			presentation.NextMovie,
		},
		NextLevel: util.HashID(snapshot.Level + ".Level"),
	}
	packet, err := raknet.MarshalApplication(message)
	if err != nil {
		return nil, fmt.Errorf("voteMarshal: %w", err)
	}
	return packet, nil
}

func projectPlayerStats(stats [4]zoneresult.PlayerStat) [4]raknet.ChainPlanetStat {
	var projected [4]raknet.ChainPlanetStat
	for slot, stat := range stats {
		projected[slot] = raknet.ChainPlanetStat{
			Kills: uint32(min(stat.Kills, math.MaxUint32)), DamageDealt: float32(stat.DamageDealt),
			DamageTaken: float32(stat.DamageTaken), HealingDone: float32(stat.HealingDone),
			HealingReceived: float32(stat.HealingReceived),
		}
	}
	return projected
}

func CashOutRoute(isStayingInParty bool) ([]byte, error) {
	packet, err := raknet.MarshalApplication(
		raknet.ChainVoteRouteMessage{IsStayingInParty: isStayingInParty},
	)
	if err != nil {
		return nil, fmt.Errorf("cashOutRouteMarshal: %w", err)
	}
	return packet, nil
}

func CashOutReceipt(req CashOutReceiptRequest) ([]byte, error) {
	recipient := CashOutParticipant{
		Receipt: req.Receipt, StartingExperience: req.StartingExperience, FinalExperience: req.FinalExperience,
	}
	if int(req.PlayerSlot) >= len(req.MedalCounts) || !isValidCashOutParticipant(recipient) ||
		req.CompletedIndex == 0 || req.PlanetsCompleted == 0 {
		return nil, errors.New("cash out receipt invalid")
	}
	message := raknet.ChainCashOutMessage{
		PlanetsCompleted: int32(req.PlanetsCompleted),
	}
	members := req.PartyMembers
	members[req.PlayerSlot] = recipient
	for playerIndex, medalCount := range req.MedalCounts {
		message.DNAAwards[playerIndex] = int32(min(req.DNAAwards[playerIndex], math.MaxInt32))
		if medalCount.Gold > math.MaxInt32 || medalCount.Silver > math.MaxInt32 ||
			medalCount.Bronze > math.MaxInt32 {
			return nil, fmt.Errorf("cashOutMedals[%d]: overflow", playerIndex)
		}
		message.GoldMedalCounts[playerIndex] = int32(medalCount.Gold)
		message.SilverMedalCounts[playerIndex] = int32(medalCount.Silver)
		message.BronzeMedalCounts[playerIndex] = int32(medalCount.Bronze)
		member := members[playerIndex]
		isDailyBonusGranted := false
		if member.Receipt.ResultID == req.Receipt.ResultID && isValidCashOutParticipant(member) {
			message.StartingExperiences[playerIndex] = int32(min(member.StartingExperience, sporenet.MaximumClientExperience))
			message.FinalExperiences[playerIndex] = int32(min(member.FinalExperience, sporenet.MaximumClientExperience))
			isDailyBonusGranted = member.Receipt.IsDailyBonusGranted
			for index, part := range member.Receipt.Parts {
				roll := int32(zoneresult.CashOutRewardRoll(member.Receipt.ResultID, index))
				message.Rewards[playerIndex][index] = raknet.ChainCashOutReward{
					Rigblock: part.RigblockAssetHash, Suffix: part.SuffixAssetHash,
					Prefix: part.PrefixAssetHash, Prefix2: part.PrefixSecondaryAssetHash,
					Level: int32(part.Level), Rarity: int32(part.Rarity), Roll: roll,
				}
			}
		}
		rarityBands := zoneresult.CashOutRarityBands(
			req.CompletedIndex, req.PlanetsCompleted, medalCount,
			isDailyBonusGranted,
		)
		message.UpperRarityBoundaries[playerIndex] = int32(rarityBands.RareChance)
		message.LowerRarityBoundaries[playerIndex] = int32(rarityBands.PurifiedChance)
		message.AreCashoutBonusesGiven[playerIndex] = isDailyBonusGranted
	}
	packet, err := raknet.MarshalApplication(message)
	if err != nil {
		return nil, fmt.Errorf("cashOutMarshal: %w", err)
	}
	return packet, nil
}

func isValidCashOutParticipant(member CashOutParticipant) bool {
	receipt := member.Receipt
	if !receipt.IsCommitted || receipt.ResultID == 0 || receipt.ChainProgression == 0 ||
		len(receipt.Parts) == 0 || len(receipt.Parts) > maximumCashOutRewards ||
		member.FinalExperience < member.StartingExperience {
		return false
	}
	for _, part := range receipt.Parts {
		if part.RigblockAssetHash == 0 {
			return false
		}
	}
	return true
}
