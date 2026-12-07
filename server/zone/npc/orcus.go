package npc

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
)

type OrcusSpawnDefinition struct {
	ServantNoun         string
	MaximumServant      int
	ServantCountPerCast int
	ServantDistance     float32
	FirstSpawnDelay     time.Duration
	SpawnInterval       time.Duration
	Cooldown            time.Duration
	AnimationName       string
	ServantProfile      game.CampaignNPCProfile
	ServantAction       ActionProfile
}

func OrcusSpawnProfile(nounName string) (OrcusSpawnDefinition, bool) {
	if strings.EqualFold(nounName, "VerdanthBossTest.Noun") {
		nounName = "VerdanthBoss.Noun"
	}
	servantNoun := ""
	maximumServant := 0
	movementSpeed := float32(0)
	nonCombatMovementSpeed := float32(0)
	switch strings.ToLower(nounName) {
	case "verdanthboss.noun":
		servantNoun, maximumServant = "Verdanth_Boss_Spawn.Noun", 10
		movementSpeed, nonCombatMovementSpeed = 6, 3
	case "verdanthboss_2.noun":
		servantNoun, maximumServant = "Verdanth_Boss_Spawn2.Noun", 15
		movementSpeed, nonCombatMovementSpeed = 9, 4
	case "verdanthboss_3.noun":
		servantNoun, maximumServant = "Verdanth_Boss_Spawn3.Noun", 20
		movementSpeed, nonCombatMovementSpeed = 12, 5
	default:
		return OrcusSpawnDefinition{}, false
	}
	return OrcusSpawnDefinition{
		ServantNoun: servantNoun, MaximumServant: maximumServant,
		ServantCountPerCast: 3, ServantDistance: 15, FirstSpawnDelay: 769999981 * time.Nanosecond,
		SpawnInterval: 1370000005 * time.Nanosecond, Cooldown: 18 * time.Second,
		AnimationName: "boss_lf_spawneater_attack1",
		ServantAction: ActionProfile{
			Family: ActionMelee, AbilityName: "VerdanthBossMinionMelee",
			AnimationName:           "cast_tailzap",
			FirstAggroAnimationName: "ver_minn_lf_spawneater_minion_spawn",
			FirstAggroEffectName:    "burrower_burrowIn.ServerEventDef",
			FirstAggroDelay:         1629999995 * time.Nanosecond,
			HitDelay:                430000007 * time.Nanosecond,
			ReleaseDelay:            1429999948 * time.Nanosecond,
			Cooldown:                2 * time.Second,
			Range:                   0.75,
			MovementSpeed:           movementSpeed,
			NonCombatMovementSpeed:  nonCombatMovementSpeed,
			MinimumDamage:           2, MaximumDamage: 5,
			DescriptorMask: 67, DamageType: 2, DamageSource: 0,
			ImpactEffectName:          "life_common_melee_hit.ServerEventDef",
			DamageCoefficient:         0.05,
			IsDamageProfileKnown:      true,
			IsFirstAggroDurationKnown: true,
		},
	}, true
}

func OrcusFallbackProfile(nounName string) (ActionProfile, bool) {
	movementSpeed := float32(0)
	nonCombatMovementSpeed := float32(0)
	switch strings.ToLower(nounName) {
	case "verdanthboss.noun":
		movementSpeed, nonCombatMovementSpeed = 7, 5.5
	case "verdanthboss_2.noun":
		movementSpeed, nonCombatMovementSpeed = 10.5, 5.5
	case "verdanthboss_3.noun":
		movementSpeed, nonCombatMovementSpeed = 14, 5.5
	default:
		return ActionProfile{}, false
	}
	return ActionProfile{
		Family: ActionNomadDrone, AbilityName: "VerdanthBossMelee",
		AnimationName: "ver_boss_lf_spawneater_melee",
		HitDelay:      500 * time.Millisecond,
		ReleaseDelay:  2 * time.Second, Cooldown: 3 * time.Second,
		Range: 8, Radius: 3, MovementSpeed: movementSpeed,
		NonCombatMovementSpeed: nonCombatMovementSpeed,
		MinimumDamage:          14, MaximumDamage: 20, DamageCoefficient: 0.05,
		DescriptorMask: 67, DamageType: 2, DamageSource: 0, IsDamageProfileKnown: true,
		ImpactEffectName:            "life_common_melee_hit_pc.ServerEventDef",
		FirstAggroAnimationName:     "boss_lf_spawneater_aggro",
		FirstAggroAnimationDelay:    1600000023 * time.Nanosecond,
		FirstAggroDelay:             9199999929 * time.Nanosecond,
		FirstAggroCinematicDuration: 9199999929 * time.Nanosecond,
		FirstAggroCinematicRadius:   100,
		IsFirstAggroDurationKnown:   true,
	}, true
}

