package npc

import (
	"strings"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
)

const (
	nashiraFirstAggroStartDelay = 2 * time.Second
	nashiraFirstAggroDuration   = 9600 * time.Millisecond
	nashiraMovementSpeed        = 7
	nashiraNonCombatSpeed       = 5.5
)

// NashiraDuplicateObjectIDs includes defeated duplicates: the two splits are
// consumed for the boss's whole life, rather than for one hero's combat action.
func (e *Session) NashiraDuplicateObjectIDs(objectID uint32) []uint32 {
	if e == nil || objectID == 0 {
		return nil
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	objectIDs := make([]uint32, 0, 3)
	for _, childObjectID := range e.objectIDs {
		child := e.npcs[childObjectID]
		if child.Plan.OwnerObjectID == objectID && IsNashiraNoun(child.Plan.NounName) {
			objectIDs = append(objectIDs, childObjectID)
		}
	}
	return objectIDs
}

// NashiraCloneProfile keeps combat behavior without replaying the boss entrance.
func NashiraCloneProfile(profile ActionProfile) ActionProfile {
	profile.FirstAggroAnimationName = ""
	profile.FirstAggroEffectName = ""
	profile.FirstAggroEffectDelay = 0
	profile.FirstAggroRevealDelay = 0
	profile.FirstAggroDelay = 0
	profile.FirstAggroCinematicDuration = 0
	profile.FirstAggroCinematicRadius = 0
	profile.IsFirstAggroDurationKnown = true
	return profile
}

func NashiraShadowTossProfile(nounName string) (ActionProfile, bool) {
	rank := shadowBossRank(nounName)
	if rank == 0 {
		return ActionProfile{}, false
	}
	cooldowns := [...]time.Duration{6 * time.Second, 5 * time.Second, 4 * time.Second}
	ranges := [...]float32{16, 18, 20}
	minimumDamages := [...]float32{18, 24, 30}
	maximumDamages := [...]float32{24, 30, 36}
	projectileSpeeds := [...]float32{4, 6, 8}
	closeSpeeds := [...]float32{2, 3, 4}
	index := rank - 1
	return ActionProfile{
		Family: ActionProjectile, AbilityName: "ShadowToss",
		AnimationName:                 "cast_shadowtoss_far",
		NearAnimationName:             "cast_shadowtoss_near",
		FarAnimationName:              "cast_shadowtoss_far",
		FirstAggroAnimationName:       "shadowboss_onaggro",
		FirstAggroEffectName:          "black_hole_effect",
		FirstAggroEffectDelay:         nashiraFirstAggroStartDelay,
		FirstAggroRevealDelay:         nashiraFirstAggroStartDelay,
		FirstAggroDelay:               nashiraFirstAggroDuration,
		FirstAggroCinematicDuration:   nashiraFirstAggroDuration,
		FirstAggroCinematicRadius:     100,
		HitDelay:                      930 * time.Millisecond,
		ReleaseDelay:                  2 * time.Second,
		Cooldown:                      cooldowns[index],
		Range:                         ranges[index],
		MovementSpeed:                 nashiraMovementSpeed,
		NonCombatMovementSpeed:        nashiraNonCombatSpeed,
		MinimumDamage:                 minimumDamages[index],
		MaximumDamage:                 maximumDamages[index],
		DescriptorMask:                1<<3 | 1<<7,
		DamageType:                    4,
		DamageSource:                  1,
		ProjectileNoun:                "Ability_Epic_Fireball.Noun",
		TrailEffectName:               "shadow_lob01.ServerEventDef",
		ImpactEffectName:              "shadowtoss_impact.ServerEventDef",
		ProjectileSpeed:               projectileSpeeds[index],
		ProjectileHeight:              12,
		ProjectileCloseRange:          8,
		ProjectileCloseHeight:         12,
		ProjectileCloseSpeed:          closeSpeeds[index],
		Radius:                        1,
		ProjectileOffset:              game.Vec3{X: 3, Y: 5, Z: -2},
		ProjectileCloseOffset:         game.Vec3{X: -5, Y: 3, Z: 2},
		IsDamageProfileKnown:          true,
		IsFirstAggroDurationKnown:     true,
		IsProjectileCloseOffsetXFound: true,
		IsProjectileCloseOffsetYFound: true,
		IsProjectileCloseOffsetZFound: true,
	}, true
}

func NashiraSwipeProfile(nounName string) (ActionProfile, bool) {
	rank := shadowBossRank(nounName)
	if rank == 0 {
		return ActionProfile{}, false
	}
	cooldowns := [...]time.Duration{5 * time.Second, 4 * time.Second, 3 * time.Second}
	index := rank - 1
	return ActionProfile{
		Family: ActionMelee, AbilityName: "ShadowBossSwipe",
		AnimationName:               "shadow_boss_swipe_a",
		FirstAggroAnimationName:     "shadowboss_onaggro",
		FirstAggroEffectName:        "black_hole_effect",
		FirstAggroEffectDelay:       nashiraFirstAggroStartDelay,
		FirstAggroRevealDelay:       nashiraFirstAggroStartDelay,
		FirstAggroDelay:             nashiraFirstAggroDuration,
		FirstAggroCinematicDuration: nashiraFirstAggroDuration,
		FirstAggroCinematicRadius:   100,
		HitDelay:                    1167 * time.Millisecond,
		ReleaseDelay:                3100 * time.Millisecond,
		Cooldown:                    cooldowns[index],
		Range:                       4,
		Radius:                      6,
		MovementSpeed:               nashiraMovementSpeed,
		NonCombatMovementSpeed:      nashiraNonCombatSpeed,
		MinimumDamage:               12,
		MaximumDamage:               24,
		DamageCoefficient:           0.05,
		DescriptorMask:              67,
		DamageType:                  4,
		DamageSource:                0,
		ImpactEffectName:            "necro_common_hit_large.ServerEventDef",
		IsDamageProfileKnown:        true,
		IsFirstAggroDurationKnown:   true,
	}, true
}

func NashiraSwipeVariant(profile ActionProfile, animationRoll float64) ActionProfile {
	animations := [...]string{
		"shadow_boss_swipe_a",
		"shadow_boss_swipe_b",
		"shadow_boss_swipe_c",
		"shadow_boss_swipe_d",
	}
	index := int(animationRoll * float64(len(animations)))
	profile.AnimationName = animations[index]
	if index >= 2 {
		// Preserve attack-speed adjustments that may already be on the profile.
		profile.HitDelay = time.Duration(float64(profile.HitDelay) * 0.833 / 1.167)
		profile.ReleaseDelay = time.Duration(float64(profile.ReleaseDelay) * 2.33 / 3.1)
	}
	return profile
}

func NashiraPanicProfile(nounName string) (ActionProfile, bool) {
	rank := shadowBossRank(nounName)
	if rank == 0 {
		return ActionProfile{}, false
	}
	cooldowns := [...]time.Duration{20 * time.Second, 16 * time.Second, 12 * time.Second}
	ranges := [...]float32{20, 25, 30}
	minimumRanges := [...]float32{5, 10, 10}
	durations := [...]time.Duration{2 * time.Second, 2500 * time.Millisecond, 3 * time.Second}
	return ActionProfile{
		Family: ActionRetainedArea, AbilityName: "CastShadowPanic",
		AnimationName:             "cast_shadow_panic",
		HitDelay:                  366666675 * time.Nanosecond,
		ReleaseDelay:              1633332968 * time.Nanosecond,
		Cooldown:                  cooldowns[rank-1],
		Range:                     ranges[rank-1],
		MinimumRange:              minimumRanges[rank-1],
		ModifierName:              "ShadowPanic",
		ModifierDuration:          durations[rank-1],
		MovementSpeed:             nashiraMovementSpeed,
		NonCombatMovementSpeed:    nashiraNonCombatSpeed,
		IsDamageProfileKnown:      true,
		IsFirstAggroDurationKnown: true,
	}, true
}

func NashiraFiendNoun(nounName string) (string, bool) {
	switch shadowBossRank(nounName) {
	case 1:
		return "ShadowBossMinion.Noun", true
	case 2:
		return "ShadowBossMinion_2.Noun", true
	case 3:
		return "ShadowBossMinion_3.Noun", true
	default:
		return "", false
	}
}

func NashiraFiendProfile(nounName string) (ActionProfile, bool) {
	var rank int
	switch strings.ToLower(nounName) {
	case "shadowbossminion.noun":
		rank = 1
	case "shadowbossminion_2.noun":
		rank = 2
	case "shadowbossminion_3.noun":
		rank = 3
	default:
		return ActionProfile{}, false
	}
	profile := shooterPoisonSpitProfile(
		3500*time.Millisecond, 14, 6, 5+float32(rank), 4, false,
	)
	profile.FirstAggroAbilityName = "FirstAggro_ShadowSpawn"
	profile.FirstAggroAnimationName = "gen_aggro_su_voidzone"
	profile.FirstAggroEffectName = shadowEntranceEffectName
	profile.FirstAggroDelay = 1059999942 * time.Nanosecond
	profile.IsFirstAggroDurationKnown = true
	return profile, true
}

func IsTossActionProfile(profile ActionProfile) bool {
	switch profile.AbilityName {
	case "NoctFlyerLob", "SleepMushroom", "CitadelGrenadeRoll", "HurlMagma",
		"NomadShielderGrenade", "ShadowToss", "BabyToss":
		return true
	default:
		return false
	}
}

func IsNashiraNoun(nounName string) bool {
	return shadowBossRank(nounName) != 0
}

func (e Snapshot) NashiraTossReady(at time.Time) bool {
	return !at.Before(e.nashiraTossReadyAt)
}

func (e Snapshot) NashiraSwipeReady(at time.Time) bool {
	return !at.Before(e.nashiraSwipeReadyAt)
}

func (e Snapshot) IsNashiraPanicReady(at time.Time) bool {
	return !at.Before(e.nashiraPanicReadyAt)
}

func (e *Session) PayNashiraCooldown(plan AttackPlan, at time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[plan.SourceObjectID]
	if !isFound || actor.IsDefeated || !actor.IsActionStarted || actor.ActionGeneration != plan.ActionGeneration ||
		!IsNashiraNoun(actor.Plan.NounName) {
		return false
	}
	switch plan.Profile.AbilityName {
	case "ShadowToss":
		if !actor.NashiraTossReady(at) {
			return false
		}
		actor.nashiraTossReadyAt = at.Add(plan.Profile.Cooldown)
	case "ShadowBossSwipe":
		if !actor.NashiraSwipeReady(at) {
			return false
		}
		actor.nashiraSwipeReadyAt = at.Add(plan.Profile.Cooldown)
	case "CastShadowPanic":
		if !actor.IsNashiraPanicReady(at) {
			return false
		}
		actor.nashiraPanicReadyAt = at.Add(plan.Profile.Cooldown)
	default:
		return false
	}
	e.npcs[plan.SourceObjectID] = actor
	return true
}

func shadowBossRank(nounName string) int {
	switch strings.ToLower(nounName) {
	case "shadowboss.noun":
		return 1
	case "shadowboss_2.noun":
		return 2
	case "shadowboss_3.noun":
		return 3
	default:
		return 0
	}
}
