package npc

import (
	"errors"
	"time"
)

const (
	npcFirstAggroFlag = 0x20
	npcFirstAlertFlag = 0x200
)

func firstAggroAbility(plan SpawnPlan) *string {
	graph := plan.NPCProfile.AIGraph
	if graph == nil || !graph.IsResolved {
		return nil
	}
	if plan.IsFirstAlert {
		return graph.FirstAlertAbility
	}
	if plan.IsStartupInitialized && plan.IsSecondaryStart {
		return graph.FirstAggroAbility2
	}
	return graph.FirstAggroAbility
}

func firstAlertProfile(plan SpawnPlan, profile ActionProfile) ActionProfile {
	graph := plan.NPCProfile.AIGraph
	if graph == nil || !graph.IsResolved || plan.IsIntroductionComplete || plan.IsFixture ||
		plan.OwnerObjectID != 0 || plan.Introduction == SpawnIntroductionFloorWarp {
		return profile
	}
	directAggroPlan := plan
	directAggroPlan.IsFirstAlert = false
	directAbility := firstAggroAbility(directAggroPlan)
	alertAbility := graph.FirstAlertAbility
	if (directAbility == nil && alertAbility == nil) ||
		(directAbility != nil && alertAbility != nil && *directAbility == *alertAbility) {
		return profile
	}
	profile.PreAggroAnimationName = ""
	profile.FirstAggroIdleState = 0
	profile.FirstAggroAbilityName = ""
	profile.FirstAggroAnimationName = ""
	profile.FirstAggroAnimationDelay = 0
	profile.FirstAggroEffectName = ""
	profile.FirstAggroEffectDelay = 0
	profile.FirstAggroDelay = 0
	profile.FirstAggroRevealDelay = 0
	profile.FirstAggroCinematicDuration = 0
	profile.FirstAggroCinematicRadius = 0
	profile.IsFirstAggroFacingSuppressed = false
	profile.IsFirstAggroDurationKnown = true
	return profile
}

// Chunk 178 draws in Tick, after first-aggro admission. Keep the result on
// the actor so rejected ownership, profile reads and transport retries do not
// consume extra simulator words or change a previously accepted reaction.
func (e *Session) prepareFirstAggro(plan SpawnPlan) (SpawnPlan, error) {
	ability := firstAggroAbility(plan)
	if plan.IsRoarInitialized || ability == nil || *ability != "FirstAggro_Roar33" ||
		plan.IsFixture || plan.IsBoss || plan.IsIntroductionComplete || plan.OwnerObjectID != 0 ||
		plan.Introduction == SpawnIntroductionFloorWarp {
		return plan, nil
	}
	if e.startupRandom == nil {
		return SpawnPlan{}, errors.New("first aggro simulator random unavailable")
	}
	// Native math.random() narrows the MT conversion to float32 before Lua
	// compares it with the authored float32 probability.
	plan.IsRoarSelected = float32(e.startupRandom.Float64()) < float32(0.33)
	plan.IsRoarInitialized = true
	return plan, nil
}

func authoredFirstAggroReaction(plan SpawnPlan, profile ActionProfile) ActionProfile {
	ability := firstAggroAbility(plan)
	isElementalPet := profile.AbilityName == "FireStream" || profile.AbilityName == "ChannelLightningCage"
	if ability == nil || plan.IsIntroductionComplete || plan.IsFixture || plan.IsBoss ||
		(plan.OwnerObjectID != 0 && !isElementalPet) || plan.Introduction == SpawnIntroductionFloorWarp ||
		profile.FirstAggroCinematicDuration > 0 {
		return profile
	}
	isRoarSelected := false
	preAggroAnimationName := ""
	switch *ability {
	case "FirstAggro_Roar33":
		if !plan.IsRoarInitialized {
			return profile
		}
		isRoarSelected = plan.IsRoarSelected
	case "FirstAggro_Roar": // Chunk 994 delegates unconditionally to template 848.
		isRoarSelected = true
	case "FirstAggro_FaceTarget": // Chunk 575 has no animation or wait.
	case "FirstAggro_Anim", "FirstAggro_Anim_NonFacing":
		if plan.NPCProfile.FirstAggroAnimation.Name == "" {
			return profile
		}
	case "FirstAggro_ActivateRobot", "FirstAggro_VerdanthBasicHealer":
		preAggroAnimationName = profile.PreAggroAnimationName
	case "FirstAggro_Lowblow": // Build-103 chunk 326.
	default:
		return profile
	}
	profile.FirstAggroAbilityName = *ability
	profile.FirstAggroAnimationName = ""
	profile.FirstAggroAnimationDelay = 0
	profile.FirstAggroEffectName = ""
	profile.FirstAggroEffectDelay = 0
	profile.FirstAggroDelay = 0
	profile.FirstAggroRevealDelay = 0
	profile.PreAggroAnimationName = preAggroAnimationName
	profile.IsFirstAggroFacingSuppressed = false
	profile.IsFirstAggroDurationKnown = true
	if *ability == "FirstAggro_Anim" || *ability == "FirstAggro_Anim_NonFacing" {
		profile.FirstAggroAnimationName = plan.NPCProfile.FirstAggroAnimation.Name
		profile.FirstAggroDelay = plan.NPCProfile.FirstAggroAnimation.Duration
		profile.IsFirstAggroFacingSuppressed = *ability == "FirstAggro_Anim_NonFacing"
	}
	if isRoarSelected {
		profile.FirstAggroAnimationName = "first_aggro_roar"
		profile.FirstAggroDelay = 1750 * time.Millisecond
	}
	if *ability == "FirstAggro_ActivateRobot" {
		profile.FirstAggroAnimationName = "zlm_minn_tc_2_aggro"
		profile.FirstAggroDelay = 1299999952 * time.Nanosecond
		profile.IsFirstAggroFacingSuppressed = true
	}
	if *ability == "FirstAggro_VerdanthBasicHealer" {
		// Build-103 chunk 744 uses the ordinary first-aggro template wait.
		profile.FirstAggroAnimationName = "ver_minn_lf_05_unroot"
		profile.FirstAggroDelay = time.Second
		profile.IsFirstAggroFacingSuppressed = true
	}
	if *ability == "FirstAggro_Lowblow" {
		profile.FirstAggroAnimationName = "ctd_minn_tc_x2_aggro"
		profile.FirstAggroDelay = 1460000038 * time.Nanosecond
	}
	return profile
}
