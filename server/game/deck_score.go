package game

import "math"

func (e *PartCatalog) deckScore(creatures [3]GameplayCreature) uint32 {
	if e == nil || e.tuning == nil {
		return 0
	}
	var total float32
	for _, creature := range creatures {
		points := creature.ItemPoints
		if points <= 0 || math.IsNaN(float64(points)) || math.IsInf(float64(points), 0) {
			points = 300
		}
		total += points
	}
	// Build 103 (0x9cb5c0) normalizes the three accumulated item-point slots
	// before applying the same LootPreferences inverse used by hero scores.
	scale := total * float32(1.0/900.0)
	return uint32(math.Ceil(float64(e.inverseLevelScale(scale))))
}
