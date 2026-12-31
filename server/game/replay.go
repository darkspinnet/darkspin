package game

import (
	"context"
	"errors"
	"fmt"
	"math/bits"
	"strings"

	"github.com/darkspinnet/darkspin/server/sim"
)

// CampaignDestination separates the selected threat from the map played at it.
// The unlocked-map intersection and uniform unique-map draw are server policy.
type CampaignDestination struct {
	Level              string
	IsReplayRandomized bool
	IsNoReplay         bool
}

// SelectCampaignDestination runs after the complete party has been admitted,
// before publishing the shared destination. Restores retain their saved map.
func (e *Manager) SelectCampaignDestination(instance *Instance) error {
	if e == nil || instance == nil {
		return errors.New("campaign destination unavailable")
	}
	if instance.Info.Mode != ModeChain || instance.IsCheckpointRestore() {
		return nil
	}
	isPalaceWarp := instance.Info.IsWarped && instance.Info.Level == PalaceLevel
	if instance.Info.IsWarped && !isPalaceWarp {
		return nil
	}
	if isPalaceWarp && !e.levelAddons.IsPalaceEnabled {
		return errors.New("palace replay unavailable")
	}
	difficulty, err := resolveGameplayDifficulty(instance.Info)
	if err != nil {
		return fmt.Errorf("destinationDifficulty: %w", err)
	}
	players := instance.Players()
	completedStages := make([]uint32, 0, len(players))
	for _, player := range players {
		if player == nil {
			return errors.New("campaign destination member unavailable")
		}
		completedStages = append(completedStages, player.PresenceSnapshot().ChainProgression)
	}
	runSeed, err := e.campaignDestinationRunSeed(instance)
	if err != nil {
		return fmt.Errorf("destinationSeed: %w", err)
	}
	destination, err := e.campaignDestinationForSession(instance, difficulty, runSeed, completedStages, "")
	if err != nil {
		return fmt.Errorf("destinationSelect: %w", err)
	}
	instance.mu.Lock()
	instance.RunSeed = runSeed
	instance.isReplayWarp = isPalaceWarp && destination.IsReplayRandomized
	instance.Info.IsWarped = false
	instance.Info.Level = destination.Level
	instance.Info.IsReplayRandomized = destination.IsReplayRandomized
	instance.Info.IsNoReplay = destination.IsNoReplay
	instance.campaignDestinations = map[uint32]CampaignDestination{difficulty: destination}
	instance.mu.Unlock()
	return nil
}

func (e *Manager) campaignDestination(
	difficulty uint32, runSeed uint64, completedStages []uint32,
) (CampaignDestination, error) {
	destination, err := e.campaignDestinationAfter(difficulty, runSeed, completedStages, "")
	if err != nil {
		return CampaignDestination{}, fmt.Errorf("destinationInitial: %w", err)
	}
	return destination, nil
}

func (e *Manager) campaignDestinationAfter(
	difficulty uint32, runSeed uint64, completedStages []uint32, previousLevel string,
) (CampaignDestination, error) {
	level, isFound := e.ChainLevelForSelection(difficulty)
	if !isFound || len(completedStages) == 0 {
		return CampaignDestination{}, errors.New("campaign destination selection unavailable")
	}
	completed := completedStages[0]
	for _, progress := range completedStages[1:] {
		completed = min(completed, progress)
	}
	if uint64(difficulty) > uint64(completed)+1 {
		return CampaignDestination{}, errors.New("campaign difficulty locked for party")
	}
	if difficulty > completed {
		return CampaignDestination{Level: level}, nil
	}
	if runSeed == 0 {
		return CampaignDestination{}, errors.New("campaign destination seed unavailable")
	}
	levels := e.replayLevels(completed)
	// Replay policy avoids an immediate repeat without changing locked first
	// runs, retained offers, or the only available destination.
	if previousLevel != "" && len(levels) > 1 {
		candidates := make([]string, 0, len(levels))
		for _, candidate := range levels {
			if !strings.EqualFold(candidate, previousLevel) {
				candidates = append(candidates, candidate)
			}
		}
		levels = candidates
	}
	if len(levels) == 0 {
		return CampaignDestination{}, errors.New("campaign replay maps unavailable")
	}
	// Separate the map draw from creature and loot streams. The same run and
	// threat must produce the same destination for every party member.
	seed := runSeed ^ uint64(difficulty)*0x9e3779b97f4a7c15 ^ 0x7265706c6179
	return drawCampaignMap(levels, seed)
}

func drawCampaignMap(levels []string, seed uint64) (CampaignDestination, error) {
	seed ^= seed >> 30
	seed *= 0xbf58476d1ce4e5b9
	seed ^= seed >> 27
	seed *= 0x94d049bb133111eb
	seed ^= seed >> 31
	random := sim.NewSimulatorRandom(uint32(seed) ^ uint32(seed>>32))
	index, err := random.Index(uint32(len(levels)))
	if err != nil {
		return CampaignDestination{}, fmt.Errorf("destinationDraw: %w", err)
	}
	return CampaignDestination{Level: levels[index], IsReplayRandomized: true}, nil
}

