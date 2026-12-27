package game

const abilityDescriptorBasic uint32 = 1 << 0
const abilityDescriptorRange uint32 = 1 << 1
const abilityDescriptorArea uint32 = 1 << 3

// AbilityAdmissionRange applies the separate build 103 area multiplier at 0x9de7d7.
func (e GameplayCreature) AbilityAdmissionRange(baseRange float32, descriptorMask uint32, isDescriptorFound bool) float32 {
	distance := AbilityAdmissionRange(baseRange, e.RangeIncrease, descriptorMask, isDescriptorFound)
	if isDescriptorFound && descriptorMask&abilityDescriptorArea != 0 {
		distance *= 1 + e.PartAttribute[62]
	}
	return distance
}

// AbilityAdmissionRange reproduces the RangeIncrease branch in build-103
// sub_9DE710. Basic descriptors never receive the item modifier.
func AbilityAdmissionRange(
	baseRange float32, rangeIncrease float32, descriptorMask uint32,
	isDescriptorFound bool,
) float32 {
	if baseRange <= 0 || rangeIncrease <= 0 || !isDescriptorFound ||
		descriptorMask&abilityDescriptorRange == 0 ||
		descriptorMask&abilityDescriptorBasic != 0 {
		return baseRange
	}
	return baseRange * (1 + rangeIncrease)
}
