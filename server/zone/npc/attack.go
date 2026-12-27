package npc

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
)

var ErrControlTargetOutOfRange = errors.New("npc control target out of range")

// Build 103 CaptainModifier adds the difference between its 1.0 total and
// EliteModifier's 0.5 lieutenant DamageBuff.
const captainDamageBonus = float32(1 - 0.5)

type AttackPlan struct {
	SourceObjectID     uint32
	CastAnimationDelay time.Duration
	// Retained world sources keep the admitted NPC initiator as authority,
	// independently of the source object that owns their modifier callbacks.
	InitiatorObjectID uint32
	TargetObjectID    uint32
	ActionGeneration  uint64
	stunGeneration    uint64
	SourcePosition    game.Vec3
	TargetPosition    game.Vec3
	Profile           ActionProfile
	Damage            game.DamageRange
}

// IsInterrupted detects a stun during the wind-up even after it wears off.
func (e AttackPlan) IsInterrupted(caster Snapshot) bool {
	return caster.status.stunGeneration != e.stunGeneration
}

type AttackResult struct {
	Damage     float32
	IsCritical bool
}

type AttackTimeline struct {
	HitDelay  time.Duration
	NextDelay time.Duration
}

func TimelineForAttack(plan AttackPlan) (AttackTimeline, error) {
	profile := plan.Profile
	if profile.HitDelay < 0 || profile.ReleaseDelay < profile.HitDelay ||
		profile.Cooldown <= 0 {
		return AttackTimeline{}, errors.New("npc attack timeline invalid")
	}
	nextDelay := max(profile.Cooldown, profile.ReleaseDelay)
	if profile.AbilityName == "Entangle" {
		// Chunk 497 holds the agent in its post-root animation for four
		// seconds. Its separate reuse cooldown does not hold the agent.
		nextDelay = max(EntangleRecovery, profile.ReleaseDelay)
	}
	if profile.AbilityName == "FastSwipe" {
		// Fast Swipe's Lua tick ends at timetorelease. Its separate cooldown
		// gates the next swipe without delaying the phase's Puller gambit.
		nextDelay = profile.ReleaseDelay
	}
	switch profile.AbilityName {
	case "NomadRuptionMeleeAttack", "CitadelSpecialTwo_Melee", "ZelemBasicHybridMelee", "CryosBasicChargeHeadbutt":
		// The inherited melee template pays once at hit time and ends at
		// release. The phase can then choose a different available gambit.
		nextDelay = profile.ReleaseDelay
	}
	return AttackTimeline{
		HitDelay:  profile.HitDelay,
		NextDelay: nextDelay,
	}, nil
}

// MeleeHitArcLength is the build 103 melee template's contact reach.
// Range controls the start of the windup and can differ in either direction.
func (e ActionProfile) MeleeHitArcLength() float32 {
	switch e.AbilityName {
	case "Bite", "SlowingMelee", "VerdanthBasicPickyMelee", "VerdanthBasicRootMobMelee",
		"VerdanthBossMinionMelee":
		return 1
	case "ArcWeldingMelee", "CryosBasicChargeHeadbutt", "DrainerMelee", "TailZap",
		"ZelemBasicMeleeAttack":
		return 1.25
	case "CitadelSpecificTwo_MeleeTaunt", "CryosBasicFieryMelee", "NocturnaBasicStealthMelee",
		"NomadRuptionMeleeAttack", "ScaldronBasicDog_Attack", "StealtherMelee",
		"ZelemChargeupStandardAttack":
		return 1.5
	case "ZelemBasicPackMeleeAttack":
		return 1.6
	case "ZelemBasicHybridMelee":
		return 1.75
	case "RezMelee":
		return 2
	case "CryosBasicLightningMelee", "ZelemBasicFlyingMeleeAttack", "PackflyAttack":
		return 2.25
	case "NomadPetsMelee", "NomadSnipe_Melee":
		return 2.5
	case "NomadWithDronePunch":
		return 2.75
	case "CitadelSpecialTwo_Melee", "NocturnaSpecialHomerMelee", "VerdanthBasicPickyChargingAttack",
		"ScaldronBasicBlink_Attack", "ScaldronBasicBlink_AttackBlink":
		return 3
	case "CryosBossMelee", "PistonPunch":
		return 3.5
	case "ZelemChargeupDischargeAttack":
		return 4
	default:
		return 0
	}
}

