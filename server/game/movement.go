package game

// MovementSpeeds returns the build-103 class base speeds plus the equipment
// contribution to NonCombatSpeed and CombatSpeed. All playable ClassAttributes
// records use one of these three pairs.
func (e GameplayCreature) MovementSpeeds() (float32, float32) {
	nonCombatSpeed, combatSpeed := float32(8.25), float32(7.5)
	switch e.ClassType {
	case "ravager":
		nonCombatSpeed, combatSpeed = 8.5, 8.5
	case "tempest":
		nonCombatSpeed, combatSpeed = 8, 6.5
	}
	return nonCombatSpeed + e.PartAttribute[11], combatSpeed + e.PartAttribute[12]
}
