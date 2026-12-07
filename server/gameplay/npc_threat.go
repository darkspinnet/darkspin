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

func campaignNPCSplitTarget(world *zone.Zone, source zonenpc.Snapshot) (uint32, bool) {
	for _, threat := range world.NPCs().Threats(source.Plan.ObjectID) {
		target, isFound := world.NPCTargetForNPC(source.Plan.ObjectID, threat.ObjectID)
		if isFound {
			return target.ObjectID, true
		}
	}
	// Retain the current target for split presentation when ordinary
	// acquisition did not create a native threat entry.
	return source.TargetObjectID, false
}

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

func (e campaignNPCActionRuntime) seedDirectorSpawnThreatLocked(world *zone.Zone, objectID uint32) {
	// Hero snapshots are ordered by object ID, which preserves player-slot order.
	targets := make([]zonenpc.AddThreatRequest, 0)
	for _, actor := range world.Hero().Snapshots() {
		for _, member := range e.registry.sessions {
			if member.zone != world || member.binding.UserID != actor.UserID ||
				member.generation != actor.PeerGeneration || member.deployedObjectID != actor.ObjectID ||
				member.isRejoinPending || !member.stage.IsDungeon() ||
				actor.CreatureIndex >= uint32(len(member.binding.Creatures)) {
				continue
			}
			creature := member.binding.Creatures[actor.CreatureIndex]
			targets = append(targets, zonenpc.AddThreatRequest{
				TargetObjectID:       actor.ObjectID,
				TargetThreatIncrease: creature.PartAttribute[aggroIncreaseAttribute],
				TargetThreatDecrease: creature.PartAttribute[aggroDecreaseAttribute],
			})
			break
		}
	}
	err := world.NPCs().SeedDirectorSpawnThreat(objectID, targets)
	if err != nil && e.logger != nil {
		e.logger.Printf("Director spawn threat source=%d: %v", objectID, err)
	}
}
