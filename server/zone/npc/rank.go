package npc

import (
	"strings"
	"time"

	"github.com/darkspinnet/darkspin/server/sim"
)

// RollCooldown uses build 103 0x9dfca3's separate magnitude and sign draws.
// Only ScaldronBoss_Pose supplies variance beyond the first rank.
func (e ActionProfile) RollCooldown(random *sim.SimulatorRandom) time.Duration {
	var fraction float64
	switch {
	case e.AbilityName == "ScaldronBoss_Pose":
		fraction = 0.3
	case e.AbilityRank > 1:
		return e.Cooldown
	case e.AbilityName == "ZelemChargeupBuildCharge" || e.AbilityName == "Resurrect":
		fraction = 0.5
	case e.AbilityName == "ScaldronBasicDoppler_Shot":
		fraction = 0.25
	default:
		return e.Cooldown
	}
	offset := time.Duration(random.Float64() * fraction * float64(e.Cooldown))
	if random.Float64() < 0.5 {
		return e.Cooldown + offset
	}
	return e.Cooldown - offset
}

// EffectiveNPCRank follows build 103 GetNPCRank: the class rank is promoted
// only by the Elite.NPCAffix identity, not by an unrelated elite stat modifier.
func EffectiveNPCRank(plan SpawnPlan) int32 {
	rank := plan.NPCProfile.NPCRank
	if rank <= 0 {
		rank = 1
		stem := strings.TrimSuffix(strings.ToLower(plan.NounName), ".noun")
		if strings.HasSuffix(stem, "_3") {
			rank = 3
		} else if strings.HasSuffix(stem, "_2") {
			rank = 2
		}
	}
	if plan.EliteModifierAffixName() == EliteAffixName {
		rank++
	}
	return max(int32(1), min(int32(3), rank))
}

func rankedSpreadShot(profile ActionProfile, rank int32) ActionProfile {
	index := rank - 1
	profile.Cooldown = time.Duration(4500-500*rank) * time.Millisecond
	profile.ProjectileSpeed = [...]float32{10, 16, 22}[index]
	profile.ProjectileShotInterval = [...]time.Duration{150, 100, 60}[index] * time.Millisecond
	switch rank {
	case 1:
		profile.ProjectileShotAngles = []float32{25, 0, -25}
	case 2:
		profile.ProjectileShotAngles = []float32{30, 5, -5, -30}
	case 3:
		profile.ProjectileShotAngles = []float32{40, 20, 5, 0, -5, -20, -40}
	}
	profile.ProjectileShotCount = uint32(len(profile.ProjectileShotAngles))
	profile.ModifierDuration = time.Duration(4+2*rank) * time.Second
	return profile
}