func PlanAttack(
	npc Snapshot, targetObjectID uint32, targetPosition game.Vec3,
	targetFootprintRadius float32,
) (AttackPlan, error) {
	profile, isFound := ActionProfileForPlan(npc.Plan)
	if !isFound || profile.Family != ActionNomadDrone {
		return AttackPlan{}, errors.New("npc attack unsupported")
	}
	return PlanAttackWithProfile(
		npc, targetObjectID, targetPosition, profile, targetFootprintRadius,
	)
}

func PlanAttackWithProfile(
	npc Snapshot, targetObjectID uint32, targetPosition game.Vec3,
	profile ActionProfile, targetFootprintRadius float32,
) (AttackPlan, error) {
	plan, err := PlanControlWithProfile(
		npc, targetObjectID, targetPosition, profile, targetFootprintRadius,
	)
	if err != nil {
		return AttackPlan{}, fmt.Errorf("npcAttackControl: %w", err)
	}
	damage, err := resolveAttackDamage(npc, profile)
	if err != nil {
		return AttackPlan{}, fmt.Errorf("npcAttackDamage: %w", err)
	}
	plan.Damage = damage
	return plan, nil
}

// PlanAreaAttackWithProfile resolves damage for a target already admitted by
// an authored area or moving-trigger volume. It intentionally does not require
// the target to be the NPC's selected target or repeat a point-range check.
func PlanAreaAttackWithProfile(
	npc Snapshot, targetObjectID uint32, targetPosition game.Vec3,
	profile ActionProfile,
) (AttackPlan, error) {
	if npc.IsDefeated || npc.HitPoint <= 0 || targetObjectID == 0 {
		return AttackPlan{}, errors.New("npc area target unavailable")
	}
	damage, err := resolveAttackDamage(npc, profile)
	if err != nil {
		return AttackPlan{}, fmt.Errorf("npcAreaDamage: %w", err)
	}
	return AttackPlan{
		SourceObjectID:   npc.Plan.ObjectID,
		TargetObjectID:   targetObjectID,
		ActionGeneration: npc.ActionGeneration,
		stunGeneration:   npc.status.stunGeneration,
		SourcePosition:   npc.Plan.Position,
		TargetPosition:   targetPosition,
		Profile:          profile,
		Damage:           damage,
	}, nil
}

// PlanRetainedAreaAttackWithProfile resolves one pulse from a cast-time source
// snapshot. Retained world objects continue after their caster is defeated, so
// this path deliberately does not require a currently living source NPC.
func PlanRetainedAreaAttackWithProfile(
	source Snapshot, targetObjectID uint32, targetPosition game.Vec3,
	profile ActionProfile,
) (AttackPlan, error) {
	if source.Plan.ObjectID == 0 || targetObjectID == 0 {
		return AttackPlan{}, errors.New("npc retained area target unavailable")
	}
	damage, err := resolveAttackDamage(source, profile)
	if err != nil {
		return AttackPlan{}, fmt.Errorf("npcRetainedAreaDamage: %w", err)
	}
	return AttackPlan{
		SourceObjectID:   source.Plan.ObjectID,
		TargetObjectID:   targetObjectID,
		ActionGeneration: source.ActionGeneration,
		stunGeneration:   source.status.stunGeneration,
		SourcePosition:   source.Plan.Position,
		TargetPosition:   targetPosition,
		Profile:          profile,
		Damage:           damage,
	}, nil
}

