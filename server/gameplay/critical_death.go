package gameplay

import "github.com/darkspinnet/darkspin/server/sim"

// Native build 103 A018D0 selects the victim rig's critical animation from the
// killing hit's source and type descriptors. The animation owns its installed
// blood/elemental notify; hero science is not an animation-selection input.
func withCriticalDeathAnimation(
	definition zoneNPCDeathDefinition, physics zoneNounPhysics,
	attack sim.AbilityDefinition, isCritical bool,
) zoneNPCDeathDefinition {
	if !isCritical || definition.isDeathAnimationSuppressed || definition.isFixture ||
		!attack.IsDamageSourceFound {
		return definition
	}
	index := 0
	if attack.DamageSource != 0 {
		if attack.DamageSource != 1 || !attack.IsDamageTypeFound || attack.DamageType > 4 {
			return definition
		}
		index = int(attack.DamageType) + 1
	}
	animationName := physics.CriticalDeathAnimations[index]
	if animationName != "" {
		definition.ordinaryDeathAnimation = animationName
	}
	return definition
}
