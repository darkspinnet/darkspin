package gameplay

import (
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// Native build 103 A018D0 selects the victim rig's critical animation from the
// killing hit's source and type descriptors. The animation owns its installed
// blood/elemental notify; hero science is not an animation-selection input.
func withCriticalDeathAnimation(
	definition zoneNPCDeathDefinition, physics zoneNounPhysics,
	attack sim.AbilityDefinition, isCritical, isKnockback bool,
) zoneNPCDeathDefinition {
	if !isCritical || definition.isDeathAnimationSuppressed || definition.isDeathAnimationAuthored || definition.isFixture {
		return definition
	}
	index, isKnown := criticalDeathIndex(attack)
	if !isKnown {
		return definition
	}
	if isKnockback && physics.CriticalDeathAnimations[index+6] != "" {
		index += 6
	}
	animationName := physics.CriticalDeathAnimations[index]
	if animationName != "" {
		definition.ordinaryDeathAnimation = animationName
	}
	return definition
}

func criticalDeathIndex(attack sim.AbilityDefinition) (int, bool) {
	if !attack.IsDamageSourceFound {
		return 0, false
	}
	if attack.DamageSource == 0 {
		return 0, true
	}
	if attack.DamageSource != 1 || !attack.IsDamageTypeFound || attack.DamageType > 4 {
		return 0, false
	}
	return int(attack.DamageType) + 1, true
}

func criticalDeathAttack(profile zonenpc.ActionProfile) sim.AbilityDefinition {
	return sim.AbilityDefinition{
		DamageType: uint32(profile.DamageType), DamageSource: uint32(profile.DamageSource),
		IsDamageTypeFound: profile.IsDamageProfileKnown, IsDamageSourceFound: profile.IsDamageProfileKnown,
	}
}

func (e *gameplayPeerSession) heroCriticalDeathState(statesByNoun map[uint32][6]uint32, attack sim.AbilityDefinition, isCritical bool) uint32 {
	if !isCritical || e.deployedCreatureIndex >= uint32(len(e.binding.Creatures)) {
		return 0
	}
	index, isKnown := criticalDeathIndex(attack)
	if !isKnown {
		return 0
	}
	nounID := e.binding.Creatures[e.deployedCreatureIndex].Noun
	return statesByNoun[nounID][index]
}

func heroDeathAnimationState(state uint32) uint32 {
	if state == 0 {
		return util.HashID("gen_player_death")
	}
	return state
}