// DamageProfileAt captures the source attributes used by an accepted native snapshot.
func DamageProfileAt(npc Snapshot, at time.Time) game.DamageProfile {
	damageProfile := game.DamageProfile{
		PrimaryAttribute:                npc.Plan.NPCProfile.Mind,
		IsPrimaryAttributeFound:         true,
		PrimaryAttributeBaseline:        game.PrimaryAttributeIgnoreAmount,
		IsPrimaryAttributeBaselineFound: true,
	}

	if at.Before(npc.status.curseExpiresAt) {
		damageProfile.DamageBuff = npc.status.curseDamage.DamageBuff
	}
	if at.Before(npc.status.energyBuffExpiresAt) {
		damageProfile.EnergyDamageBuff += npc.status.energyDamageIncrease
	}
	if at.Before(npc.status.munchExpiresAt) {
		damageProfile.DamageBuff += npc.status.munchDamageIncrease
	}
	damageProfile.DamageBuff += npc.RagetuskEnrage(at).DamageBuff()
	damageProfile.DamageBuff -= npc.status.basicWeakness(at)
	damageProfile.DamageBuff += npc.status.oozeGrowthDamageIncrease
	if npc.Plan.IsCaptain || npc.Plan.IsElite || npc.Plan.IsBoss ||
		npc.Plan.BossIdentity.HasModifier(EliteModifierName) {
		damageProfile.DamageBuff += EliteBonusForType(npc.Plan.NPCProfile.NPCType).Damage
	}
	if npc.Plan.IsCaptain {
		damageProfile.DamageBuff += captainDamageBonus
	}
	if npc.HasAffixModifier("Deadly_NPCAffixModifier") {
		damageProfile.DamageBuff += 0.5
	}
	return damageProfile
}

func resolveAttackDamage(
	npc Snapshot, profile ActionProfile,
) (game.DamageRange, error) {
	damage, err := resolveAttackDamageAt(npc, profile, time.Now())
	if err != nil {
		return game.DamageRange{}, fmt.Errorf("attackAt: %w", err)
	}
	return damage, nil
}

// ReflectedDamage applies the reflecting creature's bonuses and authored scaling flags.
func (e Snapshot) ReflectedDamage(profile ActionProfile, amount float32, at time.Time) (game.DamageRange, error) {
	profile.MinimumDamage, profile.MaximumDamage = amount, amount
	damage, err := resolveAttackDamageAt(e, profile, at)
	if err != nil {
		return game.DamageRange{}, fmt.Errorf("reflectScale: %w", err)
	}
	return damage, nil
}

func resolveAttackDamageAt(npc Snapshot, profile ActionProfile, at time.Time) (game.DamageRange, error) {
	if profile.MinimumDamage <= 0 ||
		profile.MaximumDamage < profile.MinimumDamage {
		return game.DamageRange{}, errors.New("npc attack profile invalid")
	}
	damageProfile := DamageProfileAt(npc, at)
	descriptorMask := uint32(1 | 1<<6)
	damageType := uint8(0)
	damageSource := uint8(0)
	if profile.IsDamageProfileKnown {
		descriptorMask = profile.DescriptorMask
		damageType = profile.DamageType
		damageSource = profile.DamageSource
	}
	damage, err := game.ResolveAbilityDamageRange(game.AbilityDamage{
		Minimum:             profile.MinimumDamage,
		Maximum:             profile.MaximumDamage,
		Coefficient:         profile.DamageCoefficient,
		Descriptor:          descriptorMask,
		DamageType:          damageType,
		DamageSource:        damageSource,
		IsDescriptorFound:   true,
		IsDamageTypeFound:   true,
		IsDamageSourceFound: true,
	}, damageProfile)
	if err != nil {
		return game.DamageRange{}, fmt.Errorf("npcDamage: %w", err)
	}
	// Installed GlobalDefinitions exports these opt-outs. Shade Drifter's
	// authored charge passes IgnorePlayerCount with its damage.
	const ignorePlayerCount = 1 << 14
	const ignoreDifficulty = 1 << 15
	combatProfile := npc.Plan.NPCProfile
	difficultyDamageMultiplier := combatProfile.DifficultyDamageMultiplier
	switch descriptorMask & (ignorePlayerCount | ignoreDifficulty) {
	case ignorePlayerCount:
		if combatProfile.SoloDamageMultiplier > 0 {
			difficultyDamageMultiplier = combatProfile.SoloDamageMultiplier
		}
	case ignoreDifficulty:
		difficultyDamageMultiplier = combatProfile.DamagePartyMultiplier
	case ignorePlayerCount | ignoreDifficulty:
		difficultyDamageMultiplier = 1
	}
	if difficultyDamageMultiplier == 0 {
		difficultyDamageMultiplier = 1
	}
	damage.Minimum *= difficultyDamageMultiplier
	damage.Maximum *= difficultyDamageMultiplier
	return damage, nil
}

