package gameplay

import (
	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const (
	equipmentDebuffDurationIncrease = 53
	equipmentKnockbackImmunity      = 61
	equipmentSurefootedChance       = 72
	equipmentStunImmunity           = 73
	equipmentSleepImmunity          = 75
	equipmentTauntImmunity          = 76
	equipmentFearImmunity           = 77
	equipmentCurseImmunity          = 79
	equipmentBurnImmunity           = 81
	equipmentRootImmunity           = 82
	equipmentSlowImmunity           = 83
	equipmentPullImmunity           = 84
	equipmentDeployBonusTime        = 101
)

func (e *gameplayPeerSession) deployedEquipmentAttribute(attribute int) float32 {
	if e == nil || e.deployedObjectID == 0 || e.deployedCreatureIndex >= uint32(len(e.binding.Creatures)) {
		return 0
	}
	return e.binding.Creatures[e.deployedCreatureIndex].PartAttribute[attribute]
}

// The build-103 Lua modifier checks use IsChainGame for specific immunities.
func (e *gameplayPeerSession) hasChainEquipmentImmunity(attribute int) bool {
	return e != nil && e.binding.Mode == game.ModeChain && e.deployedEquipmentAttribute(attribute) > 0
}

// Build 103 tests Surefooted for the root and slow modifier descriptors before
// activation, independently of the mode-specific Lua immunity checks.
func (e *gameplayPeerSession) rollsSurefooted(random *sim.SimulatorRandom) bool {
	chance := e.deployedEquipmentAttribute(equipmentSurefootedChance)
	return chance > 0 && random != nil && random.Float64() < float64(chance)
}

// The caller holds registry.mutex while resolving the recipient of the effect.
func (e campaignNPCActionRuntime) isEquipmentModifierBlockedLocked(
	session *gameplayPeerSession, targetObjectID uint32, modifierName string,
) bool {
	var attribute int
	switch modifierName {
	case "StalkerShock", "CryosBossShock", "CitadelSpecialTwo_StunModifier":
		attribute = equipmentStunImmunity
	case "SleepModifier":
		attribute = equipmentSleepImmunity
	case "CitadelSpecificTwo_TauntModifier":
		attribute = equipmentTauntImmunity
	case "AcFreeze", "EntangleModifier", "VerdanthBasicRootmobModifier":
		attribute = equipmentRootImmunity
	case "Chilled", "SlowNovaModifier", "CitadelSpecialTwo_Snare":
		attribute = equipmentSlowImmunity
	case "VerdanthMeleeSlow":
		attribute = equipmentSlowImmunity
	case "PullModifier":
		attribute = equipmentPullImmunity
	default:
		return false
	}
	target, isFound := session.campaignNPCTarget(session.generation, targetObjectID)
	if !isFound || !target.IsHero {
		return false
	}
	recipient, recipientKey := e.heroTargetSession(session, target)
	_ = recipientKey // Admission only reads the recipient.
	if recipient.hasChainEquipmentImmunity(attribute) {
		return true
	}
	return modifierName != "VerdanthMeleeSlow" && (attribute == equipmentRootImmunity || attribute == equipmentSlowImmunity) &&
		recipient.rollsSurefooted(session.zone.NPCRandom())
}

func (e *gameplayPeerSession) isEquipmentForcedMovementBlocked(profile zonenpc.ActionProfile) bool {
	if profile.ModifierName == "PullModifier" || profile.AbilityName == "ZelemSpecialTwo_Pull" {
		return e.hasChainEquipmentImmunity(equipmentPullImmunity)
	}
	switch profile.AbilityName {
	case "ZelemSpecialTwo_Push", "ZelemChargeupDischargeAttack", "NomadShielderBash", "CryosBossMelee", "CitadelBossLaunch":
		return e.hasChainEquipmentImmunity(equipmentKnockbackImmunity)
	}
	return false
}

func equipmentDamageOverTimeImmunity(modifierName string) int {
	switch modifierName {
	case "RuptionBurn", "CryosBasicFieryBurn", "CryosBossAddFire", "OnFire":
		return equipmentBurnImmunity
	case "ShadowCurse":
		// Build-103 chunk 649 sets IsCurse on the shared DoT admission.
		return equipmentCurseImmunity
	default:
		return 0
	}
}