func (e *Manager) endlessDestination(runSeed uint64, star uint32) (CampaignDestination, error) {
	if runSeed == 0 || star == 0 || star > 0xffff {
		return CampaignDestination{}, errors.New("invalid endless draw")
	}
	var levels []string
	for _, level := range e.unlockedCampaignLevels(FinalCampaignStage) {
		planet, variant, isFound := strings.Cut(strings.ToLower(level), "_")
		if !isFound || len(variant) != 1 || variant[0] < '1' || variant[0] > '4' {
			continue
		}
		switch planet {
		case "zelems", "nocturna", "verdanth", "cryos", "infinity", "scaldron":
			levels = append(levels, level)
		}
	}
	if len(levels) == 0 {
		return CampaignDestination{}, errors.New("no endless maps available")
	}
	seed := runSeed ^ uint64(star)*0x9e3779b97f4a7c15 ^ 0x656e646c657373
	destination, err := drawCampaignMap(levels, seed)
	if err != nil {
		return CampaignDestination{}, fmt.Errorf("endlessDraw: %w", err)
	}
	return destination, nil
}

func (e *Manager) replayLevels(completed uint32) []string {
	levels := e.unlockedCampaignLevels(completed)
	if completed > 0 && e.levelAddons.IsPalaceEnabled {
		levels = append(levels, PalaceLevel)
	}
	return levels
}

func (e *Manager) unlockedCampaignLevels(completed uint32) []string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if len(e.chainLevels) == 0 {
		return []string{InitialChainLevel}
	}
	count := min(uint64(len(e.chainLevels)), uint64(completed)+1)
	levels := make([]string, 0, count)
	seenLevels := make(map[string]struct{}, count)
	for _, reference := range e.chainLevels[:count] {
		level := strings.TrimSuffix(reference, ".Level")
		key := strings.ToLower(level)
		if key == "" || key == PalaceLevel {
			continue
		}
		if _, isSeen := seenLevels[key]; isSeen {
			continue
		}
		seenLevels[key] = struct{}{}
		levels = append(levels, level)
	}
	return levels
}

// ValidateCampaignAdmission never rerolls an already published destination.
func (e *Manager) ValidateCampaignAdmission(instance *Instance, completed uint32) error {
	if e == nil || instance == nil {
		return errors.New("campaign admission unavailable")
	}
	instance.mu.RLock()
	mode, isWarped := instance.Info.Mode, instance.Info.IsWarped
	isReplayRandomized, level := instance.Info.IsReplayRandomized, instance.Info.Level
	starLevel := instance.Info.StarLevel
	difficulty, err := resolveGameplayDifficulty(instance.Info)
	pendingDestinations := make(map[uint32]CampaignDestination)
	for stage, destination := range instance.campaignDestinations {
		if stage > difficulty && destination.IsReplayRandomized {
			pendingDestinations[stage] = destination
		}
	}
	instance.mu.RUnlock()
	if mode != ModeChain || isWarped {
		return nil
	}
	if err != nil {
		return fmt.Errorf("admissionDifficulty: %w", err)
	}
	if starLevel != 0 && completed < difficulty {
		return errors.New("endless requires completed campaign")
	}
	if uint64(difficulty) > uint64(completed)+1 {
		return errors.New("campaign difficulty locked")
	}
	if !isReplayRandomized && len(pendingDestinations) == 0 {
		return nil
	}
	unlockedLevels := make(map[string]struct{})
	for _, candidate := range e.replayLevels(completed) {
		unlockedLevels[strings.ToLower(candidate)] = struct{}{}
	}
	if isReplayRandomized {
		if difficulty > completed {
			return errors.New("campaign replay requires completed difficulty")
		}
		if _, isUnlocked := unlockedLevels[strings.ToLower(level)]; !isUnlocked {
			return errors.New("campaign replay destination locked")
		}
	}
	for stage, destination := range pendingDestinations {
		if stage > completed {
			return errors.New("campaign replay offer difficulty locked")
		}
		if _, isUnlocked := unlockedLevels[strings.ToLower(destination.Level)]; !isUnlocked {
			return errors.New("campaign replay offer destination locked")
		}
	}
	return nil
}

