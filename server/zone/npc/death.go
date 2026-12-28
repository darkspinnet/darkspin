package npc

import (
	"strings"
	"time"
)

type DeathPresentation struct {
	AnimationName        string
	AnimationDuration    time.Duration
	PresentationDuration time.Duration
	DeleteDelay          time.Duration
}

type DeathAbility struct {
	AnimationName string
	DeleteDelay   time.Duration
	EffectName    string
}

// DeathAbilityForPlan projects reviewed build-103 death callbacks that delete
// their actor at the authored deadline without an ordinary corpse fade.
func DeathAbilityForPlan(plan SpawnPlan) (DeathAbility, bool) {
	graph := plan.NPCProfile.AIGraph
	if graph == nil || !graph.IsResolved || graph.DeathAbility == nil ||
		(graph.DeathCondition != nil && *graph.DeathCondition != "") {
		return DeathAbility{}, false
	}
	switch strings.TrimSuffix(strings.ToLower(*graph.DeathAbility), ".ability") {
	case "cryosbossdeath":
		return DeathAbility{AnimationName: "cry_el_boss_death", DeleteDelay: 25 * time.Second}, true
	case "verdanthbossdeath":
		return DeathAbility{AnimationName: "ver_boss_lf_spawneater_death", DeleteDelay: 20500 * time.Millisecond}, true
	case "scaldronbossdeath":
		return DeathAbility{AnimationName: "sca_boss_death", DeleteDelay: 50 * time.Second}, true
	case "shadowbossdeath":
		// Owned copies use the separate immediate swarm branch in campaign death.
		return DeathAbility{AnimationName: "shadowboss_dead", DeleteDelay: 7566667080 * time.Nanosecond}, true
	case "scaldronbasicmines_ondeath":
		return DeathAbility{AnimationName: "sca_minn_el_01_death", DeleteDelay: 300 * time.Millisecond}, true
	case "stalagmitedeath": // Build 103 chunk 45.
		return DeathAbility{EffectName: "cryos_stalagmite_destruction_effect.ServerEventDef", DeleteDelay: 200 * time.Millisecond}, true
	default:
		return DeathAbility{}, false
	}
}

// ScaldronBoss_Stage1Death waits this raw Lua duration before retiring the
// original body. The subsequent second-aggro camera has its own clock.
const CorruptorStageOneDeathDuration = 11199999809 * time.Nanosecond
const CorruptorStageOneDeathAnimation = "sca_boss_blink_out"
const CorruptorStageOnePortalWait = 120 * time.Second
const CorruptorStageOneExitDelay = 2 * time.Second

// DeathPresentationForNoun supplies authored presentation for campaign NPC rigs
// whose physics records are not yet part of the curated noun catalog.
func DeathPresentationForNoun(nounName string) (DeathPresentation, bool) {
	switch strings.ToLower(nounName) {
	case "shadowboss.noun", "shadowboss_2.noun", "shadowboss_3.noun":
		// ShadowBoss/ShadowBoss1.CharacterAnimation name the state
		// shadowboss_dead; the nct_boss_* name identifies its raw clip.
		return destructorDeathPresentation("shadowboss_dead", 227), true
	case "zelemboss.noun", "zelemboss_2.noun", "zelemboss_3.noun":
		return destructorDeathPresentation("zlm_boss_sp_death", 250), true
	case "verdanthboss.noun", "verdanthboss_2.noun", "verdanthboss_3.noun":
		return destructorDeathPresentation("ver_boss_lf_spawneater_death", 525), true
	case "cryosboss.noun", "cryosboss_2.noun", "cryosboss_3.noun":
		return destructorDeathPresentation("cry_el_boss_death", 296), true
	case "citadelboss.noun", "citadelboss_2.noun", "citadelboss_3.noun":
		// Retire the body at the end of the clip, before the victory delay and ordinary corpse fade.
		const frames = 480
		presentation := destructorDeathPresentation("ctd_boss_tc_death", frames)
		presentation.DeleteDelay = presentation.AnimationDuration
		return presentation, true
	case "scaldronboss.noun", "scaldronboss_2.noun", "scaldronboss_3.noun":
		return DeathPresentation{AnimationName: CorruptorStageOneDeathAnimation, PresentationDuration: CorruptorStageOneDeathDuration}, true
	case "scaldronboss_stage2.noun", "scaldronboss_stage2_2.noun", "scaldronboss_stage2_3.noun":
		return destructorDeathPresentation("sca_boss_death", 662), true
	case "nocturnabasichealthdrain.noun",
		"nocturnabasichealthdrain_2.noun",
		"nocturnabasichealthdrain_3.noun":
		return DeathPresentation{AnimationName: "gen_death_melee_quad"}, true
	default:
		return DeathPresentation{}, false
	}
}

func destructorDeathPresentation(
	animationName string, frameCount uint32,
) DeathPresentation {
	return DeathPresentation{
		AnimationName:        animationName,
		AnimationDuration:    time.Duration(frameCount) * time.Second / 30,
		PresentationDuration: time.Duration(frameCount/30+1) * time.Second,
	}
}
