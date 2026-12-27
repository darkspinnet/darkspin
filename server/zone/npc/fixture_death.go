package npc

import "strings"

const NightmareVineNounName = "DEST_nocturna_herotree_yellow_1.Noun"

func IsContagionPustule(nounName string) bool {
	switch strings.ToLower(nounName) {
	case "dest_prefab_scaldron_plant_large_1.noun", "dest_prefab_scaldron_plant_large_1b.noun":
		return true
	default:
		return false
	}
}

func IsFactoryLight(nounName string) bool {
	return strings.EqualFold(nounName, "DEST_prefab_citadel_factorylight.Noun")
}

func IsMutationEgg(nounName string) bool {
	return strings.EqualFold(nounName, "DEST_mutationagent.Noun")
}

func IsPlasmaticSeed(nounName string) bool {
	return strings.EqualFold(nounName, "DEST_nocturna_plant_expl.Noun")
}

// The installed seed AI requests build-103 NocturnaEggDeath (chunk 906).
func PlasmaticSeedDeathProfile() ActionProfile {
	profile := MutationEggDeathProfile()
	profile.MinimumDamage = 5
	return profile
}

// Build 103 chunk906 is distinct from the Horde MutationAgent callback393.
func MutationEggDeathProfile() ActionProfile {
	return ActionProfile{Family: ActionRetainedArea, AbilityName: "NocturnaEggDeath",
		Radius: 5, MinimumDamage: 15, MaximumDamage: 15,
		DamageType: 3, DamageSource: 1, DescriptorMask: 1<<3 | 1<<7,
		IsDamageProfileKnown: true}
}

func (e *Session) FinishMutationEggDeath(source Snapshot) bool {
	if e == nil || (!IsMutationEgg(source.Plan.NounName) && !IsPoisonEgg(source.Plan.NounName) && !IsPlasmaticSeed(source.Plan.NounName)) {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	current, isFound := e.npcs[source.Plan.ObjectID]
	if !isFound || !current.IsDefeated || current.HitPoint > 0 ||
		current.Mutation.Generation != source.Mutation.Generation || current.Plan.NounName != source.Plan.NounName {
		return false
	}
	current.IsPublished = false
	e.npcs[source.Plan.ObjectID] = current
	return true
}