// ResolveCampaignDestination prepares the next offer without changing the
// current game. The result snapshot retains this choice until Continue.
func (e *GameplayJoin) ResolveCampaignDestination(
	ctx context.Context, binding GameplayBinding,
) (CampaignDestination, error) {
	if binding.IsSurvival {
		instance := e.gameManager.Game(binding.GameID)
		if instance == nil {
			return CampaignDestination{}, errors.New("survival game unavailable")
		}
		instance.mu.RLock()
		defer instance.mu.RUnlock()
		if !instance.Info.IsSurvival || instance.RunSeed != binding.RunSeed ||
			(binding.SurvivalRound != instance.Info.SurvivalRound && binding.SurvivalRound != instance.Info.SurvivalRound+1) {
			return CampaignDestination{}, errors.New("survival offer mismatch")
		}
		return CampaignDestination{Level: SurvivalLevel(binding.RunSeed, binding.SurvivalRound)}, nil
	}
	if binding.Difficulty < 2 {
		return CampaignDestination{}, errors.New("next campaign difficulty invalid")
	}
	completedStages, err := e.CampaignPartyCompletedStages(ctx, binding)
	if err != nil {
		return CampaignDestination{}, fmt.Errorf("destinationParty: %w", err)
	}
	instance := e.gameManager.Game(binding.GameID)
	if instance == nil {
		return CampaignDestination{}, errors.New("campaign destination game unavailable")
	}
	instance.mu.RLock()
	retained, isRetained := instance.campaignDestinations[binding.Difficulty]
	previousLevel := instance.Info.Level
	currentStar := instance.Info.StarLevel
	currentSeed := instance.RunSeed
	currentDestination := CampaignDestination{
		Level: previousLevel, IsReplayRandomized: instance.Info.IsReplayRandomized, IsNoReplay: instance.Info.IsNoReplay,
	}
	currentDifficulty, difficultyErr := resolveGameplayDifficulty(instance.Info)
	instance.mu.RUnlock()
	if difficultyErr != nil {
		return CampaignDestination{}, fmt.Errorf("offerDifficulty: %w", difficultyErr)
	}
	if binding.StarLevel != 0 {
		if binding.Difficulty != FinalCampaignStage || currentDifficulty != binding.Difficulty || binding.RunSeed != currentSeed ||
			(binding.StarLevel != currentStar && binding.StarLevel != currentStar+1) {
			return CampaignDestination{}, errors.New("endless offer mismatch")
		}
		if binding.StarLevel == currentStar {
			return currentDestination, nil
		}
		// The result preview precedes each player's first 18-4 progress write.
		for _, completed := range completedStages {
			if completed < FinalCampaignStage-1 {
				return CampaignDestination{}, errors.New("endless requires 18-4 access")
			}
		}
		destination, err := e.gameManager.endlessDestination(currentSeed, binding.StarLevel)
		if err != nil {
			return CampaignDestination{}, fmt.Errorf("endlessOffer: %w", err)
		}
		return destination, nil
	}
	isNoReplay := instance.IsNoReplayEnabled()
	if isRetained && (binding.Difficulty == currentDifficulty || retained.IsNoReplay == isNoReplay) {
		return retained, nil
	}
	// A completed mission may be offered before its progression transaction.
	// Account for that completion when validating the next unlocked threat.
	for index := range completedStages {
		completedStages[index] = max(completedStages[index], binding.Difficulty-1)
	}
	destination, err := e.gameManager.campaignDestinationForSession(
		instance, binding.Difficulty, binding.RunSeed, completedStages, previousLevel,
	)
	if err != nil {
		return CampaignDestination{}, fmt.Errorf("destinationResolve: %w", err)
	}
	instance.mu.Lock()
	defer instance.mu.Unlock()
	if retained, isRetained := instance.campaignDestinations[binding.Difficulty]; isRetained && retained.IsNoReplay == destination.IsNoReplay {
		return retained, nil
	}
	if instance.campaignDestinations == nil {
		instance.campaignDestinations = make(map[uint32]CampaignDestination)
	}
	instance.campaignDestinations[binding.Difficulty] = destination
	return destination, nil
}

