package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/util"
)

func (e *gameplayPeerSession) observeTargetLockArrival(now time.Time) error {
	index := e.deployedCreatureIndex
	if index >= uint32(len(e.passiveStationarySince)) || e.playerMotion == nil ||
		!e.passiveStationarySince[index].IsZero() || !e.hasActivePassive(util.HashID("MissileTempestPassive"), now) {
		return nil
	}
	// Build 103 chunk 890 observes stillness even when click movement sends no stop.
	movement, err := e.playerMotion.SampleMovement(now)
	if err != nil {
		return fmt.Errorf("sampleMotion: %w", err)
	}
	if !movement.IsMoving {
		e.passiveStationarySince[index] = now
	}
	return nil
}

func (e gameplayPeerSession) missileTargetingStacks(creatureIndex uint32, now time.Time) uint32 {
	if now.IsZero() || creatureIndex >= uint32(len(e.passiveStationarySince)) ||
		creatureIndex >= uint32(len(e.binding.Creatures)) {
		return 0
	}
	stationarySince := e.passiveStationarySince[creatureIndex]
	if stationarySince.IsZero() || now.Before(stationarySince) {
		return 0
	}
	passiveID := util.HashID("MissileTempestPassive")
	if e.binding.Creatures[creatureIndex].PassiveAbility != passiveID {
		if creatureIndex != e.deployedCreatureIndex || !e.hasBorrowedPassive(passiveID, now) {
			return 0
		}
		// The borrowed passive creates fresh thread state at grant and after Overdrive.
		grantAt := e.overdriveStartsAt
		if link := e.activeSoulLink(now); link != nil {
			grantAt = link.expiresAt.Add(-link.duration)
			if e.overdriveObjectID == e.deployedObjectID && !now.Before(e.overdriveExpiresAt) && e.overdriveExpiresAt.After(grantAt) {
				grantAt = e.overdriveExpiresAt
			}
		}
		if grantAt.After(stationarySince) {
			stationarySince = grantAt
		}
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
			rank := uint32(1)
			if member.binding.Creatures[member.deployedCreatureIndex].PassiveAbility == util.HashID("MissileTempestPassive") {
				rank = member.deployedPassiveModifierRank(now)
			}
			key := passiveAuraRecipient{objectID: member.deployedObjectID, aura: targetLockRecipient}
			recipients[key] = passiveAuraStatus{
				sourceObjectID: member.deployedObjectID, stackCount: stackCount, rank: rank,
			}
		}
		if member.isFireRavagerCounterActive(now) && member.fireRavagerPassive.counterStackCount > 0 {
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
