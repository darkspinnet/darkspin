package gameplay

import (
	"time"

	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
)

// projectHeroAbilityRank applies only rank operands recovered from packaged
// ability Lua. The content catalog remains the rank-one source projection.
func projectHeroAbilityRank(
	definition sim.AbilityDefinition, rank int32,
) sim.AbilityDefinition {
	if definition.Name == "LightningRogueActive" {
		// Ride the Lightning passes its cast rank to ShockModifier. The
		// modifier's duration table has only two entries and clamps.
		definition.StatusDuration = 3 * time.Second
		if rank >= 2 {
			definition.StatusDuration = time.Second
		}
	}
	if rank <= 1 {
		return definition
	}
	if rank%2 == 0 {
		definition = projectEvenHeroAbilityRank(definition)
	}
	switch definition.Name {
	case "SupportHealerBasic":
		definition.DamageHealingFraction = 0.10
	case "FieldMedicActive":
		definition.Cooldown = 16 * time.Second
	case "VoodooTempestSupport":
		// Weaken's two-entry modifier tables clamp above rank one.
		definition.Duration = 6 * time.Second
		definition.StatusDamageBuff = -0.25
		definition.StatusPhysicalIncrease = 0.25
		definition.StatusEnergyIncrease = 0.25
	case "MissileTempestActive":
		definition.Speed = 30
	case "EnergySentinelActive":
		definition.ChainLightning.LeapRadius = definition.ChainLightning.UpgradedLeapRadius
	case "EnergySentinelSupport":
		definition.StatusDuration = 2 * time.Second
	case "TimeRavagerSupport":
		// The installed stopped modifier clamps its two-entry duration table.
		definition.StatusDuration = time.Second
	case "SpacetimeRandom2":
		definition.Radius = 5.5
		definition.ActivationEffectName = "spacetime_aoe_slow_globe_effect_enemy.ServerEventDef"
	case "ShadowRavagerActive":
		definition.StatusPhysicalIncrease = 0.5
	case "PlasmaRandom_WebbedLightning":
		definition.StatusDuration = time.Second
	case "TreeOfLife":
		// The two-entry tables clamp to rank two for every stronger rank.
		definition.Cooldown = 16 * time.Second
		definition.MinimumFinalHealing = 8
		definition.MaximumFinalHealing = 14
	case "PlasmaRandom_LightningBall":
		definition.MinimumDamage = 16
		definition.MaximumDamage = 24
		definition.Speed = 6
		definition.LightningSecondary.MinimumDamage = 6
		definition.LightningSecondary.MaximumDamage = 12
	case "FireRavagerSupport":
		if rank == 5 || rank == 6 {
			definition.StatusDuration = 4 * time.Second
			definition.TrailEffectName = "el_fireravager_support_projectile_pow.ServerEventDef"
		}
		if rank >= 7 {
			definition.TrailEffectName = "el_fireravager_support_projectile_no_pow.ServerEventDef"
			definition.ShotCount = 3
			definition.HitDelays = []time.Duration{
				200 * time.Millisecond, 400 * time.Millisecond,
				600 * time.Millisecond,
			}
			definition.RootModifierID = 0
			definition.StatusDuration = 0
			definition.StatusEnergyIncrease = 0
		}
	case "Terrify":
		if rank == 5 || rank == 6 {
			definition.StatusKind = sim.AbilityStatusKindRoot
			definition.RootModifierID = util.HashID("TerrifyFreezeDebuff")
		}
		if rank >= 7 {
			definition.Radius = 3
			definition.SecondaryModifierID = util.HashID("TerrifyDebuffNoDot")
		}
	case "TCShieldedSentinelSupport":
		// The installed seven-entry effect table is clamped at its last entry.
		if rank >= 6 {
			definition.HitEffectName = "cyber_shield_concussiveblast_equalDamage.ServerEventDef"
		} else if rank >= 4 {
			definition.HitEffectName = "cyber_shield_concussiveblast_suppress.ServerEventDef"
		}
		if rank >= 7 {
			definition.SecondaryMinimumDamage = definition.MinimumDamage
			definition.SecondaryMaximumDamage = definition.MaximumDamage
		}
		if rank == 5 || rank == 6 {
			definition.StatusKind = sim.AbilityStatusKindSilence
			definition.RootModifierID = util.HashID(
				"TCShieldedSentinel_Support_SilenceUpgradeModifier",
			)
			definition.StatusDuration = 3 * time.Second
			if rank == 6 {
				definition.StatusDuration = time.Second
			}
		}
	case "MissileTempestSupport":
		if rank == 5 {
			definition.Cooldown = 6 * time.Second
		} else if rank == 6 {
			definition.Cooldown = 12 * time.Second
		}
	case "RootingPlague":
		if rank%2 == 0 {
			definition.StatusDuration = 6 * time.Second
		} else {
			definition.StatusDuration = 8 * time.Second
		}
	case "BinarySentinelSupport":
		if rank == 5 || rank == 6 {
			definition.MinimumDamagePercent = 0.625
			definition.IsFixedDamageScale = true
			definition.MuzzleEffectName = "spacetime_push_eqDmg_effect.ServerEventDef"
		}
		if rank >= 7 {
			definition.ManaCost = 24
			definition.ManaCoefficient = 0.12
			definition.LargeTargetDamageMultiplier = 1.5
		}
	case poisonNovaName:
		if rank >= 7 {
			definition.MuzzleEffectName = "Thornado_Spines_Doubled.ServerEventDef"
		}
	}
	return definition
}

