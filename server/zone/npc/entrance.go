package npc

import "time"

// Chunk 875's first-aggro template plays the special robot activation before
// releasing its combat action. Select the same startup branch as the idle;
// an absent secondary ability must not fall back to the primary entrance.
func authoredRobotEntrance(plan SpawnPlan, profile ActionProfile) ActionProfile {
	if plan.IsFixture || plan.OwnerObjectID != 0 || plan.IsIntroductionComplete ||
		plan.Introduction == SpawnIntroductionFloorWarp ||
		profile.FirstAggroAnimationName != "" || profile.FirstAggroDelay > 0 ||
		profile.FirstAggroRevealDelay > 0 || profile.FirstAggroCinematicDuration > 0 {
		return profile
	}
	graph := plan.NPCProfile.AIGraph
	if graph == nil || !graph.IsResolved {
		return profile
	}
	ability := graph.FirstAggroAbility
	if plan.IsStartupInitialized && plan.IsSecondaryStart {
		ability = graph.FirstAggroAbility2
	}
	if ability == nil || *ability != "FirstAggro_ActivateSpecialRobot" {
		return profile
	}
	profile.FirstAggroAbilityName = *ability
	profile.FirstAggroAnimationName = "zlm_lieu_tc_3_aggro"
	profile.FirstAggroDelay = 1559999942 * time.Nanosecond
	profile.IsFirstAggroFacingSuppressed = true
	profile.IsFirstAggroDurationKnown = true
	return profile
}

// These ordinary entrance animations/times come from the indexed client Lua
// FirstAggro scripts, not the attack chosen by a noun's combat profile. Boss
// cinematics and SetAnimationStateToAggro keep their existing dedicated paths.
func authoredInvisibleEntrance(plan SpawnPlan, profile ActionProfile) ActionProfile {
	ability := firstAggroAbility(plan)
	if ability == nil || (plan.IsSecondaryStart && !plan.IsFirstAlert) ||
		profile.FirstAggroCinematicDuration > 0 || profile.FirstAggroRevealDelay > 0 {
		return profile
	}
	animation := ""
	duration := time.Duration(0)
	switch *ability {
	case "FirstAggro_BeamIn": // chunk 572
		animation, duration = "gen_aggro_sp_beam_in", 1230*time.Millisecond
	case "FirstAggro_BeamIn_Agent": // chunk 537
		animation, duration = "gen_aggro_agent_beam_in", 2100*time.Millisecond
	case "FirstAggro_BeamIn_Tutorial": // chunk 509
		animation, duration = "character_teleport_in", 1291666985*time.Nanosecond
	case "FirstAggro_CitadelBasicMeleeUnburrow": // chunk 379
		animation, duration = "cry_minn_el_1_burrow_out", 1630*time.Millisecond
	case "FirstAggro_CitadelBossMinion": // chunk 879
		animation, duration = "ctd_boss_tc_minion_drop_in", 900*time.Millisecond
	case "FirstAggro_CryosBoss_Minion": // chunk 838
		animation, duration = "cry_el_boss_minion_spawn", 1800*time.Millisecond
	case "FirstAggro_CyberDropIn": // chunk 871
		animation, duration = "gen_aggro_tc_drop_in", 1500*time.Millisecond
	case "FirstAggro_FlyIn", "FirstAggro_FlyIn_Zlm": // chunks 244, 593
		animation, duration = "gen_aggro_su_fly_in", 1500*time.Millisecond
	case "FirstAggro_SpawnEater_Minion": // chunk 547
		animation, duration = "ver_minn_lf_spawneater_minion_spawn", 1630*time.Millisecond
		profile.IsFirstAggroFacingSuppressed = true
	case "FirstAggro_SpreadUnburrow": // chunk 488
		animation, duration = "cry_lieu_el_spread_burrow_out", 1630*time.Millisecond
	case "FirstAggro_Unburrow": // chunk 500; 744 registers a different ability
		animation, duration = "cast_burrow_out", 1900*time.Millisecond
	default:
		return profile
	}
	profile.FirstAggroAnimationName = animation
	profile.FirstAggroDelay = duration
	profile.FirstAggroRevealDelay = 0
	profile.IsFirstAggroDurationKnown = true
	return profile
}

const shadowEntranceEffectName = "shadow_doppler_void_zone_effect.ServerEventDef"
const TurretEntranceEffectName = "bee_turret_active_effect.ServerEventDef"

func (e ActionProfile) IsIntroductionAttachment() bool {
	if e.FirstAggroAbilityName == "FirstAggro_Turret" {
		return e.FirstAggroEffectName == TurretEntranceEffectName
	}
	return e.FirstAggroEffectName == shadowEntranceEffectName &&
		(e.FirstAggroAbilityName == "FirstAggro_ShadowSpawn" || e.FirstAggroAbilityName == "FirstAggro_ShadowSpawnLeech")
}

func authoredShadowEntrance(plan SpawnPlan, profile ActionProfile) (ActionProfile, bool) {
	ability := firstAggroAbility(plan)
	if ability == nil || plan.IsFixture || plan.IsBoss || plan.OwnerObjectID != 0 ||
		plan.IsIntroductionComplete || plan.Introduction == SpawnIntroductionFloorWarp ||
		profile.FirstAggroCinematicDuration > 0 || profile.FirstAggroRevealDelay > 0 ||
		(profile.FirstAggroEffectName != "" && profile.FirstAggroEffectName != shadowEntranceEffectName) {
		return profile, false
	}
	if *ability != "FirstAggro_ShadowSpawn" && *ability != "FirstAggro_ShadowSpawnLeech" {
		return profile, false
	}
	// Build 103 chunk 641 invokes chunk 158's table for Tick. Both use the
	// same visibility, animation, effect and wait in first-aggro template 848.
	profile.FirstAggroAbilityName = *ability
	profile.PreAggroAnimationName = ""
	profile.FirstAggroAnimationName = "gen_aggro_su_voidzone"
	profile.FirstAggroAnimationDelay = 0
	profile.FirstAggroEffectName = shadowEntranceEffectName
	profile.FirstAggroEffectDelay = 0
	profile.FirstAggroDelay = 1059999942 * time.Nanosecond
	profile.IsFirstAggroDurationKnown = true
	profile.IsFirstAggroFacingSuppressed = false
	return profile, true
}
