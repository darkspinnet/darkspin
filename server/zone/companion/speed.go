package companion

func (e Actor) CombatSpeed(fallback float32) float32 {
	if isFinitePositive(e.MirroredAttributes.CombatSpeed) {
		return e.MirroredAttributes.CombatSpeed
	}
	if isFinitePositive(e.MovementSpeed) {
		return e.MovementSpeed
	}
	return fallback
}

func (e Actor) NonCombatSpeed(fallback float32) float32 {
	if isFinitePositive(e.MirroredAttributes.NonCombatSpeed) {
		return e.MirroredAttributes.NonCombatSpeed
	}
	if isFinitePositive(e.MovementSpeed) {
		return e.MovementSpeed
	}
	return fallback
}
