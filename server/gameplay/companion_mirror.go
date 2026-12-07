package gameplay

import (
	"github.com/darkspinnet/darkspin/server/util"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
)

// Summon scripts explicitly link the child to its hero. Other calls that put
// companions into a session, including mission creatures, keep their own stats.
func (e *gameplayPeerSession) mirroredCompanionAttributes(program Programs, noun uint32, health float32) zonecompanion.MirroredAttributes {
	profile := program.NonPlayerDefenses[noun]
	if !profile.AreClassAttributeBasesKnown || profile.ClassAttributeBases[0] <= 0 ||
		!program.CompanionMirrorTuning.IsKnown || e.deployedCreatureIndex >= uint32(len(e.binding.Creatures)) {
		attributes := zonecompanion.MirroredAttributes{MaximumHitPoint: e.petHitPoint(health)}
		if profile.AreClassAttributeBasesKnown {
			attributes.CombatSpeed = profile.ClassAttributeBases[9]
			attributes.NonCombatSpeed = profile.ClassAttributeBases[10]
		}
		return attributes
	}
	owner := e.binding.Creatures[e.deployedCreatureIndex]
	// The roster folds in this passive, but the native mirror reads the
	// owner's base contribution before AddAttributeModifier effects.
	if owner.PassiveAbility == util.HashID("QuantumPositioning") {
		owner.PhysicalDefense /= 2
	}
	ownerHealth := owner.MaximumHitPoint
	if ownerHealth <= 0 {
		ownerHealth = owner.HitPoint
	}
	if ownerHealth <= 0 {
		ownerHealth = e.characterHitPointMaximum(e.deployedCreatureIndex)
	}
	return zonecompanion.ProjectMirroredAttributes(owner, ownerHealth, profile.ClassAttributeBases, program.CompanionMirrorTuning)
}
