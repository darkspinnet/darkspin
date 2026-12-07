package gameplay

import (
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/util"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
)

func (e gameplayPendingRuntime) friendlyAuraRecipientsLocked(observer gameplayPeerSession, now time.Time, recipients map[passiveAuraRecipient]passiveAuraStatus) {
	members := make([]gameplayPeerSession, 0)
	for _, member := range e.registry.sessions {
		if member.binding.UserID == observer.binding.UserID && member.generation == observer.generation {
			member = observer
		}
		if member.binding.GameID == observer.binding.GameID && member.binding.Mode == observer.binding.Mode &&
			member.zone == observer.zone && isActivePartyRecipient(member, member) {
			members = append(members, member)
		}
	}
	companions := e.friendlyAuraCompanionsLocked(observer)
	for _, source := range members {
		if source.deployedHitPoint() <= 0 || source.deployedCreatureIndex >= uint32(len(source.binding.Creatures)) {
			continue
		}
		creature := source.projectPassiveCreature(source.deployedCreatureIndex, now)
		rank := source.deployedPassiveModifierRank(now)
		if creature.PassiveAbility == util.HashID("TimeRavagerPassiveModifier") {
			addFriendlyAuraContacts(source, timeRavagerHasteRecipient, rank, creature.PassiveAuraRadius, now, members, companions, recipients)
		} else if source.hasSoulLinkPassive(util.HashID("TimeRavagerPassiveModifier"), now) {
			addFriendlyAuraContacts(source, timeRavagerHasteRecipient, 1, soulLinkTimeRavagerRadius, now, members, companions, recipients)
		}
		if creature.PassiveAbility == util.HashID("GravityTempestPassive") {
			addFriendlyAuraContacts(source, gravityTempestSpeedRecipient, rank, creature.PassiveAuraRadius, now, members, companions, recipients)
		} else if source.hasSoulLinkPassive(util.HashID("GravityTempestPassive"), now) {
			addFriendlyAuraContacts(source, gravityTempestSpeedRecipient, 0, soulLinkGravityRadius, now, members, companions, recipients)
		}
		if creature.PassiveAbility == util.HashID("RampantGrowth") {
			addFriendlyAuraContacts(source, rampantGrowthRecipient, rank, creature.PassiveAuraRadius, now, members, companions, recipients)
		} else if source.hasSoulLinkPassive(util.HashID("RampantGrowth"), now) {
			addFriendlyAuraContacts(source, rampantGrowthRecipient, 1, soulLinkRampantGrowthRadius, now, members, companions, recipients)
		}
	}
}

func (e gameplayPendingRuntime) friendlyAuraCompanionsLocked(observer gameplayPeerSession) []zonecompanion.Actor {
	if observer.binding.Mode == game.ModeArena {
		match := e.registry.arenaMatches[observer.binding.GameID]
		if match != nil && match.abilityWorld != nil {
			return match.abilityWorld.companion.Snapshots()
		}
		return nil
	}
	return observer.zone.Companion().Snapshots()
}

func addFriendlyAuraContacts(source gameplayPeerSession, aura uint8, rank uint32, radius float32, now time.Time, members []gameplayPeerSession, companions []zonecompanion.Actor, recipients map[passiveAuraRecipient]passiveAuraStatus) {
	if radius <= 0 {
		return
	}
	sourcePosition := game.Vec3(source.playerPosition)
	status := passiveAuraStatus{sourceObjectID: source.deployedObjectID, rank: rank}
	isFriendlyTargetRequired := aura == gravityTempestSpeedRecipient || aura == rampantGrowthRecipient
	for _, member := range members {
		if !isPassiveAuraRecipient(member, source) {
			continue
		}
		if member.deployedHitPoint() > 0 &&
			(!isFriendlyTargetRequired || member.deployedObjectID != source.deployedObjectID && !member.isHeroIntangible(now)) &&
			game.Vec3(member.playerPosition).Sub(sourcePosition).Length() <= radius {
			recordFriendlyAuraRecipient(recipients, member.deployedObjectID, aura, status)
		}
		for _, actor := range companions {
			if !isPartyCompanionOwner(actor, member) || actor.HitPoint <= 0 ||
				isFriendlyTargetRequired && (!actor.IsCombatant || actor.IsIntangible) ||
				actor.PositionAt(now).Sub(sourcePosition).Length() > radius {
				continue
			}
			recordFriendlyAuraRecipient(recipients, actor.ObjectID, aura, status)
		}
	}
}

func recordFriendlyAuraRecipient(recipients map[passiveAuraRecipient]passiveAuraStatus, objectID uint32, aura uint8, status passiveAuraStatus) {
	key := passiveAuraRecipient{objectID: objectID, aura: aura}
	previous := recipients[key]
	if previous.sourceObjectID == 0 || status.rank > previous.rank ||
		(status.rank == previous.rank && status.sourceObjectID < previous.sourceObjectID) {
		recipients[key] = status
	}
}