// RankedActionProfile resolves base properties before affix/haste timing.
// Keep the selected rank on the action rather than re-reading a later noun or
// modifier state during projectile, channel, or delayed-hit callbacks.
func RankedActionProfile(profile ActionProfile, plan SpawnPlan) ActionProfile {
	profile = AdditionalKitPassives(profile, plan)
	if effectName := PassiveAuraEffectName(plan); effectName != "" {
		profile.PassiveEffectName = effectName
	}
	if profile.AbilityRank > 0 {
		return profile
	}
	rank := EffectiveNPCRank(plan)
	profile.AbilityRank = rank
	index := rank - 1
	switch profile.AbilityName {
	case "ThornDart":
		profile.Cooldown = [...]time.Duration{4 * time.Second, 3500 * time.Millisecond, 3 * time.Second}[index]
		profile.Range = [...]float32{10, 12, 14}[index]
		profile.ProjectileDistance = profile.Range + 1
		profile.ProjectileShotCount = [...]uint32{4, 5, 7}[index]
		profile.ProjectileShotInterval = [...]time.Duration{133333, 100000, 66667}[index] * time.Microsecond
		profile.IsProjectileTrackingBetweenShots = rank > 1
	case "RootedHeal":
		profile.MinimumHealing = [...]float32{4, 6, 8}[index]
	case "PoisonCloud":
		profile.Range = [...]float32{8, 12, 16}[index]
		profile.ProjectileSpeed = [...]float32{6, 8, 10}[index]
		profile.ModifierChance = [...]uint32{20, 50, 100}[index]
		profile.ModifierDuration = [...]time.Duration{9, 12, 15}[index] * time.Second
		profile.ModifierMinimumTickDamage = [...]float32{3, 4, 5}[index]
		profile.ModifierMaximumTickDamage = profile.ModifierMinimumTickDamage
	case "HomingSwarm":
		profile.Cooldown = [...]time.Duration{5, 4, 3}[index] * time.Second
		profile.ProjectileSpeed = [...]float32{8, 10, 12}[index]
	case "VerdanthBasicRootMobMelee":
		profile.Cooldown = [...]time.Duration{2500, 2000, 1500}[index] * time.Millisecond
		profile.ModifierChance = [...]uint32{25, 50, 100}[index]
	case "OozeMelee", "DartingAttack", "StagnantNovaAbove":
		profile.Cooldown = [...]time.Duration{4, 3, 2}[index] * time.Second
	case "OozeGrow":
		profile.Cooldown = [...]time.Duration{9500, 7000, 4500}[index] * time.Millisecond
	case "VerdanthBasicPicky":
		profile.Cooldown = [...]time.Duration{12, 9, 6}[index] * time.Second
	case "Puller":
		profile.Cooldown = [...]time.Duration{10, 8, 6}[index] * time.Second
		profile.ProjectileSpeed = [...]float32{12, 16, 20}[index]
	case "Entangle":
		profile.Range = [...]float32{12, 14, 16}[index]
		profile.ModifierDuration = [...]time.Duration{3000, 4500, 6000}[index] * time.Millisecond
	case "DirectHeal":
		profile.MinimumHealing = [...]float32{30, 40, 50}[index]
		profile.MaximumHealing = profile.MinimumHealing
	case "NocturnaSpecialLeech":
		profile.Cooldown = [...]time.Duration{8, 7, 6}[index] * time.Second
		profile.Range = [...]float32{12.5, 15, 17.5}[index]
		profile.ProjectileSpeed = [...]float32{10, 12.5, 15}[index]
	case "CitadelSpecialThree_LaserZone":
		profile.Cooldown = [...]time.Duration{6, 4, 2}[index] * time.Second
		profile.MaximumTargetCount = [...]uint32{3, 4, 5}[index]
	case "CitadelSpecialTwo_HomingStun":
		cooldown := [...]time.Duration{12, 10, 8}[index] * time.Second
		stun := citadelSpecialTwoHomingStunProfile(int(rank), cooldown, profile.MovementSpeed, profile.NonCombatMovementSpeed)
		profile.Cooldown, profile.ProjectileSpeed = cooldown, stun.ProjectileSpeed
		profile.ModifierName, profile.ModifierDuration = stun.ModifierName, stun.ModifierDuration
		profile.MovementSpeedBuff = stun.MovementSpeedBuff
	case "GroundSlam":
		profile.Cooldown = [...]time.Duration{14, 12, 10}[index] * time.Second
	case "RoboRepair":
		profile.Cooldown = [...]time.Duration{20, 15, 10}[index] * time.Second
		profile.MinimumHealing = [...]float32{5, 15, 30}[index]
		profile.MaximumHealing = profile.MinimumHealing
	case "ScaldronBasicMaser_Shot", "ScaldronBasicDog_Attack":
		profile.Cooldown = [...]time.Duration{2000, 1500, 1000}[index] * time.Millisecond
	case "ScaldronBasicMaser_Cleanse":
		profile.Cooldown = [...]time.Duration{8, 6, 4}[index] * time.Second
	case "ScaldronBasicDoppler_Shot":
		profile.Cooldown = [...]time.Duration{3500, 3000, 2500}[index] * time.Millisecond
		profile.Range = [...]float32{14, 16, 18}[index]
		profile.ProjectileSpeed = [...]float32{7, 10, 13}[index]
	case "ScaldronBasicBlink_AttackBlink":
		profile.Cooldown = [...]time.Duration{8, 7, 6}[index] * time.Second
		profile.Range = [...]float32{15, 18, 21}[index]
	case "ScaldronBasicNestle_Melee":
		profile.Cooldown = [...]time.Duration{2500, 2250, 2000}[index] * time.Millisecond
	case "ScaldronBasicSinkhole_Projectile":
		profile.Cooldown = [...]time.Duration{2500, 2250, 2000}[index] * time.Millisecond
		profile.Range = [...]float32{14, 16, 18}[index]
		profile.ProjectileSpeed = [...]float32{6, 9, 12}[index]
	case "ScaldronBasicSinkhole_Sinkhole":
		profile.Cooldown = [...]time.Duration{15, 12, 9}[index] * time.Second
		profile.ForcedMovementSpeed = [...]float32{2, 2.5, 3}[index]
		profile.ProjectileGravity = [...]float32{200, 250, 300}[index]
		profile.SelfDamageReduction = [...]float32{0.6, 0.7, 0.8}[index]
	case "ScaldronBasicThorno_ThornNova":
		profile.Range = [...]float32{4, 6, 8}[index]
		profile.ProjectileDistance = [...]float32{5, 7, 9}[index]
		profile.ProjectileShotCount = [...]uint32{8, 12, 16}[index]
		profile.ProjectileSpeed = [...]float32{12, 16, 20}[index]
		profile.MinimumDamage = [...]float32{3, 3, 2}[index]
		profile.MaximumDamage = [...]float32{6, 5, 4}[index]
		passiveIndex := EffectivePassiveRank(plan) - 1
		profile.PassivePhysicalDamageReduction = [...]float32{0.2, 0.333, 0.5}[passiveIndex]
		profile.PassiveMeleeDamageReflection = [...]float32{0.2, 0.5, 1}[passiveIndex]
	case "ScaldronBasicMines_OnDeath":
		profile.ProjectileShotCount = [...]uint32{4, 6, 8}[index]
	case "CitadelMinionSuicide_Suicide":
		// Only rank 1 requests the daze, a slow of 4 seconds. Ranks 2 and 3
		// request CitadelMinionSuicideStun, which holds 1 and 2 seconds.
		if rank > 1 {
			profile.ModifierName = "CitadelMinionSuicideStun"
			profile.ModifierDuration = time.Duration(rank-1) * time.Second
			profile.MovementSpeedBuff = 0
		}
	case "ScaldronBasicMonk_Firebomb":
		profile.ModifierMaximumStack = [...]uint32{2, 3, 4}[index]
	case "NomadShielderBash":
		profile.Range = [...]float32{2.5, 3, 3.5}[index]
		profile.Radius = [...]float32{3, 3.5, 4}[index]
		profile.MinimumDamage = [...]float32{3, 4, 6}[index]
		profile.MaximumDamage = 2 * profile.MinimumDamage
		profile.ForcedMovementSpeed = [...]float32{12, 16, 20}[index]
		profile.ForcedMovementDistance = [...]float32{6, 8, 10}[index]
	case "NomadCyberOne_Cage", "NomadSpacetimeAgent_Cage":
		profile.TickDuration = [...]time.Duration{2 * time.Second, 1500 * time.Millisecond, time.Second}[index]
		profile.Range = [...]float32{10, 12, 14}[index]
		profile.Cooldown = time.Duration(7-rank) * time.Second
		if profile.AbilityName == "NomadSpacetimeAgent_Cage" {
			profile.Range += 2
			profile.Cooldown -= time.Second
		}
	case "NomadBioSpecialTwoSwipe":
		profile.Cooldown = time.Duration(6-rank) * time.Second
	case "NomadBioSpecialTwoJumpAttack":
		profile.Cooldown = time.Duration(7-rank) * time.Second
		profile.Range = [...]float32{20, 22.5, 25}[index]
	case "HurlMagma":
		profile.Cooldown = time.Duration(12-2*rank) * time.Second
		profile.Range = [...]float32{15, 18, 21}[index]
	case "NomadDrag_Meteor":
		profile.Cooldown = time.Duration(7-rank) * time.Second
	case "NomadSpecialOneCharge":
		profile.Cooldown = time.Duration(7-rank) * time.Second
		profile.Range = [...]float32{20, 25, 30}[index]
	case "ZelemBasicPackMeleeAttack", "DrainerMelee":
		profile.Cooldown = time.Duration(2500-500*rank) * time.Millisecond
	case "PackflyAttack":
		profile.Cooldown = time.Duration(3500-500*rank) * time.Millisecond
	case "ZelemBasicHybridMelee", "ZelemBasicHybridProjectile":
		profile.Cooldown = time.Duration(3000-500*rank) * time.Millisecond
		if profile.AbilityName == "ZelemBasicHybridProjectile" {
			profile.Range = [...]float32{15, 18, 21}[index]
			profile.ProjectileSpeed = [...]float32{4, 6, 8}[index]
		}
	case "ZelemSpecialThree":
		profile.Cooldown = time.Duration(6-rank) * time.Second
		profile.Range = [...]float32{14, 16, 18}[index]
		profile.ProjectileSpeed = [...]float32{35, 45, 55}[index]
	case "ManaDrain":
		profile.ManaDrainFraction = [...]float32{0.01, 0.02, 0.03}[index]
	case "StealtherMelee":
		profile.ModifierPhysicalHitCount = [...]uint32{3, 4, 5}[index]
		profile.ModifierPhysicalDamageIncrease = [...]float32{0.5, 0.75, 1}[index]
		profile.Cooldown = [...]time.Duration{2000, 1750, 1500}[index] * time.Millisecond
	case "ChainLightning", "RezMelee":
		profile.Cooldown = time.Duration(2250-250*rank) * time.Millisecond
	case "CryosBasicCharge":
		profile.Cooldown = time.Duration(12-2*rank) * time.Second
		profile.Range = [...]float32{16, 20, 24}[index]
	case "CryosBasicFireWave":
		profile.Cooldown = time.Duration(4500-500*rank) * time.Millisecond
		profile.Range = [...]float32{8, 10, 12}[index]
		profile.ProjectileDistance = [...]float32{10, 12, 14}[index]
		profile.ProjectileSpeed = [...]float32{8, 12, 16}[index]
		profile.IsProjectileLeadingTarget = rank > 1
		profile.ProjectileMaximumLeadAngle = [...]float32{0, 20, 20}[index]
	case "CryosBasicLightningMelee":
		profile.Cooldown = time.Duration(1750-250*rank) * time.Millisecond
	case "CryosBasicLightningRanged":
		profile.Cooldown = time.Duration(6-rank) * time.Second
		profile.Range = [...]float32{15, 18, 21}[index]
		profile.MinimumRange = float32(9 - rank)
	case "CryosPoisonMelee":
		profile.ModifierChance = [...]uint32{10, 30, 50}[index]
	case "PlasmaLightning":
		profile.Cooldown = time.Duration(3500-500*rank) * time.Millisecond
		profile.Range = [...]float32{14, 16, 18}[index]
		profile.ProjectileSpeed = [...]float32{10, 16, 24}[index]
		profile.ModifierChance = [...]uint32{10, 15, 20}[index]
	case "SleepMushroom":
		profile.Cooldown = time.Duration(16-2*rank) * time.Second
		profile.Range = [...]float32{14, 16, 18}[index]
	case "SpreadShot":
		profile = rankedSpreadShot(profile, rank)
	case "CryosElementalSpecialThree":
		profile.Cooldown = time.Duration(4500-500*rank) * time.Millisecond
		profile.Range = [...]float32{12, 15, 18}[index]
		profile.ProjectileSpeed = [...]float32{40, 55, 70}[index]
	case "GhostlyBolt":
		profile.Cooldown = time.Duration(4750-750*rank) * time.Millisecond
		profile.Range = [...]float32{14, 16, 18}[index]
		profile.ProjectileSpeed = [...]float32{10, 14, 18}[index]
	case "BoomerCharge":
		profile.Range = [...]float32{20, 25, 30}[index]
	case "CryosBasicFieryMelee":
		profile.Cooldown = time.Duration(3000-500*rank) * time.Millisecond
		profile.ModifierMaximumStack = uint32(3 * rank)
	case "SlowingMelee":
		profile.ModifierDuration = time.Duration(rank+2) * time.Second
		profile.MovementSpeedBuff = [...]float32{-0.05, -0.075, -0.1}[index]
	case "VerdanthBoss_GroundSlam":
		profile.Cooldown = [...]time.Duration{25 * time.Second, 20 * time.Second, 15 * time.Second}[index]
		profile.MinimumDamage = [...]float32{15, 20, 25}[index]
		profile.MaximumDamage = [...]float32{20, 25, 30}[index]
		profile.SelfDamageReduction = [...]float32{0.75, 0.9, 1}[index]
	case "VerdanthBossDiseaseCone":
		// Orcus and the Corruptor use the same primary plague modifier.
		profile.Cooldown = [...]time.Duration{15 * time.Second, 12500 * time.Millisecond, 10 * time.Second}[index]
		profile.ModifierDuration = [...]time.Duration{6 * time.Second, 8 * time.Second, 10 * time.Second}[index]
		profile.ModifierTickDuration = time.Second
		profile.ModifierMinimumTickDamage = [...]float32{8, 12, 16}[index]
		profile.ModifierMaximumTickDamage = profile.ModifierMinimumTickDamage
		profile.ModifierTickDamageCoefficient = 0.05
	case "Consume":
		profile.SelfDamageReduction = [...]float32{0.75, 0.9, 1}[index]
	case "NomadSpecialFour":
		profile.Cooldown = NomadSpecialFourCooldown(rank)
	case "PoisonSpit": // Build 103 Abilities/0x1C765E36.lua
		profile.Range = [...]float32{14, 16, 18}[index]
		profile.Cooldown = [...]time.Duration{3500 * time.Millisecond, 3 * time.Second, 2500 * time.Millisecond}[index]
		profile.ProjectileSpeed = [...]float32{6, 10, 20}[index]
		profile.IsProjectileLeadingTarget = index > 0
	case "NoctFlyerLob":
		profile.ModifierDuration = [...]time.Duration{6 * time.Second, 8 * time.Second, 10 * time.Second}[index]
		profile.ModifierMaximumStack = [...]uint32{3, 4, 5}[index]
	case "NocturnaSpecialDriftCharge":
		profile.ModifierDuration = 0
		if index == 2 {
			profile.ModifierDuration = 1500 * time.Millisecond
		}
	case "StagnantNova": // build-103 chunk532, requested by Burrow981
		profile.Cooldown = [...]time.Duration{4 * time.Second, 3 * time.Second, 2 * time.Second}[index]
		profile.ReleaseDelay = profile.Cooldown
	case "ZelemBasicMeleeAttack", "NomadSnipe_Melee":
		profile.Cooldown = [...]time.Duration{1500 * time.Millisecond, 1250 * time.Millisecond, time.Second}[index]
	case "NoctBasicMeleeDogAttack":
		profile.Cooldown = [...]time.Duration{1500 * time.Millisecond, 1250 * time.Millisecond, time.Second}[index]
		profile.MinimumDamage = [...]float32{4, 4, 5}[index]
		profile.MaximumDamage = [...]float32{7, 8, 8}[index]
	case "ZelemBasicRanged":
		profile.Cooldown = [...]time.Duration{5 * time.Second, 4 * time.Second, 3 * time.Second}[index]
		profile.Range = [...]float32{12.5, 15, 17.5}[index]
		profile.ProjectileSpeed = [...]float32{8, 10, 12}[index]
	case "BurstShot":
		profile.Range = [...]float32{13, 15, 17}[index]
		profile.ProjectileSpeed = [...]float32{25, 30, 35}[index]
		profile.IsProjectileTrackingBetweenShots = index > 0
	case "ZelemBasicRanged_Blink":
		profile.Cooldown = [...]time.Duration{7 * time.Second, 6 * time.Second, 5 * time.Second}[index]
		profile.HitDelay = [...]time.Duration{3200000047, 2200000047, 1200000047}[index]
		profile.AnimationName = [...]string{"zlm_minn_sp_1_blink_cast3", "zlm_minn_sp_1_blink_cast2", "zlm_minn_sp_1_blink_cast1"}[index]
	case "ZelemHasterAttack":
		profile.Cooldown = [...]time.Duration{3 * time.Second, 2500 * time.Millisecond, 2 * time.Second}[index]
		profile.Range = [...]float32{14, 15, 16}[index]
		profile.ProjectileSpeed = [...]float32{25, 30, 35}[index]
	case "CastZelemHasteBuff":
		profile.Cooldown = [...]time.Duration{4 * time.Second, 3 * time.Second, 2 * time.Second}[index]
	case "NomadWithDronePunch":
		profile.Cooldown = [...]time.Duration{2400 * time.Millisecond, 2 * time.Second, 1600 * time.Millisecond}[index]
	case "NomadSnipe_Slow":
		profile.Cooldown = [...]time.Duration{4 * time.Second, 3500 * time.Millisecond, 3 * time.Second}[index]
		profile.Range = [...]float32{12, 15, 18}[index]
	case "ZelemBasicRangedHomingProjectile":
		profile.Cooldown = [...]time.Duration{4 * time.Second, 3500 * time.Millisecond, 3 * time.Second}[index]
		profile.ProjectileDistance = [...]float32{18, 30, 42}[index]
		profile.ProjectileSpeed = [...]float32{6, 9, 12}[index]
	case "NomadSpecialThree":
		profile.Cooldown = [...]time.Duration{2500 * time.Millisecond, 2 * time.Second, 1500 * time.Millisecond}[index]
		profile.ProjectileSpeed = [...]float32{12, 16, 20}[index]
	case "CitadelGrenadeRoll":
		profile.Cooldown = [...]time.Duration{4 * time.Second, 3500 * time.Millisecond, 3 * time.Second}[index]
		profile.Range = [...]float32{12, 10, 8}[index]
		profile.ProjectileSpeed = [...]float32{8, 12, 16}[index]
	case "ZelemBasicFlyingMeleeAttack":
		profile.Cooldown = [...]time.Duration{2 * time.Second, 1750 * time.Millisecond, 1500 * time.Millisecond}[index]
	case "TailZap":
		profile.Cooldown = [...]time.Duration{2 * time.Second, 1750 * time.Millisecond, 1500 * time.Millisecond}[index]
		profile.MinimumDamage = float32(4 + rank)
		profile.MaximumDamage = 2 * profile.MinimumDamage
	case "ZelemChargeupStandardAttack":
		profile.Cooldown = [...]time.Duration{2 * time.Second, 1500 * time.Millisecond, time.Second}[index]
	case "ZelemChargeupBuildCharge":
		profile.Cooldown = [...]time.Duration{16 * time.Second, 14 * time.Second, 12 * time.Second}[index]
		profile.HitDelay = [...]time.Duration{700 * time.Millisecond, 700 * time.Millisecond, 300 * time.Millisecond}[index]
		profile.ReleaseDelay = [...]time.Duration{3500 * time.Millisecond, 2500 * time.Millisecond, 1500 * time.Millisecond}[index]
		profile.AnimationName = [...]string{"zlm_minn_sp_x4_chargeup_d1", "zlm_minn_sp_x4_chargeup_d2", "zlm_minn_sp_x4_chargeup_d3"}[index]
	case "Resurrect":
		profile.Cooldown = [...]time.Duration{15 * time.Second, 12 * time.Second, 8 * time.Second}[index]
		profile.Range = [...]float32{16, 20, 24}[index]
		profile.HealFraction = [...]float32{0.4, 0.6, 0.8}[index]
	case "PlungeAttack":
		profile.Cooldown = [...]time.Duration{5 * time.Second, 4500 * time.Millisecond, 4 * time.Second}[index]
		profile.Range = [...]float32{8, 10, 12}[index]
		profile.EmergeDelay = [...]time.Duration{time.Second, 500 * time.Millisecond, 0}[index]
		profile.HitDelay = [...]time.Duration{2500 * time.Millisecond, 2 * time.Second, 1500 * time.Millisecond}[index]
		profile.ReleaseDelay = [...]time.Duration{2866667 * time.Microsecond, 2500 * time.Millisecond, 2 * time.Second}[index]
	case "Smash":
		profile.Cooldown = [...]time.Duration{1500 * time.Millisecond, 1250 * time.Millisecond, 1250 * time.Millisecond}[index]
	case "ZelemSP1_TeleportGun":
		profile.Cooldown = [...]time.Duration{3500 * time.Millisecond, 3 * time.Second, 2500 * time.Millisecond}[index]
		profile.Range = [...]float32{18, 20, 22}[index]
		profile.ProjectileSpeed = [...]float32{6, 10, 14}[index]
	case "NomadDroneLaser":
		profile.Cooldown = [...]time.Duration{700 * time.Millisecond, 600 * time.Millisecond, 500 * time.Millisecond}[index]
		profile.ProjectileSpeed = [...]float32{25, 30, 35}[index]
	case "ScaldronBasicDoppler_Clone":
		profile.Cooldown = [...]time.Duration{11 * time.Second, 9 * time.Second, 7 * time.Second}[index]
		// Chunk 180 compensates for an already promoted cast rank except at
		// the table cap, then promotes the newly created fake independently.
		childIndex := index
		if plan.IsEliteModifierApplied() && rank < 3 {
			childIndex = max(int32(0), childIndex-1)
		}
		profile.RetainedObjectNoun = [...]string{"ScaldronBasicDopplerFake.Noun", "ScaldronBasicDopplerFake_2.Noun", "ScaldronBasicDopplerFake_3.Noun"}[childIndex]
	case "NomadSpecialOneCleave":
		profile.Cooldown = [...]time.Duration{3 * time.Second, 2500 * time.Millisecond, 2 * time.Second}[index]
	case "NomadSpacetimeAgent_Blink":
		profile.Range = [...]float32{15, 20, 25}[index]
		profile.Cooldown = 300 * time.Second
	case "NocturnaSpecialHauntLockdown":
		profile.Cooldown = [...]time.Duration{12 * time.Second, 8 * time.Second, 4 * time.Second}[index]
	case "ChannelLightningCage":
		profile.Range = [...]float32{5, 6, 7}[index]
	case "FireStream":
		profile.MinimumDamage = [...]float32{5, 8, 10}[index]
		profile.MaximumDamage = [...]float32{10, 16, 20}[index]
	}
	return profile
}