func PlanControlWithProfile(
	npc Snapshot, targetObjectID uint32, targetPosition game.Vec3,
	profile ActionProfile, targetFootprintRadius float32,
) (AttackPlan, error) {
	isAnimationSupported := profile.AnimationName != "" ||
		profile.AbilityName == "SentryDroneLaser" || profile.AbilityName == "NomadDroneLaser"
	if !isAnimationSupported || profile.Range <= 0 {
		return AttackPlan{}, errors.New("npc control profile invalid")
	}
	if npc.IsDefeated || npc.HitPoint <= 0 || targetObjectID == 0 ||
		npc.TargetObjectID != targetObjectID {
		return AttackPlan{}, errors.New("npc control target unavailable")
	}
	stopDistance, err := zoneaction.NPCStopDistance(
		profile.Range, npc.Plan.ActorFootprintRadius(),
		targetFootprintRadius,
	)
	if err != nil {
		return AttackPlan{}, fmt.Errorf("npcControlRange: %w", err)
	}
	// Keep the authored range in the plan. Impact-time validation reuses this
	// profile and must not adjust the range or add actor footprints twice.
	distance := zonegeometry.Distance(npc.Plan.Position, targetPosition)
	isOutOfRange := distance >= stopDistance
	if profile.AbilityName == "GroundSlam" {
		// Use the full activation range before requesting a closer pursuit goal.
		isOutOfRange = distance > profile.Range+npc.Plan.ActorFootprintRadius()+targetFootprintRadius
	}
	if isOutOfRange {
		return AttackPlan{}, ErrControlTargetOutOfRange
	}
	return AttackPlan{
		SourceObjectID:   npc.Plan.ObjectID,
		TargetObjectID:   targetObjectID,
		ActionGeneration: npc.ActionGeneration,
		stunGeneration:   npc.status.stunGeneration,
		SourcePosition:   npc.Plan.Position,
		TargetPosition:   targetPosition,
		Profile:          profile,
	}, nil
}

func CommitAttack(
	random *sim.SimulatorRandom, plan AttackPlan, criticalRating float32,
	tuning sim.CriticalTuning,
) (AttackResult, error) {
	selectedDamage, err := sim.SelectRankDamage(random, sim.DamageRange{
		Minimum: plan.Damage.Minimum,
		Maximum: plan.Damage.Maximum,
	})
	if err != nil {
		return AttackResult{}, fmt.Errorf("npcDamageSelect: %w", err)
	}
	critical := sim.CriticalDamageResult{Damage: selectedDamage}
	if tuning.DamageBonus != 0 || len(tuning.RatingConversions) != 0 {
		critical, err = sim.ResolveNonPlayerCriticalDamage(
			random, selectedDamage,
			sim.CriticalProfile{Rating: criticalRating}, tuning,
		)
		if err != nil {
			return AttackResult{}, fmt.Errorf("npcCritical: %w", err)
		}
	}
	return AttackResult{
		Damage:     critical.Damage,
		IsCritical: critical.IsCritical,
	}, nil
}

func ResolveModifierTickDamage(
	npc Snapshot, profile ActionProfile,
) (game.DamageRange, error) {
	if profile.ModifierMinimumTickDamage <= 0 ||
		profile.ModifierMaximumTickDamage < profile.ModifierMinimumTickDamage ||
		!profile.IsModifierDamageProfileKnown {
		return game.DamageRange{}, errors.New("npc modifier damage unavailable")
	}
	tickProfile := ActionProfile{
		MinimumDamage:        profile.ModifierMinimumTickDamage,
		MaximumDamage:        profile.ModifierMaximumTickDamage,
		DamageCoefficient:    profile.ModifierTickDamageCoefficient,
		DescriptorMask:       profile.ModifierDescriptorMask,
		DamageType:           profile.ModifierDamageType,
		DamageSource:         profile.ModifierDamageSource,
		IsDamageProfileKnown: true,
	}
	damage, err := resolveAttackDamage(npc, tickProfile)
	if err != nil {
		return game.DamageRange{}, fmt.Errorf("npcModifierDamage: %w", err)
	}
	return damage, nil
}
