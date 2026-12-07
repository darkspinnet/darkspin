package gameplay

import (
	"strings"
	"time"

	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// ExplodingThornDeath (Abilities/0x646E0E8D.lua) notifies this event at the
// plant's position, waits chainingDelay, then poisons nearby friendly creatures.
const toxicactusDeathEffect = "effect_environment_verdanth_poisonPineapple_aoe.ServerEventDef"
const toxicactusDeleteDelay = 200 * time.Millisecond
const toxicactusDeathAbility = "ExplodingThornDeath"

func isToxicactus(nounName string) bool {
	return strings.EqualFold(nounName, "DEST_prefab_tota_heroplant_p3_b.Noun") ||
		strings.EqualFold(nounName, "DEST_tota_heroplant_p3_b.Noun")
}

func toxicactusPoisonProfile(plan zonenpc.SpawnPlan) zonenpc.ActionProfile {
	rank := zonenpc.EffectiveNPCRank(plan)
	return zonenpc.ActionProfile{
		Family: zonenpc.ActionRetainedArea, AbilityName: toxicactusDeathAbility, AbilityRank: rank,
		Radius: 6, ModifierName: "Poison",
		ModifierDuration: time.Duration(8+4*rank) * time.Second, ModifierTickDuration: 4 * time.Second,
		ModifierMinimumTickDamage: 3, ModifierMaximumTickDamage: 6, ModifierTickDamageCoefficient: 0.05,
		IsModifierDamageProfileKnown: true, ModifierDamageType: 2, ModifierDamageSource: 1,
		ModifierDescriptorMask: 1<<2 | 1<<5,
	}
}