func OrcusGroundSlamProfile(nounName string) (ActionProfile, bool) {
	fallback, isFound := OrcusFallbackProfile(nounName)
	if !isFound {
		return ActionProfile{}, false
	}
	return ActionProfile{
		Family: ActionCone, AbilityName: "VerdanthBoss_GroundSlam",
		AnimationName: "boss_lf_groundslam",
		HitDelay:      2450 * time.Millisecond, ReleaseDelay: 6 * time.Second,
		Cooldown: 25 * time.Second, Range: 5,
		MovementSpeed:          fallback.MovementSpeed,
		NonCombatMovementSpeed: fallback.NonCombatMovementSpeed,
		MinimumDamage:          15, MaximumDamage: 20,
		DescriptorMask: 72, DamageType: 2, DamageSource: 0,
		ImpactEffectName: "life_common_melee_hit_pc.ServerEventDef",
		Radius:           10, Angle: 360, IsDamageProfileKnown: true,
	}, true
}

func OrcusDiseaseConeProfile(nounName string) (ActionProfile, bool) {
	fallback, isFound := OrcusFallbackProfile(nounName)
	if !isFound {
		return ActionProfile{}, false
	}
	return ActionProfile{
		Family: ActionCone, AbilityName: "VerdanthBossDiseaseCone",
		AnimationName: "boss_lf_spawneater_attack2",
		HitDelay:      2 * time.Second, ReleaseDelay: 4470 * time.Millisecond,
		Cooldown: 15 * time.Second, Range: 5,
		MovementSpeed:          fallback.MovementSpeed,
		NonCombatMovementSpeed: fallback.NonCombatMovementSpeed,
		ModifierName:           "VerdanthBossPrimaryPlague",
		ModifierDuration:       6 * time.Second, ModifierChance: 100,
		ModifierTickDuration:      time.Second,
		ModifierMinimumTickDamage: 8, ModifierMaximumTickDamage: 8,
		ModifierTickDamageCoefficient: 0.05,
		ModifierDescriptorMask:        36, ModifierDamageType: 2,
		ModifierDamageSource: 1, ModifierMaximumStack: 1,
		TargetEffectName: "status_diseased.ServerEventDef",
		Radius:           10, Angle: 55, IsModifierDamageProfileKnown: true,
	}, true
}

func OrcusConsumeProfile(nounName string) (ActionProfile, bool) {
	if strings.EqualFold(nounName, "VerdanthBossTest.Noun") {
		nounName = "VerdanthBoss.Noun"
	}
	fallback, isFound := OrcusFallbackProfile(nounName)
	if !isFound {
		return ActionProfile{}, false
	}
	minimumHealing := float32(0)
	maximumHealing := float32(0)
	switch strings.ToLower(nounName) {
	case "verdanthboss.noun":
		minimumHealing, maximumHealing = 40, 60
	case "verdanthboss_2.noun":
		minimumHealing, maximumHealing = 60, 100
	case "verdanthboss_3.noun":
		minimumHealing, maximumHealing = 80, 140
	default:
		return ActionProfile{}, false
	}
	return ActionProfile{
		AbilityName: "Consume", AnimationName: "ver_boss_lf_spawneater_eat_spawn",
		HitDelay: 1567 * time.Millisecond, ReleaseDelay: 4200 * time.Millisecond,
		Radius: 4, MovementSpeed: fallback.MovementSpeed,
		NonCombatMovementSpeed: fallback.NonCombatMovementSpeed,
		MinimumHealing:         minimumHealing, MaximumHealing: maximumHealing,
		IsFirstAggroDurationKnown: true,
	}, true
}

// OwnedActiveCandidates returns living actors created by one NPC within the
// authored consume radius, ordered from nearest to farthest.
func (s *Session) OwnedActiveCandidates(
	ownerObjectID uint32, maximumRange float32,
) []Snapshot {
	if s == nil || ownerObjectID == 0 || maximumRange <= 0 ||
		math.IsNaN(float64(maximumRange)) || math.IsInf(float64(maximumRange), 0) {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	owner, isFound := s.npcs[ownerObjectID]
	if !isFound || owner.IsDefeated || !owner.IsPublished || owner.HitPoint <= 0 {
		return nil
	}
	candidates := make([]Snapshot, 0)
	for _, objectID := range s.objectIDs {
		candidate := s.npcs[objectID]
		if candidate.Plan.OwnerObjectID != ownerObjectID || candidate.IsDefeated ||
			!candidate.IsPublished || candidate.HitPoint <= 0 ||
			zonegeometry.Distance(owner.Plan.Position, candidate.Plan.Position) > maximumRange {
			continue
		}
		candidates = append(candidates, candidate)
	}
	slices.SortFunc(candidates, func(left Snapshot, right Snapshot) int {
		leftDistance := zonegeometry.Distance(owner.Plan.Position, left.Plan.Position)
		rightDistance := zonegeometry.Distance(owner.Plan.Position, right.Plan.Position)
		if leftDistance < rightDistance {
			return -1
		}
		if leftDistance > rightDistance {
			return 1
		}
		return cmp.Compare(left.Plan.ObjectID, right.Plan.ObjectID)
	})
	return candidates
}
