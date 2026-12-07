package gameplay

import (
	"github.com/darkspinnet/darkspin/server/zone"
	zonehero "github.com/darkspinnet/darkspin/server/zone/hero"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const (
	aggroIncreaseAttribute = 86
	aggroDecreaseAttribute = 87
)

func (e *gameplaySessionRegistry) targetThreatModifiersLocked(world *zone.Zone, hero zonehero.Actor) (float32, float32) {
	for _, target := range e.sessions {
		if target.zone != world || target.binding.UserID != hero.UserID ||
			target.generation != hero.PeerGeneration || hero.CreatureIndex >= uint32(len(target.binding.Creatures)) {
			continue
		}
		creature := target.binding.Creatures[hero.CreatureIndex]
		return creature.PartAttribute[aggroIncreaseAttribute], creature.PartAttribute[aggroDecreaseAttribute]
	}
	return 0, 0
}

func (e campaignNPCActionRuntime) recordEntangleThreatLocked(world *zone.Zone, sourceObjectID, targetObjectID uint32) {
	req := zonenpc.AddThreatRequest{TargetObjectID: targetObjectID}
	if hero, isFound := world.Hero().SnapshotByObjectID(targetObjectID); isFound {
		req.TargetThreatIncrease, req.TargetThreatDecrease = e.registry.targetThreatModifiersLocked(world, hero)
	}
	err := world.NPCs().CallForEntangleHelp(sourceObjectID, req)
	if err != nil && e.logger != nil {
		e.logger.Printf("Entangle threat source=%d target=%d: %v", sourceObjectID, targetObjectID, err)
	}
}