// RetainCampaignDestination publishes an accepted Continue choice for rejoin.
// Repeated party acknowledgements of the same choice are idempotent.
func (e *GameplayJoin) RetainCampaignDestination(binding *GameplayBinding, cashOutMask uint32) (uint32, error) {
	if e == nil || e.gameManager == nil || e.userFinder == nil || binding == nil {
		return 0, errors.New("campaign retention unavailable")
	}
	user := e.userFinder.UserByID(int64(binding.UserID))
	instance := e.gameManager.Game(binding.GameID)
	if user == nil || instance == nil || user.CurrentGameID() != binding.GameID ||
		!instance.HasPlayer(int64(binding.UserID)) {
		return 0, errors.New("campaign retention member unavailable")
	}
	if binding.StarLevel != 0 {
		expected, err := e.gameManager.endlessDestination(binding.RunSeed, binding.StarLevel)
		if err != nil {
			return 0, fmt.Errorf("endlessRetain: %w", err)
		}
		if binding.Difficulty != FinalCampaignStage || binding.ChainLevelIndex != FinalCampaignStage ||
			binding.Level != expected.Level || !binding.IsReplayRandomized || binding.IsNoReplay || binding.IsWarped {
			return 0, errors.New("endless destination mismatch")
		}
	}
	instance.mu.Lock()
	defer instance.mu.Unlock()
	if instance.RunSeed != binding.RunSeed || instance.Info.Mode != ModeChain {
		return 0, errors.New("campaign retention run mismatch")
	}
	difficulty, err := resolveGameplayDifficulty(instance.Info)
	if err != nil {
		return 0, fmt.Errorf("retentionDifficulty: %w", err)
	}
	if instance.Info.IsSurvival || binding.IsSurvival {
		expected := difficulty
		if binding.SurvivalRound == instance.Info.SurvivalRound+1 {
			expected = min(FinalCampaignStage, difficulty+1)
		} else if binding.SurvivalRound != instance.Info.SurvivalRound {
			return 0, errors.New("survival round mismatch")
		}
		if !instance.Info.IsSurvival || !binding.IsSurvival || binding.Difficulty != expected ||
			binding.Level != SurvivalLevel(binding.RunSeed, binding.SurvivalRound) {
			return 0, errors.New("survival retention mismatch")
		}
		instance.Info.SurvivalRound = binding.SurvivalRound
		instance.Info.Level = binding.Level
		instance.Info.Attributes["SelectedDifficulty"] = fmt.Sprintf("%d", binding.Difficulty)
	} else if binding.StarLevel != 0 && binding.StarLevel == instance.Info.StarLevel+1 {
		if difficulty != FinalCampaignStage || instance.Info.IsWarped {
			return 0, errors.New("endless retention mismatch")
		}
		instance.Info.StarLevel = binding.StarLevel
		instance.Info.Level = binding.Level
		instance.Info.IsReplayRandomized = true
		instance.Info.IsNoReplay = false
	} else if binding.Difficulty == difficulty {
		if !strings.EqualFold(instance.Info.Level, binding.Level) ||
			instance.Info.IsReplayRandomized != binding.IsReplayRandomized || instance.Info.IsNoReplay != binding.IsNoReplay {
			return 0, errors.New("campaign retention destination mismatch")
		}
		if binding.StarLevel != instance.Info.StarLevel {
			return 0, errors.New("endless retention mismatch")
		}
	} else {
		if binding.StarLevel != 0 || binding.Difficulty != difficulty+1 || binding.Level == "" {
			return 0, errors.New("campaign retention stage mismatch")
		}
		instance.Info.Level = binding.Level
		instance.Info.IsReplayRandomized = binding.IsReplayRandomized
		instance.Info.IsNoReplay = binding.IsNoReplay
		instance.Info.Attributes["SelectedDifficulty"] = fmt.Sprintf("%d", binding.Difficulty)
	}
	instance.campaignCashOutMask |= cashOutMask & instance.playerMaskLocked()
	binding.PlayerMask = instance.playerMaskLocked()
	binding.ParticipantCount = uint16(bits.OnesCount32(binding.PlayerMask))
	binding.CombatParticipantCount = instance.combatParticipantCountLocked()
	departedMask := cashOutMask
	for _, bot := range instance.bots {
		ownerSlot, isFound := instance.slots[int64(bot.OwnerUserID)]
		if isFound && instance.campaignCashOutMask&(uint32(1)<<ownerSlot) != 0 {
			departedMask |= uint32(1) << bot.Slot
		}
	}
	return departedMask, nil
}

// IsNoReplayEnabled uses the host's login preference for the whole party.
// A mission already running retains its own IsNoReplay provenance.
func (e *Instance) IsNoReplayEnabled() bool {
	e.mu.RLock()
	host := e.players[e.hostUserID]
	e.mu.RUnlock()
	return host.IsNoReplayEnabled()
}

func (e *Manager) campaignDestinationForSession(
	instance *Instance, difficulty uint32, runSeed uint64, completedStages []uint32, previousLevel string,
) (CampaignDestination, error) {
	destination, err := e.campaignDestinationAfter(difficulty, runSeed, completedStages, previousLevel)
	if err != nil {
		return CampaignDestination{}, fmt.Errorf("sessionDestination: %w", err)
	}
	// Pin only the initial replay. A first clear leaves the warp queued.
	if previousLevel == "" && instance.Info.IsWarped && instance.Info.Level == PalaceLevel && destination.IsReplayRandomized {
		destination.Level = PalaceLevel
		return destination, nil
	}
	if !instance.IsNoReplayEnabled() {
		return destination, nil
	}
	level, isFound := e.ChainLevelForSelection(difficulty)
	if !isFound {
		return CampaignDestination{}, errors.New("authored campaign map unavailable")
	}
	return CampaignDestination{Level: level, IsNoReplay: true}, nil
}
