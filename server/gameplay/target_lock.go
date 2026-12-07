package gameplay

import (
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/util"
)

func (e gameplayPeerSession) missileTargetingStacks(creatureIndex uint32, now time.Time) uint32 {
	if now.IsZero() || creatureIndex >= uint32(len(e.passiveStationarySince)) ||
		creatureIndex >= uint32(len(e.binding.Creatures)) ||
		e.binding.Creatures[creatureIndex].PassiveAbility != util.HashID("MissileTempestPassive") {
		return 0
	}
	stationarySince := e.passiveStationarySince[creatureIndex]
	if stationarySince.IsZero() || now.Before(stationarySince) {
		return 0
	}
	return min(missileTargetingMaximumStack, uint32(now.Sub(stationarySince)/time.Second))
}

func (e gameplayPendingRuntime) isHeroPassivePresentationActive(member gameplayPeerSession) bool {
	if !member.stage.IsDungeon() || !member.dungeonSetup.IsCommitted() || member.isRejoinPending ||
		member.isZoneTerminal() || member.deployedObjectID == 0 || member.deployedHitPoint() <= 0 ||
		member.isHeroSelectionPending {
		return false
	}
	if member.binding.Mode == game.ModeArena {
		match := e.registry.arenaMatches[member.binding.GameID]
		return match != nil && match.isCombatActive && member.isArenaCombatActive
	}
	return member.zone != nil
}

func (e gameplayPendingRuntime) collectHeroPassiveCountersLocked(observer gameplayPeerSession, now time.Time, recipients map[passiveAuraRecipient]passiveAuraStatus) {
	if observer.isRejoinPending || !observer.stage.IsDungeon() || !observer.dungeonSetup.IsCommitted() || observer.isZoneTerminal() {
		return
	}
	for _, member := range e.registry.sessions {
		if !samePassivePresentationRealm(member, observer) {
			continue
		}
		if member.binding.UserID == observer.binding.UserID && member.generation == observer.generation {
			member = observer
		}
		if !e.isHeroPassivePresentationActive(member) {
			continue
		}
		stackCount := member.missileTargetingStacks(member.deployedCreatureIndex, now)
		if stackCount > 0 {
			key := passiveAuraRecipient{objectID: member.deployedObjectID, aura: targetLockRecipient}
			recipients[key] = passiveAuraStatus{
				sourceObjectID: member.deployedObjectID, stackCount: stackCount, rank: member.deployedPassiveModifierRank(now),
			}
		}
		if member.hasFireRavagerCounterPresentation() && member.fireRavagerPassive.counterStackCount > 0 {
			key := passiveAuraRecipient{objectID: member.deployedObjectID, aura: fireRavagerCounterRecipient}
			recipients[key] = passiveAuraStatus{
				sourceObjectID: member.deployedObjectID, stackCount: member.fireRavagerPassive.counterStackCount,
				rank: member.fireRavagerPassive.counterRank,
			}
		}
	}
}

func samePassivePresentationRealm(member, observer gameplayPeerSession) bool {
	return member.binding.GameID == observer.binding.GameID && member.binding.Mode == observer.binding.Mode &&
		member.zone == observer.zone
}

func (e *gameplayPeerSession) retireTargetLockGlow() {
	e.targetLockGlow.Retire()
	e.targetLockGlow = nil
}
