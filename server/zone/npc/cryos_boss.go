package npc

import (
	"math"
	"strings"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
)

const cryosBossFirstAggroDuration = 12433334350 * time.Nanosecond

func IsMerakNoun(nounName string) bool {
	return cryosBossRank(nounName) != 0
}

// AccrueMerakDamage shares chunk 607's summon threshold across all attackers.
func (e *Session) AccrueMerakDamage(objectID uint32, damage, threshold float32, limit int) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[objectID]
	if !isFound || actor.IsDefeated || !IsMerakNoun(actor.Plan.NounName) ||
		damage <= 0 || threshold <= 0 || limit <= 0 {
		return 0
	}
	total := actor.merakDamage + damage
	if math.IsNaN(float64(total)) || math.IsInf(float64(total), 0) {
		return 0
	}
	// Equality retains the full budget. Excess summons beyond the cap are spent.
	count := 0
	if total > threshold {
		earned := math.Floor(float64(total / threshold))
		if math.IsInf(earned, 0) {
			return 0
		}
		total -= float32(earned) * threshold
		count = int(min(earned, float64(limit)))
	}
	actor.merakDamage = total
	e.npcs[objectID] = actor
	return count
}

// RestoreMerakDamage keeps unpaid summons available if admission or publication failed.
func (e *Session) RestoreMerakDamage(objectID uint32, damage float32) {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[objectID]
	if !isFound || actor.IsDefeated || !IsMerakNoun(actor.Plan.NounName) {
		return
	}
	actor.merakDamage += damage
	e.npcs[objectID] = actor
}

// Merak's gambit can be re-entered by pursuit and by the cast's own release.
// The current action's recovery window starts when its cast releases.
func (e Snapshot) IsMerakCasting(at time.Time) bool {
	state := e.combatIdle
	return e.IsActionStarted && state.lifeGeneration == e.Mutation.Generation &&
		state.windowOwner == e.ActionOwner && state.windowGeneration == e.ActionGeneration &&
		at.Before(state.windowStartsAt)
}

func (e Snapshot) MerakReadyAt(abilityName string) time.Time {
	if abilityName == "ChainLightningBolt" {
		return e.merakBoltReadyAt
	}
	return e.merakMeleeReadyAt
}

// Build 103 0x9e037d subtracts elapsed cast time when the hit pays the cooldown.
func (e *Session) PayMerakCooldown(plan AttackPlan, startedAt time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[plan.SourceObjectID]
	if !isFound || actor.IsDefeated || actor.HitPoint <= 0 || !actor.IsActionStarted || actor.ActionGeneration != plan.ActionGeneration ||
		cryosBossRank(actor.Plan.NounName) == 0 || startedAt.IsZero() || startedAt.Before(actor.MerakReadyAt(plan.Profile.AbilityName)) {
		return false
	}
	switch plan.Profile.AbilityName {
	case "ChainLightningBolt":
		actor.merakBoltReadyAt = startedAt.Add(plan.Profile.Cooldown)
	case "CryosBossMelee":
		actor.merakMeleeReadyAt = startedAt.Add(plan.Profile.Cooldown)
	default:
		return false
	}
	e.npcs[plan.SourceObjectID] = actor
	return true
}

func CryosBossChainLightningProfile(nounName string) (ActionProfile, bool) {
	rank := cryosBossRank(nounName)
	if rank == 0 {
		return ActionProfile{}, false
	}
	ranges := [...]float32{5, 7.5, 10}
	minimumDamages := [...]float32{8, 12, 16}
	return ActionProfile{
		Family: ActionCone, AbilityName: "ChainLightningBolt",
		AnimationName:               "cry_el_boss_chain_lightning",
		FirstAggroAnimationName:     "cry_el_boss_burrow_out",
		FirstAggroRevealDelay:       2 * time.Second,
		FirstAggroDelay:             cryosBossFirstAggroDuration,
		FirstAggroCinematicDuration: cryosBossFirstAggroDuration,
		FirstAggroCinematicRadius:   100,
		FirstAggroCinematicOffset:   game.Vec3{X: 3 / math.Sqrt2, Y: 3 / math.Sqrt2},
		HitDelay:                    2300 * time.Millisecond,
		ReleaseDelay:                4500 * time.Millisecond,
		Cooldown:                    10 * time.Second,
		Range:                       ranges[rank-1],
		MovementSpeed:               5,
		NonCombatMovementSpeed:      3,
		MinimumDamage:               minimumDamages[rank-1],
		MaximumDamage:               30,
		DescriptorMask:              1 << 7,
		DamageType:                  3,
		DamageSource:                1,
		ModifierName:                "CryosBossShock",
		ModifierDuration:            2500 * time.Millisecond,
		ModifierChance:              100,
		MaximumTargetCount:          6,
		TrailEffectName:             "cryos_boss_chain_lightning_attack_beam_effect.ServerEventDef",
		SecondaryTrailEffectName:    "cryos_boss_chain_lightning_link_effect.ServerEventDef",
		TargetEffectName:            "cryos_boss_chain_lightning_attack_beam_effect_target.ServerEventDef",
		ImpactEffectName:            "cryos_boss_electric_beam_hit_effect.ServerEventDef",
		Radius:                      10, Angle: 360,
		IsDamageProfileKnown:      true,
		IsFirstAggroDurationKnown: true,
	}, true
}

func CryosBossMeleeProfile(nounName string) (ActionProfile, bool) {
	rank := cryosBossRank(nounName)
	if rank == 0 {
		return ActionProfile{}, false
	}
	cooldowns := [...]time.Duration{3 * time.Second, 2500 * time.Millisecond, 2 * time.Second}
	return ActionProfile{
		Family: ActionMelee, AbilityName: "CryosBossMelee",
		AnimationName:               "cry_el_boss_melee_attack",
		FirstAggroAnimationName:     "cry_el_boss_burrow_out",
		FirstAggroRevealDelay:       2 * time.Second,
		FirstAggroDelay:             cryosBossFirstAggroDuration,
		FirstAggroCinematicDuration: cryosBossFirstAggroDuration,
		FirstAggroCinematicRadius:   100,
		FirstAggroCinematicOffset:   game.Vec3{X: 3 / math.Sqrt2, Y: 3 / math.Sqrt2},
		HitDelay:                    time.Second,
		ReleaseDelay:                3450 * time.Millisecond,
		Cooldown:                    cooldowns[rank-1],
		Range:                       2.5,
		MovementSpeed:               5,
		NonCombatMovementSpeed:      3,
		MinimumDamage:               14,
		MaximumDamage:               20,
		DamageCoefficient:           0.05,
		DescriptorMask:              1 | 1<<1 | 1<<6,
		DamageType:                  3,
		DamageSource:                0,
		ModifierName:                "CryosBoss_Knockback",
		ModifierChance:              100,
		ImpactEffectName:            "plasma_common_electric_hit_medium_effect.ServerEventDef",
		ForcedMovementSpeed:         20,
		ForcedMovementDistance:      15,
		ForcedMovementReactionName:  "react_knockback",
		Radius:                      3.5, Angle: 360,
		IsDamageProfileKnown:      true,
		IsFirstAggroDurationKnown: true,
	}, true
}

func cryosBossRank(nounName string) int {
	switch strings.ToLower(nounName) {
	case "cryosboss.noun":
		return 1
	case "cryosboss_2.noun":
		return 2
	case "cryosboss_3.noun":
		return 3
	default:
		return 0
	}
}
