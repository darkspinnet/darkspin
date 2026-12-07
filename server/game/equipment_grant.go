package game

import "github.com/darkspinnet/darkspin/server/util"

// EquipmentGrant records which unique modifier callbacks the worn parts grant.
type EquipmentGrant uint8

const (
	EquipmentGrantDamageReduction EquipmentGrant = 1 << iota
	EquipmentGrantAttackSpeed
	EquipmentGrantManaShield
	EquipmentGrantShockField
)

func (e EquipmentGrant) Has(grant EquipmentGrant) bool {
	return e&grant != 0
}

func equipmentGrant(name string) EquipmentGrant {
	switch util.HashID(name) {
	case util.HashID("Loot_AbilityDamageReduction"):
		return EquipmentGrantDamageReduction
	case util.HashID("Loot_AbilityASBoost"):
		return EquipmentGrantAttackSpeed
	case util.HashID("Loot_ManaShield"):
		return EquipmentGrantManaShield
	case util.HashID("Loot_ShockField"):
		return EquipmentGrantShockField
	default:
		return 0
	}
}
