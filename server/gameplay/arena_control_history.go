package gameplay

import (
	"time"

	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
)

type arenaControlBucket uint8

const (
	arenaRootControl arenaControlBucket = iota
	arenaHardControl
	arenaControlBucketCount
)

const arenaControlWindow = 15 * time.Second

type arenaControlTarget struct {
	userID   uint64
	objectID uint32
}

type arenaControlHistory struct {
	deadline    time.Time
	instanceIDs [3]uint32
}

// Source is the deployed player-controlled actor in the shared Arena hit
// path. The exact modifier definitions below decide the recipient's bucket.
func arenaControlCategory(definition sim.AbilityDefinition, duration time.Duration) (arenaControlBucket, bool) {
	switch definition.Name {
	case "EntanglingRush": // 461 inherits Unique, IsDebuff and IsRoot from 281.
		return arenaRootControl, definition.StatusKind == arenaChargeRoot &&
			definition.RootModifierID == util.HashID("EntanglingRushModifier") &&
			(duration == 6*time.Second || duration == 4*time.Second)
	case supportHealerName: // 230 inherits the same RootTemplate.
		return arenaRootControl, definition.StatusKind == arenaChargeRoot &&
			definition.RootModifierID == util.HashID("SupportHealer_RootModifier") && duration == 2*time.Second
	case "RootingPlague": // 246 inherits the same RootTemplate.
		return arenaRootControl, definition.StatusKind == arenaChargeRoot &&
			definition.RootModifierID == util.HashID("BioEntangleModifier") &&
			(duration == 8*time.Second || duration == 6*time.Second)
	case "FireRavagerPassive":
		return arenaHardControl, definition.StatusKind == sim.AbilityStatusKindStun &&
			definition.RootModifierID == util.HashID("FireRavagerStunModifier")
	case "FireTempestPassive":
		return arenaHardControl, definition.StatusKind == sim.AbilityStatusKindStun &&
			definition.RootModifierID == util.HashID("FireTempestStunModifier")
	case "GravityStorm":
		return arenaHardControl, definition.StatusKind == sim.AbilityStatusKindStun &&
			definition.RootModifierID == util.HashID("GravityStormModifier")
	case "PlasmaRandom": // 549 explicitly uses Unique, IsDebuff and IsStun.
		return arenaHardControl, definition.StatusKind == sim.AbilityStatusKindStun &&
			definition.RootModifierID == util.HashID("PlasmaRandomModifier") &&
			(duration == 3*time.Second || duration == 2*time.Second)
	case "SpacetimeRandom": // 370 uses Unique. IsBanish takes priority over IsRoot and IsSilence.
		return arenaHardControl, definition.StatusKind == sim.AbilityStatusKindBanish &&
			definition.RootModifierID == util.HashID("BanishedModifier") &&
			(duration == 8*time.Second || duration == 6*time.Second)
	case "TechRandom3", "BioRandom2", "TCShieldedSentinelActive":
		return arenaRootControl, isAuthoredHeroTaunt(definition)
	case "PhantomCharge":
		return arenaRootControl, definition.StatusKind == sim.AbilityStatusKindSilence &&
			definition.RootModifierID == util.HashID("PhantomSilence")
	case "Terrify": // Chunk 418 tags its immobilizing variant IsFear.
		return arenaHardControl, definition.StatusKind == arenaChargeRoot &&
			definition.RootModifierID == util.HashID("TerrifyFreezeDebuff")
	case "EnergySentinelSupport":
		return arenaHardControl, definition.StatusKind == sim.AbilityStatusKindStun &&
			definition.RootModifierID == util.HashID("EnergySentinelStun")
	case "TimeRavagerSupport": // Installed modifier 962 declares a finite IsStun.
		return arenaHardControl, definition.StatusKind == sim.AbilityStatusKindStun &&
			definition.RootModifierID == util.HashID("TimeRavagerSupportModifier") &&
			(duration == 3*time.Second || duration == time.Second)
	case "LightningRogueActive", "Loot_ShockField":
		return arenaHardControl, definition.StatusKind == sim.AbilityStatusKindStun &&
			definition.RootModifierID == util.HashID("ShockModifier")
	case "QuantumStateReaction": // Chunk 1083 registers both children as native hard controls.
		return arenaHardControl, (definition.StatusKind == sim.AbilityStatusKindStun &&
			definition.RootModifierID == util.HashID(quantumStateStunModifier)) ||
			(definition.StatusKind == sim.AbilityStatusKindBanish &&
				definition.RootModifierID == util.HashID(quantumStateBanishModifier))
	default:
		return 0, false
	}
}

func (e *arenaMatchState) controlSlot(target arenaControlTarget, bucket arenaControlBucket, at time.Time) (int, bool) {
	history := e.controlHistoriesByTarget[target][bucket]
	slot := history.nextSlot(at)
	return slot, slot < len(history.instanceIDs)
}

func (e arenaControlHistory) nextSlot(now time.Time) int {
	if !now.Before(e.deadline) {
		return 0
	}
	for slot, instanceID := range e.instanceIDs {
		if instanceID == 0 {
			return slot
		}
	}
	return len(e.instanceIDs)
}

func (e *arenaMatchState) recordControl(target arenaControlTarget, bucket arenaControlBucket, slot int, instanceID uint32, now time.Time) {
	histories := e.controlHistoriesByTarget[target]
	if slot == 0 {
		histories[bucket] = arenaControlHistory{}
	}
	histories[bucket].instanceIDs[slot] = instanceID
	histories[bucket].deadline = now.Add(arenaControlWindow)
	if e.controlHistoriesByTarget == nil {
		e.controlHistoriesByTarget = make(map[arenaControlTarget][arenaControlBucketCount]arenaControlHistory)
	}
	e.controlHistoriesByTarget[target] = histories
}
