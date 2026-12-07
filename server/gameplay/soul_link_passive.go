package gameplay

import (
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/util"
)

const (
	soulLinkRampantGrowthRadius = 20
	soulLinkRampantGrowthBonus  = float32(0.25)
	soulLinkGravityRadius       = 15
	soulLinkGravityDamageBonus  = float32(0.10)
	soulLinkGravitySpeedBonus   = float32(0.25)
	soulLinkCrushingDreadRadius = 12
	soulLinkCrushingDreadBonus  = float32(0.15)
	soulLinkTimeRavagerRadius   = 12
	timeRavagerAttackSpeedBonus = float32(0.10)
	soulLinkChargeFieldRadius   = 30
)

// The passive belongs to the deployed hero for the life of the link. Reserve
// health does not gate the grant. Build-103 chunk 417 reads the whole deck,
// skips the active slot, and removes and restores the grants around Overdrive.
func (e gameplayPeerSession) activeSoulLink(at time.Time) *heroModifierRun {
	if e.deployedCreatureIndex >= uint32(len(e.binding.Creatures)) || e.isOverdriveActiveAt(at) {
		return nil
	}
	for _, run := range e.heroModifierRuns {
		if run.isSoulLink && run.objectID == e.deployedObjectID &&
			run.creatureIndex == e.deployedCreatureIndex && at.Before(run.expiresAt) && e.deployedHitPoint() > 0 {
			return run
		}
	}
	return nil
}

func (e gameplayPeerSession) soulLinkPassiveIDs(at time.Time) [2]uint32 {
	var passiveIDs [2]uint32
	if e.activeSoulLink(at) == nil {
		return passiveIDs
	}
	ownPassiveID := e.binding.Creatures[e.deployedCreatureIndex].PassiveAbility
	count := 0
	for index, creature := range e.binding.Creatures {
		if uint32(index) == e.deployedCreatureIndex || creature.Noun == 0 ||
			creature.PassiveAbility == 0 || creature.PassiveAbility == ownPassiveID || creature.PassiveAbility == passiveIDs[0] {
			continue
		}
		passiveIDs[count] = creature.PassiveAbility
		count++
	}
	return passiveIDs
}

func (e gameplayPeerSession) hasSoulLinkPassive(passiveID uint32, at time.Time) bool {
	passiveIDs := e.soulLinkPassiveIDs(at)
	return passiveID != 0 && (passiveID == passiveIDs[0] || passiveID == passiveIDs[1])
}

func (e gameplayPeerSession) projectSoulLinkPassives(creature *game.GameplayCreature, at time.Time) {
	for _, passiveID := range e.soulLinkPassiveIDs(at) {
		switch passiveID {
		case util.HashID("QuantumPositioning"):
			creature.PhysicalDefense *= 2
			creature.DamageProfile.PhysicalDefenseBoost *= 2
		case util.HashID("LightningRoguePassive"):
			creature.CriticalDamageIncrease += 0.50
		case util.HashID("ShadowRavagerPassive"):
			creature.PassiveBehindDamage = max(creature.PassiveBehindDamage, float32(0.25))
		case util.HashID("BinarySentinelPassive"):
			creature.DamageProfile.PhysicalDefenseDamageBoost += 0.01
		case util.HashID("RampantGrowth"):
			creature.DamageProfile.DamageOverTimeIncrease += soulLinkRampantGrowthBonus
			creature.HealingProfile.HealingOverTimeIncrease += soulLinkRampantGrowthBonus
		case util.HashID("GravityTempestPassive"):
			creature.DamageProfile.ProjectileDamage += soulLinkGravityDamageBonus
			creature.TimingProfile.ProjectileSpeedIncrease += soulLinkGravitySpeedBonus
		case util.HashID("TimeRavagerPassiveModifier"):
			creature.TimingProfile.AttackSpeed += timeRavagerAttackSpeedBonus
		case util.HashID("LightningTempest_Passive"):
			creature.CriticalRating += chargeFieldCriticalIncrease(creature.CriticalRating, false)
		}
	}
}