func projectEvenHeroAbilityRank(
	definition sim.AbilityDefinition,
) sim.AbilityDefinition {
	switch definition.Name {
	case "Ghostform":
		definition.Duration = 4 * time.Second
	case "LightningTempest_Support":
		definition.ChainLightning.LeapRadius = definition.ChainLightning.UpgradedLeapRadius
	case "PlasmaRandom":
		definition.StatusDuration = 2 * time.Second
	case "ClaymoreTrap":
		definition.StatusDuration = 3 * time.Second
	case "PipeBomb":
		definition.StatusDuration = time.Second
	case "NecroRandom":
		definition.MinimumDamagePerTick = 8
		definition.MaximumDamagePerTick = 8
		definition.MinimumHealingPerTick = 8
		definition.MaximumHealingPerTick = 8
		definition.StatusDamageReduction = 0.25
	case "SoulRavagerSupport":
		definition.MinimumDamage = 6
		definition.MaximumDamage = 12
		definition.Cooldown = 8 * time.Second
	case "EntanglingRush":
		definition.MinimumDamage = 16
		definition.MaximumDamage = 24
		definition.StatusDuration = 4 * time.Second
	case "PhantomCharge":
		definition.StatusDuration = time.Second
	case "SpacetimeRandom":
		definition.Duration = 6 * time.Second
		definition.Cooldown = 24 * time.Second
	case "TechRandom2":
		definition.Duration = 3 * time.Second
	case "TechRandom3":
		definition.MinimumDamage = 25
		definition.MaximumDamage = 35
		definition.StatusDuration = 3 * time.Second
	case "Terrify":
		definition.Cooldown = 12 * time.Second
		definition.HitDelays = []time.Duration{0, time.Second, 2 * time.Second}
		definition.StatusDuration = 2100 * time.Millisecond
		definition.MinimumDamagePerTick = 7
		definition.MaximumDamagePerTick = 7
	case "Psistorm":
		definition.Duration = 3 * time.Second
		definition.NumberOfTicks = 4
	case "VoodooTempestActive":
		definition.MinimumDamage = 12
		definition.MaximumDamage = 12
	case "TCShieldedSentinelSupport":
		definition.MinimumDamage = 16
		definition.MaximumDamage = 24
	case "MissileTempestSupport":
		definition.StatusDuration = 4 * time.Second
		definition.Cooldown = 6 * time.Second
	case "BioRandom2":
		definition.TickDuration = 3 * time.Second
		definition.StatusDuration = 3 * time.Second
	case "TCShieldedSentinelActive":
		definition.StatusDuration = 3 * time.Second
	case "QuantumBlink":
		definition.Cooldown = 18 * time.Second
		definition.MinimumDamage = 2
		definition.MaximumDamage = 8
	case "SummonBeast":
		definition.Cooldown = 16 * time.Second
	}
	return definition
}
