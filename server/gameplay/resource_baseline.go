package gameplay

import (
	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	heroraknet "github.com/darkspinnet/darkspin/server/zone/hero/raknet103"
)

// Build 103 preserves the resource fraction when an attribute changes its maximum.
func rescaledResource(current, oldMaximum, newMaximum float32) float32 {
	if oldMaximum > 0 && oldMaximum != newMaximum {
		current = (current / oldMaximum) * newMaximum
	}
	return max(0, min(current, newMaximum))
}

func campaignHeroResourceStateMessages(
	objectID uint32, creature game.GameplayCreature,
) []raknet.ApplicationMessage {
	hitPoint := creature.HitPoint
	maximumHitPoint := creature.MaximumHitPoint
	if maximumHitPoint <= 0 {
		maximumHitPoint = hitPoint
		if maximumHitPoint <= 0 {
			maximumHitPoint = campaignHeroResourceFallback
			hitPoint = maximumHitPoint
		}
	}
	powerPoint := creature.PowerPoint
	maximumPowerPoint := creature.MaximumPowerPoint
	if maximumPowerPoint <= 0 {
		maximumPowerPoint = powerPoint
		if maximumPowerPoint <= 0 {
			maximumPowerPoint = campaignHeroResourceFallback
			powerPoint = maximumPowerPoint
		}
	}
	return []raknet.ApplicationMessage{
		raknet.CombatantDataUpdateMessage{ObjectID: objectID, HitPoints: hitPoint, ManaPoints: powerPoint},
		heroraknet.AttributeSnapshot(objectID, creature, maximumHitPoint, maximumPowerPoint),
	}
}
