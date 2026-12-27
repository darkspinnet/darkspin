package gameplay

import zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"

func nativeNPCPoisonKey(plan zonenpc.AttackPlan) campaignNPCPoisonKey {
	key := campaignNPCPoisonKey{targetObjectID: plan.TargetObjectID, modifierName: plan.Profile.ModifierName}
	switch plan.Profile.ModifierName {
	case "Poison", "RuptionBurn", "PoisonNovaModifier", "OnFire", "TurtlePoison":
		// Build-103 modifiers620/809 inherit CasterUnique from DOT149 and
		// never replace that activation type, as with OnFire926 and Turtle647.
		// Distinct initiators own independent handles, snapshots and expiry.
		key.sourceObjectID = plan.SourceObjectID
	}
	// Stacks, Unique and unverified families retain their existing target
	// key. In particular NoctFlyerPoison677 explicitly overrides Stacks.
	return key
}

// These build-103 modifiers carry IsDebuff|IsDoT and own native durations.
// Their shared DoT template 149 keeps the tick interval independent.
func hasNativeNPCPoisonDuration(modifierName string) bool {
	switch modifierName {
	case "RuptionBurn", "NoctFlyerPoison", "OnFire", "CryosBasicFieryBurn", "CryosBossAddFire",
		"ScaldronBasicFirebomb_FirebombDot", "MushroomCryosPoison", "PoisonNovaModifier",
		"Poison", "NomadSpecialFour_Poison", "ShadowCurse", "TurtlePoison",
		"PrimaryPlague", "SecondaryPlague", "VerdanthBossPrimaryPlague", "VerdanthBossSecondaryPlague":
		return true
	default:
		return false
	}
}
