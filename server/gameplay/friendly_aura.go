package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/util"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
	companionraknet "github.com/darkspinnet/darkspin/server/zone/companion/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

func (e gameplayPendingRuntime) friendlyAuraRecipientsLocked(observer gameplayPeerSession, now time.Time, recipients map[passiveAuraRecipient]passiveAuraStatus) (map[uint32][]byte, error) {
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
	companionSession := e.friendlyAuraCompanionSessionLocked(observer)
	companions := companionSession.Snapshots()
	for _, source := range members {
		if source.deployedHitPoint() <= 0 || source.deployedCreatureIndex >= uint32(len(source.binding.Creatures)) {
			continue
		}
		creature := source.projectPassiveCreature(source.deployedCreatureIndex, now)
		rank := source.deployedPassiveModifierRank(now)
		hasteRank, hasteRadius := timeRavagerAura(source, creature, now)
		addFriendlyAuraContacts(source, timeRavagerHasteRecipient, hasteRank, hasteRadius, now, members, companions, recipients)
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
	speedPackets := make(map[uint32][]byte)
	for _, actor := range companions {
		if !isTimeRavagerCompanion(actor) {
			continue
		}
		key := passiveAuraRecipient{objectID: actor.ObjectID, aura: timeRavagerHasteRecipient}
		bonus := timeRavagerMovementBonus(recipients[key])
		previousBonus := timeRavagerMovementBonus(observer.passiveAuraRecipients[key])
		updated, isFound := companionSession.SetAuraSpeedBonus(actor.ObjectID, now, bonus)
		if !isFound || now.Before(updated.SpawnMovementEndsAt) || bonus == previousBonus {
			continue
		}
		packet, err := companionraknet.MovementSpeed(updated)
		if err != nil {
			return nil, fmt.Errorf("companionHasteSpeed: %w", err)
		}
		speedPackets[actor.ObjectID] = packet
	}
	return speedPackets, nil
}

func isTimeRavagerCompanion(actor zonecompanion.Actor) bool {
	// Build 103 gives SpritePet the same Creature noun type as combat pets.
	return actor.IsCombatant || actor.Noun == util.HashID("SpritePet.Noun")
}

func timeRavagerAura(source gameplayPeerSession, creature game.GameplayCreature, now time.Time) (uint32, float32) {
	passiveID := util.HashID("TimeRavagerPassiveModifier")
	if creature.PassiveAbility == passiveID {
		return source.deployedPassiveModifierRank(now), creature.PassiveAuraRadius
	}
	if source.hasSoulLinkPassive(passiveID, now) {
		return 1, soulLinkTimeRavagerRadius
	}
	return 0, 0
}

// The triggering attack snapshots the companion's aura bonus. The child is
// Unique in build 103, so multiple providers confer one attack-speed bonus.
func (e *gameplaySessionRegistry) reserveCompanionAttackWithAuraLocked(owner gameplayPeerSession,
	companions *zonecompanion.Session, objectID uint32, targets []zonenpc.Snapshot,
	attackRange float32, now time.Time, cooldown time.Duration,
) (zonecompanion.Attack, bool, error) {
	attackSpeed := float32(0)
	actor, isFound := companions.RefreshMovement(objectID, now)
	if isFound && actor.HitPoint > 0 && isPartyCompanionOwner(actor, owner) &&
		isActivePartyRecipient(owner, owner) {
		attackSpeed = e.timeRavagerCompanionAttackSpeedLocked(owner, actor, now)
	}
	plan, isReserved, err := companions.ReserveActorAttackWithHaste(objectID, targets, attackRange, now, cooldown, attackSpeed)
	if err != nil {
		return zonecompanion.Attack{}, false, fmt.Errorf("companionAuraAttack: %w", err)
	}
	return plan, isReserved, nil
}

func (e *gameplaySessionRegistry) timeRavagerCompanionAttackSpeedLocked(owner gameplayPeerSession,
	actor zonecompanion.Actor, now time.Time,
) float32 {
	for _, source := range e.sessions {
		if !isActivePartyRecipient(source, owner) || source.deployedHitPoint() <= 0 ||
			source.deployedCreatureIndex >= uint32(len(source.binding.Creatures)) {
			continue
		}
		creature := source.projectPassiveCreature(source.deployedCreatureIndex, now)
		rank, radius := timeRavagerAura(source, creature, now)
		if rank > 0 && radius > 0 && actor.Position.Sub(game.Vec3(source.playerPosition)).Length() <= radius {
			return timeRavagerAttackSpeedBonus
		}
	}
	return 0
}

func (e gameplayPendingRuntime) friendlyAuraCompanionSessionLocked(observer gameplayPeerSession) *zonecompanion.Session {
	if observer.binding.Mode == game.ModeArena {
		match := e.registry.arenaMatches[observer.binding.GameID]
		if match != nil && match.abilityWorld != nil {
			return match.abilityWorld.companion
		}
		return nil
	}
	return observer.zone.Companion()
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
				aura == timeRavagerHasteRecipient && !isTimeRavagerCompanion(actor) ||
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
