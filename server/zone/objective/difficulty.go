package objective

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
)

// NewDifficultySession binds the current campaign difficulty before any
// packaged objective initializer runs. The catalog inputs remain immutable so
// simultaneous zones can evaluate their own difficulty-dependent thresholds.
// Native GetMajorDifficulty uses the authored campaign minor-stage count, the
// same one-based stage decomposition used by campaign reward progression.
func NewDifficultySession(
	ctx context.Context, inputs []sim.LuaObjectiveInput,
	objects []game.CampaignScriptObject, playerIndex uint8,
	difficulty, minorStageCount uint32, healthMultiplier float64,
	mode game.Mode, runSeed uint64, saved []sim.ObjectiveSnapshot,
	poolIDs []uint32, destructibleCount int,
) (*Session, error) {
	if difficulty == 0 {
		return nil, errors.New("objective difficulty: zero")
	}
	if minorStageCount == 0 {
		return nil, errors.New("objective minor stage count: zero")
	}
	if healthMultiplier <= 0 || math.IsNaN(healthMultiplier) || math.IsInf(healthMultiplier, 0) {
		return nil, errors.New("objective difficulty health multiplier invalid")
	}
	majorDifficulty := float64((difficulty-1)/minorStageCount + 1)
	zoneInputs := make([]sim.LuaObjectiveInput, len(inputs))
	copy(zoneInputs, inputs)
	for index := range zoneInputs {
		zoneInputs[index].MajorDifficulty = majorDifficulty
		zoneInputs[index].HealthMultiplier = healthMultiplier
		zoneInputs[index].DestructibleCount = destructibleCount
	}
	if mode == game.ModeTutorial || len(saved) > build103ObjectiveLimit {
		session, err := NewSession(ctx, zoneInputs, objects, playerIndex, mode)
		if err != nil {
			return nil, fmt.Errorf("difficultySession: %w", err)
		}
		return session, nil
	}
	draws := make([]uint32, 0, len(build103CompatibilityObjectiveIDs))
	if len(saved) > 0 {
		draws = draws[:len(saved)]
		for index, objective := range saved {
			draws[index] = objective.ObjectiveID
		}
	} else {
		if len(poolIDs) == 0 {
			poolIDs = build103CompatibilityObjectiveIDs[:]
		}
		for _, id := range poolIDs {
			if id == LootCrystalsID || (id == destructiblesID && destructibleCount == 0) {
				continue
			}
			draws = append(draws, id)
		}
		// Keep the quest crystal slot and isolate the party draw from loot RNG.
		random := rand.New(rand.NewPCG(runSeed, uint64(difficulty)))
		random.Shuffle(len(draws), func(i, j int) { draws[i], draws[j] = draws[j], draws[i] })
		draws = append(draws, LootCrystalsID)
	}
	selection, err := selectObjectives(zoneInputs, objects, draws)
	if err != nil {
		return nil, fmt.Errorf("difficultyDraw: %w", err)
	}
	state, runtimes, err := NewSelected(ctx, selection, playerIndex)
	if err != nil {
		return nil, fmt.Errorf("difficultyInit: %w", err)
	}
	session, err := NewSessionState(state, runtimes)
	if err != nil {
		return nil, fmt.Errorf("difficultySession: %w", err)
	}
	return session, nil
}
