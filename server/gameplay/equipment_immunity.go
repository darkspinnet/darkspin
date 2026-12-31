package gameplay

import (
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/zone"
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
	equipmentPoisonDiseaseImmunity  = 80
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
func (e campaignNPCActionRuntime) equipmentModifierBlockLocked(
	session *gameplayPeerSession, target zone.NPCTarget, modifierName string,
) (isBlocked, isImmune bool) {
	var attribute int
	switch modifierName {
	case "StalkerShock", "CryosBossShock", "CitadelSpecialTwo_StunModifier", "CitadelMinionSuicideStun":
		attribute = equipmentStunImmunity
	case "SleepModifier":
		attribute = equipmentSleepImmunity
	case "CitadelSpecificTwo_TauntModifier":
		attribute = equipmentTauntImmunity
	case "AcFreeze", "EntangleModifier", "VerdanthBasicRootmobModifier":
		attribute = equipmentRootImmunity
	case "Chilled", "SlowNovaModifier", "CitadelSpecialTwo_Snare", "CitadelMinionSuicide_Daze",
		"NomadSnipe_SlowDebuff", "NocturnaSpecialHaunt_Snare":
		attribute = equipmentSlowImmunity
	case "VerdanthMeleeSlow":
		attribute = equipmentSlowImmunity
	case "PullModifier":
		attribute = equipmentPullImmunity
	default:
		return false, false
	}
	if !target.IsHero {
		return false, false
	}
	recipient, recipientKey := e.heroTargetSession(session, target)
	_ = recipientKey // Admission only reads the recipient.
	if recipient.hasChainEquipmentImmunity(attribute) {
		return true, true
	}
	return modifierName != "VerdanthMeleeSlow" && (attribute == equipmentRootImmunity || attribute == equipmentSlowImmunity) &&
		recipient.rollsSurefooted(session.zone.NPCRandom()), false
}

func (e *gameplayPeerSession) isForcedMovementBlocked(profile zonenpc.ActionProfile, at time.Time) bool {
	if e.binding.Mode != game.ModeChain {
		return false
	}
	// Build 103 Overdrive grants both displacement immunities.
	isOverdrive := e.isOverdriveActiveAt(at)
	if profile.ModifierName == "PullModifier" || profile.AbilityName == "ZelemSpecialTwo_Pull" {
		return isOverdrive || e.deployedEquipmentAttribute(equipmentPullImmunity) > 0
	}
	switch profile.AbilityName {
	case "ZelemBossPush", "ZelemSpecialTwo_Push", "ZelemChargeupDischargeAttack", "NomadShielderBash",
		"CryosBossMelee", "CitadelBossLaunch", "GroundSlam", "NomadSpecialOneChargeChargingAttack",
		"GravityOrbExplode", "ScaldronBoss_ShadowCharge":
		return isOverdrive || e.deployedEquipmentAttribute(equipmentKnockbackImmunity) > 0
	}
	return false
}

func equipmentDamageOverTimeImmunity(modifierName string) int {
	switch modifierName {
	case "RuptionBurn", "CryosBasicFieryBurn", "CryosBossAddFire", "OnFire", "ScaldronBasicFirebomb_FirebombDot":
		return equipmentBurnImmunity
	case "ShadowCurse":
		// Build-103 chunk 649 sets IsCurse on the shared DoT admission.
		return equipmentCurseImmunity
	case "Poison", "MushroomCryosPoison", "PoisonNovaModifier", "NomadSpecialFour_Poison":
		return equipmentPoisonDiseaseImmunity
	case "PrimaryPlague", "SecondaryPlague", "VerdanthBossPrimaryPlague", "VerdanthBossSecondaryPlague":
		// Build-103 chunks 508, 846, 485 and 148 delegate IsDisease admission to DoT template 149.
		return equipmentPoisonDiseaseImmunity
	default:
		return 0
	}
}
