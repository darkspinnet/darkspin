package gameplay

import (
	"errors"
	"fmt"
	"math"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
)

// heroHealingRoll is the accepted caster's HealDamage snapshot. Recipient
// healing reduction runs after this source projection and critical roll.
type heroHealingRoll struct {
	random     *sim.SimulatorRandom
	creature   game.GameplayCreature
	definition sim.AbilityDefinition
	tuning     sim.CriticalTuning
	difficulty uint32
	minimum    float32
	maximum    float32
}

func (e heroHealingRoll) resolve() (sim.CriticalDamageResult, error) {
	minimum, maximum := e.minimum, e.maximum
	if e.random == nil || !isFiniteHealing(minimum) || !isFiniteHealing(maximum) || minimum < 0 || maximum < minimum {
		return sim.CriticalDamageResult{}, errors.New("invalid healing range or random source")
	}
	multiplier := e.tuning.DamageBonus
	if multiplier <= 0 || !isFiniteHealing(multiplier) {
		return sim.CriticalDamageResult{}, errors.New("invalid healing critical multiplier")
	}
	// Build 103 9BCEF0 draws a continuous value even for equal endpoints.
	base := float32(float64(minimum) + (float64(maximum)-float64(minimum))*e.random.Float64())
	amount, err := zoneability.ProjectHealing(e.creature, e.definition, base)
	if err != nil {
		return sim.CriticalDamageResult{}, fmt.Errorf("healProject: %w", err)
	}
	isCritical, err := sim.RollCritical(e.random, e.creature.CriticalRating,
		e.creature.AutoCrit, e.difficulty, e.tuning.RatingConversions)
	if err != nil {
		return sim.CriticalDamageResult{}, fmt.Errorf("healCritical: %w", err)
	}
	if isCritical {
		amount *= multiplier
	}
	if !isFiniteHealing(amount) {
		return sim.CriticalDamageResult{}, errors.New("invalid critical healing")
	}
	return sim.CriticalDamageResult{Damage: amount, IsCritical: isCritical}, nil
}

func isFiniteHealing(amount float32) bool {
	return !math.IsNaN(float64(amount)) && !math.IsInf(float64(amount), 0)
}
