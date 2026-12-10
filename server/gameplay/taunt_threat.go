package gameplay

import (
	"log"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

type heroTauntThreat struct {
	sourceObjectID uint32
	modifierID     uint32
	aggro          float32
}

// Chunks 103, 110, 139, 338 and 819 call the taunt template (454).
func heroTauntAggro(modifierID uint32) float32 {
	switch modifierID {
	case util.HashID("Modifier_TCShieldedSentinelActive_Taunt"):
		return 1000
	case util.HashID("TauntModifier"), util.HashID("ChargedFistTaunt"), util.HashID("RoarTaunt"), util.HashID("BeastPetRoarTaunt"):
		return 100
	default:
		return 0
	}
}

func (e *gameplaySessionRegistry) commitHeroTauntThreatLocked(member *gameplayPeerSession, run *heroTauntRun, modifierID uint32) {
	run.retireThreat(member, 0)
	aggro := heroTauntAggro(modifierID)
	if aggro == 0 {
		return
	}
	// Unique taunts deactivate the previous matching GUID on the recipient
	// before activating the new source, even when the same hero reapplies it.
	for _, other := range e.sessions {
		other.retireMatchingTauntThreat(member.zone, run.targetObjectID, modifierID)
	}
	run.threatMutex.Lock()
	defer run.threatMutex.Unlock()
	if member.applyTauntThreat(run.targetObjectID, run.sourceObjectID, aggro) {
		run.threat = heroTauntThreat{sourceObjectID: run.sourceObjectID, modifierID: modifierID, aggro: aggro}
	}
}

func (e *gameplayPeerSession) retireMatchingTauntThreat(world *zone.Zone, targetObjectID uint32, modifierID uint32) {
	if e.zone != world || e.isZoneTerminal() {
		return
	}
	run := e.heroTaunts[targetObjectID]
	if run != nil {
		run.retireThreat(e, modifierID)
	}
}

func (e *heroTauntRun) retireThreat(member *gameplayPeerSession, modifierID uint32) {
	e.threatMutex.Lock()
	defer e.threatMutex.Unlock()
	if e.threat.aggro == 0 || modifierID != 0 && e.threat.modifierID != modifierID {
		return
	}
	threat := e.threat
	e.threat = heroTauntThreat{}
	threat.retire(member, e.targetObjectID)
}

func (e heroTauntThreat) retire(member *gameplayPeerSession, targetObjectID uint32) {
	// Run the authored negative bonus through AddThreat's native clamp.
	member.applyTauntThreat(targetObjectID, e.sourceObjectID, -e.aggro)
}

func (e heroChargeSchedule) commitRoarTauntThreatLocked(member *gameplayPeerSession, npc zonenpc.Snapshot, instanceID uint32, at time.Time) {
	modifierID := e.definition.RootModifierID
	if modifierID != util.HashID("RoarTaunt") || !npc.IsPublished || npc.IsBirthPending ||
		npc.HitPoint <= 0 || npc.IsIntangibleAt(at) ||
		!zonegeometry.ContainsSphereStrict(npc.Plan.Position, game.Vec3(e.destination), e.definition.Radius+npc.Plan.SpatialRadius()) {
		return
	}
	if member.binding.Mode == game.ModeChain && npc.ControlImmunity(at).Taunt > 0 {
		e.runtime.registry.queueControlImmunityLocked(member, e.sourceObjectID, npc.Plan.ObjectID)
		return
	}
	registry := e.runtime.registry
	targetObjectID := npc.Plan.ObjectID
	for run := range registry.chargeRuns {
		if run.zone == member.zone && run.assetName == "BioRandom2" {
			registry.retireRoarThreatOnTargetLocked(run, targetObjectID)
		}
	}
	e.run.mutex.Lock()
	defer e.run.mutex.Unlock()
	for index := range e.run.modifiers {
		modifier := &e.run.modifiers[index]
		if modifier.instanceID != instanceID || !modifier.isPublished || modifier.cancel == nil {
			continue
		}
		aggro := heroTauntAggro(modifierID)
		if member.applyTauntThreat(targetObjectID, e.sourceObjectID, aggro) {
			modifier.tauntThreat = heroTauntThreat{sourceObjectID: e.sourceObjectID, modifierID: modifierID, aggro: aggro}
		}
		return
	}
}

func (e *gameplaySessionRegistry) retireRoarThreatOnTargetLocked(run *heroChargeRun, targetObjectID uint32) {
	run.mutex.Lock()
	defer run.mutex.Unlock()
	for index := range run.modifiers {
		modifier := &run.modifiers[index]
		if modifier.targetObjectID == targetObjectID {
			e.retireChargeTauntThreatLocked(run, modifier)
		}
	}
}

func (e *gameplaySessionRegistry) retireChargeTauntThreatLocked(run *heroChargeRun, modifier *heroChargeModifier) {
	if modifier.tauntThreat.aggro == 0 {
		return
	}
	threat := modifier.tauntThreat
	modifier.tauntThreat = heroTauntThreat{}
	for _, member := range e.sessions {
		if member.zone == run.zone && member.binding.UserID == run.userID && member.generation == run.generation {
			threat.retire(&member, modifier.targetObjectID)
			return
		}
	}
}

func (e *gameplayPeerSession) applyTauntThreat(targetObjectID uint32, sourceObjectID uint32, amount float32) bool {
	if e.zone == nil || e.zone.NPCs() == nil {
		return false
	}
	if _, isTargetFound := e.zone.NPCs().LiveNPC(targetObjectID); !isTargetFound {
		return false
	}
	req := zonenpc.AddThreatRequest{
		ObjectID: targetObjectID, TargetObjectID: sourceObjectID, Amount: amount, ReasonFlags: 1,
	}
	hero, isHeroFound := e.zone.Hero().SnapshotByObjectID(sourceObjectID)
	if isHeroFound && hero.UserID == e.binding.UserID && hero.PeerGeneration == e.generation &&
		hero.CreatureIndex < uint32(len(e.binding.Creatures)) {
		creature := e.binding.Creatures[hero.CreatureIndex]
		req.TargetThreatIncrease = creature.PartAttribute[aggroIncreaseAttribute]
		req.TargetThreatDecrease = creature.PartAttribute[aggroDecreaseAttribute]
	} else {
		companion, isCompanionFound := e.zone.Companion().Snapshot(sourceObjectID)
		if !isCompanionFound || companion.UserID != e.binding.UserID || companion.PeerGeneration != e.generation {
			return false
		}
	}
	_, isAdded, err := e.zone.NPCs().AddThreat(req)
	if err != nil {
		log.Printf("Taunt threat failed actor=%d initiator=%d: %v", targetObjectID, sourceObjectID, err)
		return false
	}
	return isAdded
}
