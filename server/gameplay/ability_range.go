package gameplay

import (
	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
)

func heroAbilityAdmissionRange(
	creature game.GameplayCreature, definition sim.AbilityDefinition,
) float32 {
	return game.AbilityAdmissionRange(
		definition.Range, creature.RangeIncrease, definition.DescriptorMask,
		definition.IsDescriptorFound,
	)
}

// Three bursts inherit build-103 projectile tracking. LightningTempest_Active
// repeats its range projection, and MissileTempestActive calls it on descent.
func isRangeScaledHeroBurst(abilityName string) bool {
	switch abilityName {
	case "FireRavagerSupport", "SoulRavagerActive", "SoulRavagerSupport",
		"LightningTempest_Active", "MissileTempestActive":
		return true
	default:
		return false
	}
}
