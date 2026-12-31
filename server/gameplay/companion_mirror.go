package gameplay

import (
	"github.com/darkspinnet/darkspin/server/util"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
)

// Summon scripts explicitly link the child to its hero. Other calls that put
// companions into a session, including mission creatures, keep their own stats.
func (e *gameplayPeerSession) mirroredCompanionAttributes(program *Programs, noun uint32, health float32) zonecompanion.MirroredAttributes {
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
	// Build 103's mirrored owner lookup skips the final modifier pass at
	// 0x9e2a75. Derived contributions from modified core attributes remain.
	attributes := e.crystalInventory.Attributes()
	owner.Strength -= attributes[0]
	owner.Dexterity -= attributes[1]
	owner.Mind -= attributes[2]
	owner.CriticalRating -= attributes[10]
	owner.EnergyDefense -= attributes[9]
	owner.PartAttribute[48] -= attributes[48]
	if owner.PassiveAbility == util.HashID("QuantumPositioning") {
		owner.PhysicalDefense /= 2
	}
	owner.PhysicalDefense -= attributes[7]
	ownerHealth := owner.MaximumHitPoint
	if ownerHealth <= 0 {
		ownerHealth = owner.HitPoint
	}
	if ownerHealth <= 0 {
		ownerHealth = e.characterHitPointMaximum(e.deployedCreatureIndex)
	}
	if e.scenarioHitPointMaximums[e.deployedCreatureIndex] <= 0 {
		ownerHealth -= attributes[4]
	}
	return zonecompanion.ProjectMirroredAttributes(owner, ownerHealth, profile.ClassAttributeBases, program.CompanionMirrorTuning)
}
