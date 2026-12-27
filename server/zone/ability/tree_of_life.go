package ability

import (
	"errors"

	"github.com/darkspinnet/darkspin/server/sim"
)

// ProjectTreeOfLife selects the four growth stages used by build 103 chunk 460.
func ProjectTreeOfLife(definition sim.AbilityDefinition) (sim.AbilityDefinition, error) {
	if definition.Name != "TreeOfLife" || definition.Kind != sim.AbilityKindAreaHealing ||
		len(definition.GrowthEffectNames) != 5 {
		return sim.AbilityDefinition{}, errors.New("invalid Tree of Life definition")
	}
	definition.GrowthEffectNames = definition.GrowthEffectNames[:4]
	return definition, nil
}
