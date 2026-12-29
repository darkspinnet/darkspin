package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zonecontent "github.com/darkspinnet/darkspin/server/zone/content"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
)

func (e gameplayPendingRuntime) planAIEnrageLocked(
	member *gameplayPeerSession, command raknet.ActionCommandData, enemy playerAITarget, now time.Time,
) (raknet.ActionCommandData, bool, error) {
	creature := member.binding.Creatures[member.deployedCreatureIndex]
	skill, isFound := e.action.ability.program.HeroAbility(creature.Noun, zonecontent.HeroAbilityRandom)
	if !isFound || skill.AssetName != "CastEnrage" || skill.ID == 0 ||
		!member.abilityCooldownSession().IsReady(zoneability.HeroAbilityCooldown(skill.ID), now) {
		return command, false, nil
	}
	definition := skill.Definition
	cost, err := game.ResolveAbilityManaCost(definition.ManaCost, creature.DamageProfile.PrimaryAttribute,
		definition.ManaCoefficient, member.isOverdriveActiveAt(now))
	if err != nil {
		return command, false, fmt.Errorf("enrageCost: %w", err)
	}
	if member.deployedManaPoint() < cost {
		return command, false, nil
	}
	reach := heroAbilityAdmissionRange(creature, definition)
	var targetID uint32
	var position raknet.Vector3
	var bestScore float32
	for _, ally := range e.registry.sessions {
		if !isPlayerAISession(ally) || ally.zone != member.zone || ally.isZoneTerminal() {
			continue
		}
		if ally.binding.UserID == member.binding.UserID {
			ally = *member
		}
		id := ally.deployedObjectID
		if ally.deployedHitPoint() <= 0 || ally.isOperativeCaged(now) ||
			zonegeometry.Distance(game.Vec3(member.playerPosition), game.Vec3(ally.playerPosition)) > reach ||
			e.hasAIEnrageLocked(member, id, now) {
			continue
		}
		maximum := max(float32(1), ally.characterHitPointMaximum(ally.deployedCreatureIndex))
		score := 1 - ally.deployedHitPoint()/maximum
		if ally.assistTargetObjectID == enemy.objectID && now.Sub(ally.assistTargetAt) < 8*time.Second {
			score += 0.5
		}
		if enemy.aggroTargetID == id {
			score += 0.25
		}
		if targetID == 0 || score > bestScore || score == bestScore && id < targetID {
			targetID, position, bestScore = id, ally.playerPosition, score
		}
	}
	if targetID == 0 {
		return command, false, nil
	}
	delay := playerAICastDelay(definition)
	member.playerAI.enrageTargetID = targetID
	member.playerAI.enragePendingUntil = now.Add(delay)
	member.playerAI.nextDecisionAt = now.Add(delay)
	member.playerAI.nextAttackAt = now.Add(delay)
	member.playerAI.nextAbilityAt = now.Add(playerAIAbilityIntervalFor(*member))
	command.Common.Type = raknet.ActionUseCharacterAbility
	command.Ability = &raknet.ActionAbilityData{Index: 3, Rank: 1, TargetID: targetID,
		CursorPosition: position, TargetPosition: position}
	return command, true, nil
}

func (e gameplayPendingRuntime) hasAIEnrageLocked(member *gameplayPeerSession, targetID uint32, now time.Time) bool {
	for _, caster := range e.registry.sessions {
		if caster.zone != member.zone {
			continue
		}
		if caster.enrageRuns[targetID].run != nil ||
			caster.playerAI.enrageTargetID == targetID && now.Before(caster.playerAI.enragePendingUntil) {
			return true
		}
	}
	return false
}
