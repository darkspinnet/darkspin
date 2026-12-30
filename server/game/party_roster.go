package game

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/darkspinnet/darkspin/server/sim"
)

// CampaignPartyCompletedStages snapshots every game member, including members who
// have not connected a gameplay peer yet. Progress belongs to the account;
// individual transport sessions must not choose different party rosters.
func (e *GameplayJoin) CampaignPartyCompletedStages(
	ctx context.Context, req GameplayBinding,
) ([]uint32, error) {
	if e == nil || e.gameManager == nil || e.userFinder == nil || ctx == nil {
		return nil, errors.New("party progress dependency unavailable")
	}
	err := ctx.Err()
	if err != nil {
		return nil, fmt.Errorf("partyContext: %w", err)
	}
	user := e.userFinder.UserByID(int64(req.UserID))
	if user == nil || user.CurrentGameID() != req.GameID {
		return nil, fmt.Errorf("partyUser: %w", ErrGameplayUserNotFound)
	}
	instance := e.gameManager.Game(req.GameID)
	if instance == nil {
		return nil, fmt.Errorf("partyGame: %w", ErrGameplayGameNotFound)
	}
	slot, isMember := instance.PlayerSlot(int64(req.UserID))
	if !isMember || slot != req.Slot {
		return nil, fmt.Errorf("partySlot: %w", ErrGameplaySlotNotFound)
	}
	players := instance.Players()
	if len(players) == 0 {
		return nil, errors.New("party has no members")
	}
	completedStages := make([]uint32, 0, len(players))
	for _, player := range players {
		if player == nil {
			return nil, errors.New("party member unavailable")
		}
		if instance.IsCampaignCashOut(player.Account.ID) {
			continue
		}
		completedStages = append(completedStages, player.PresenceSnapshot().ChainProgression)
	}
	return completedStages, nil
}

type replayStage struct {
	difficulty uint32
	star       uint32
}

// ReplayExclusions freezes the party's previous minions on first preview.
func (e *GameplayJoin) ReplayExclusions(binding GameplayBinding) ([]string, error) {
	instance := e.gameManager.Game(binding.GameID)
	if instance == nil {
		return nil, fmt.Errorf("replayGame: %w", ErrGameplayGameNotFound)
	}
	instance.mu.Lock()
	defer instance.mu.Unlock()
	stage := replayStage{binding.Difficulty, binding.StarLevel}
	if names, isSet := instance.replayExclusionsByStage[stage]; isSet {
		return slices.Clone(names), nil
	}
	var names []string
	for id, player := range instance.players {
		if player == nil || instance.campaignCashOutMask&(uint32(1)<<instance.slots[id]) != 0 {
			continue
		}
		for _, name := range player.LastReplayMinions() {
			if name != "" && !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	if instance.replayExclusionsByStage == nil {
		instance.replayExclusionsByStage = make(map[replayStage][]string)
	}
	instance.replayExclusionsByStage[stage] = names
	return slices.Clone(names), nil
}

// RememberReplayMinions advances history on zone admission, never on preview.
func (e *GameplayJoin) RememberReplayMinions(binding GameplayBinding, director CampaignDirector) {
	if !director.IsReplay || binding.IsServerBot || binding.IsWarped || binding.Mode != ModeChain {
		return
	}
	user := e.userFinder.UserByID(int64(binding.UserID))
	if user == nil {
		return
	}
	for _, pool := range director.Pools {
		if !strings.EqualFold(pool.ConfigKind, "minion") || len(pool.Entries) == 0 {
			continue
		}
		var names [3]string
		for index, entry := range pool.Entries[:min(len(names), len(pool.Entries))] {
			names[index] = replayMinionFamily(entry.NounName)
		}
		user.RememberReplayMinions(binding.GameID, names)
		return
	}
}

// sub_9F6DB0 compares each member's native campaign progress to the full
// stage. This predicate does not decide whether first-time mode is enabled.
func isPartyBelowStage(completedStages []uint32, stage uint32) bool {
	for _, progress := range completedStages {
		if progress < stage {
			return true
		}
	}
	return false
}

// sub_9F6640 draws at most three first-time minions and specials. The caller
// falls back to normal composition when the filtered minion list is empty,
// regardless of whether any first-time special qualifies.
func selectFirstTimeRoster(
	director CampaignDirector, random *sim.SimulatorRandom,
) (CampaignDirector, error) {
	pools := append([]CampaignDirectorPool(nil), director.Pools...)
	isMinionFound := false
	for poolIndex := range pools {
		pool := &pools[poolIndex]
		if !strings.EqualFold(pool.ConfigurationName, "firstTimeConfig") ||
			(!strings.EqualFold(pool.ConfigKind, "minion") && !strings.EqualFold(pool.ConfigKind, "special")) {
			continue
		}
		entries := make([]CampaignDirectorEntry, 0, len(pool.Entries))
		for _, entry := range pool.Entries {
			if director.Difficulty >= entry.MinimumDifficulty && director.Difficulty <= entry.MaximumDifficulty {
				entries = append(entries, entry)
			}
		}
		if len(entries) > 3 {
			err := shuffleCampaignRoster(entries, random)
			if err != nil {
				return CampaignDirector{}, fmt.Errorf("firstTimeShuffle: %w", err)
			}
			entries = entries[:3]
		}
		pool.Entries = entries
		if strings.EqualFold(pool.ConfigKind, "minion") && len(entries) != 0 {
			isMinionFound = true
		}
	}
	director.Pools = pools
	director.IsFirstTimeRosterSelected = isMinionFound
	return director, nil
}
