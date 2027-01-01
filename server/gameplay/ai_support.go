package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zonecontent "github.com/darkspinnet/darkspin/server/zone/content"
	zoneeffect "github.com/darkspinnet/darkspin/server/zone/effect"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
)

type playerAISkill struct {
	index      uint32
	id         uint32
	creature   game.GameplayCreature
	definition sim.AbilityDefinition
}

func (e gameplayPendingRuntime) playerAISkills(member gameplayPeerSession) []playerAISkill {
	creature := member.binding.Creatures[member.deployedCreatureIndex]
	skills := make([]playerAISkill, 0, 5)
	for _, index := range []uint32{2, 3} {
		definition, id, isActive, isFound := e.action.ability.arenaCharacterAbility(creature, index, 1)
		if isFound && isActive {
			skills = append(skills, playerAISkill{index: index, id: id, creature: creature, definition: definition})
		}
	}
	for index, source := range member.binding.Creatures {
		character, isFound := member.squad.Character(uint32(index))
		if !isFound || !character.IsAvailable || character.HitPoints <= 0 {
			continue
		}
		ability, isFound := e.action.ability.program.HeroAbility(source.Noun, zonecontent.HeroAbilitySpecialOne)
		if isFound && ability.ID != 0 && ability.Definition.Name != "" {
			skills = append(skills, playerAISkill{index: 6 + uint32(index), id: ability.ID,
				creature: source, definition: projectHeroAbilityRank(ability.Definition, 1)})
		}
	}
	return skills
}

func playerAIIsDefense(definition sim.AbilityDefinition) bool {
	return definition.Kind == sim.AbilityKindModifier &&
		(definition.Name == "TechRandom2" || definition.Name == "ShadowRavagerSupport" ||
			definition.Name == "QuantumState" || definition.StatusDamageReduction > 0)
}

func playerAIIsHeal(definition sim.AbilityDefinition) bool {
	return definition.Kind == sim.AbilityKindHealingTicks || definition.Kind == sim.AbilityKindAreaHealing
}

func (e playerAISkill) isHealingSprite() bool {
	return e.index == 3 && e.definition.Kind == sim.AbilityKindSummonBuff &&
		e.definition.Name == "SummonSprite" && e.definition.SpawnNoun == "SpritePet.Noun"
}

func playerAIPowerRatio(member gameplayPeerSession) float32 {
	maximum := member.characterResourceMaximums(member.deployedCreatureIndex).manaPoint
	if maximum <= 0 {
		return 0
	}
	return min(float32(1), member.deployedManaPoint()/maximum)
}

func (e gameplayPendingRuntime) playerAIManaReserve(member gameplayPeerSession, now time.Time, isPriorityTarget, isMight bool) (float32, error) {
	if member.binding.IsServerBot && member.binding.Mode == game.ModeChain {
		maximum := member.characterResourceMaximums(member.deployedCreatureIndex).manaPoint
		spriteReserve := float32(0)
		for _, skill := range e.playerAISkills(member) {
			if isMight && skill.definition.Name == "TreeOfLife" {
				cost, err := game.ResolveAbilityManaCost(skill.definition.ManaCost, skill.creature.DamageProfile.PrimaryAttribute,
					skill.definition.ManaCoefficient, member.isOverdriveActiveAt(now))
				if err != nil {
					return 0, fmt.Errorf("treeReserve: %w", err)
				}
				return cost, nil
			}
			if skill.isHealingSprite() && len(member.heroSummons) == 0 &&
				member.abilityCooldownSession().IsReady(zoneability.HeroAbilityCooldown(skill.id), now) {
				cost, err := game.ResolveAbilityManaCost(skill.definition.ManaCost, skill.creature.DamageProfile.PrimaryAttribute,
					skill.definition.ManaCoefficient, member.isOverdriveActiveAt(now))
				if err != nil {
					return 0, fmt.Errorf("spriteReserve: %w", err)
				}
				spriteReserve = cost
			}
			if playerAIIsHeal(skill.definition) {
				return max(spriteReserve, maximum*0.80), nil
			}
		}
		if isPriorityTarget {
			return spriteReserve, nil
		}
		return max(spriteReserve, maximum*0.50), nil
	}
	reserve := float32(0)
	for _, skill := range e.playerAISkills(member) {
		if (!playerAIIsDefense(skill.definition) && !playerAIIsHeal(skill.definition)) ||
			!member.abilityCooldownSession().IsReady(zoneability.HeroAbilityCooldown(skill.id), now) {
			continue
		}
		cost, err := game.ResolveAbilityManaCost(skill.definition.ManaCost,
			skill.creature.DamageProfile.PrimaryAttribute, skill.definition.ManaCoefficient, member.isOverdriveActiveAt(now))
		if err != nil {
			return 0, fmt.Errorf("reserveCost: %w", err)
		}
		reserve = max(reserve, cost)
	}
	return reserve, nil
}

func (e gameplayPendingRuntime) hasSyndromeShiftTargetLocked(member gameplayPeerSession, radius float32) bool {
	if member.zone == nil || member.zone.Effect() == nil || radius <= 0 {
		return false
	}
	center := game.Vec3(member.playerPosition)
	for _, ally := range e.registry.sessions {
		id := ally.deployedObjectID
		if ally.zone != member.zone || !isPlayerAISession(ally) || !fieldMedicAllyInRange(member, id, center, radius) {
			continue
		}
		if ally.campaignNPCEnergyVulnerabilities[id] != nil || ally.campaignNPCPhysicalVulnerabilities[id] != nil ||
			ally.campaignNPCFears[id] != nil || ally.campaignNPCSilences[id] != nil {
			return true
		}
		for key, run := range ally.campaignNPCPoisons {
			if key.targetObjectID == id && run != nil {
				return true
			}
		}
	}
	for _, modifier := range member.zone.Effect().Snapshot() {
		if modifier.Kind == zoneeffect.ModifierKindDebuff && !modifier.IsChannel &&
			fieldMedicAllyInRange(member, modifier.TargetObjectID, center, radius) {
			return true
		}
	}
	return false
}

func (e gameplayPendingRuntime) planPlayerAISupportLocked(
	member *gameplayPeerSession, command raknet.ActionCommandData, now time.Time, isRescue bool,
) (raknet.ActionCommandData, bool, error) {
	isHighPower := member.binding.IsServerBot && member.binding.Mode == game.ModeChain &&
		playerAIPowerRatio(*member) >= 0.80
	bestScore := float32(0)
	bestSkill := playerAISkill{}
	bestTarget := gameplayPeerSession{}
	bestTiming := sim.AbilityDefinition{}
	bestPosition := raknet.Vector3{}
	isCampaignBot := member.binding.IsServerBot && member.binding.Mode == game.ModeChain
	for _, skill := range e.playerAISkills(*member) {
		isHeal := playerAIIsHeal(skill.definition)
		isDefense := !isRescue && playerAIIsDefense(skill.definition)
		isShift := isCampaignBot && !isRescue && skill.definition.Name == "FieldMedicActive" &&
			member.heroHealingTicks == nil && !member.isEnemySilenceActive(now)
		isTree := isCampaignBot && skill.definition.Name == "TreeOfLife"
		isSprite := isCampaignBot && skill.isHealingSprite() && len(member.heroSummons) == 0 &&
			member.heroHealingTicks == nil && !member.isEnemySilenceActive(now)
		if (!isHeal && !isDefense && !isShift && !isSprite) ||
			!member.abilityCooldownSession().IsReady(zoneability.HeroAbilityCooldown(skill.id), now) ||
			(isHeal && (member.heroHealingTicks != nil || member.treeOfLifeRun != nil)) ||
			(isDefense && member.heroModifier(skill.definition.RootModifierID) != nil) {
			continue
		}
		isMedic := isCampaignBot && skill.definition.Name == "FieldMedicSupport"
		if isMedic || isShift || isTree || isSprite {
			skill.creature = e.registry.projectPassiveCreature(*member, member.deployedCreatureIndex, now)
		}
		cost, err := game.ResolveAbilityManaCost(skill.definition.ManaCost, skill.creature.DamageProfile.PrimaryAttribute,
			skill.definition.ManaCoefficient, member.isOverdriveActiveAt(now))
		if err != nil {
			return command, false, fmt.Errorf("supportCost: %w", err)
		}
		if cost > member.deployedManaPoint() {
			continue
		}
		var timing sim.AbilityDefinition
		if isMedic {
			timing, err = zoneability.ProjectHealingChannelTiming(skill.creature, skill.definition)
		} else {
			timing, err = zoneability.ProjectTiming(skill.creature, skill.definition)
		}
		if err != nil {
			return command, false, fmt.Errorf("supportTiming: %w", err)
		}
		if isShift {
			if bestScore < 40 && e.hasSyndromeShiftTargetLocked(*member, skill.definition.Radius) {
				bestScore, bestSkill, bestTarget, bestTiming, bestPosition = 40, skill, *member, timing, member.playerPosition
			}
			continue
		}
		for _, candidate := range e.registry.sessions {
			if !isPlayerAISession(candidate) || candidate.deployedHitPoint() <= 0 ||
				candidate.binding.GameID != member.binding.GameID || candidate.binding.Mode != member.binding.Mode ||
				(member.binding.Mode == game.ModeArena && candidate.binding.Team != member.binding.Team) ||
				(member.binding.Mode == game.ModeChain && candidate.zone != member.zone) {
				continue
			}
			isSelf := candidate.deployedObjectID == member.deployedObjectID
			if isSelf {
				candidate = *member
			}
			isAreaHeal := skill.definition.Kind == sim.AbilityKindAreaHealing
			// Area heals can be placed near an ally; other non-targeted skills
			// remain centered on the caster.
			if !isSelf && skill.definition.Name != "FieldMedicSupport" && !isAreaHeal && !isSprite {
				continue
			}
			castPosition := candidate.playerPosition
			if isSprite {
				if candidate.isHeroIntangible(now) ||
					zonegeometry.Distance(game.Vec3(member.playerPosition), game.Vec3(candidate.playerPosition)) >= spriteTargetRadius {
					continue
				}
				castPosition = member.playerPosition
			} else if !isSelf {
				candidateDistance := zonegeometry.Distance(game.Vec3(member.playerPosition), game.Vec3(candidate.playerPosition))
				admissionRange := heroAbilityAdmissionRange(skill.creature, skill.definition)
				// Build 103 searches around the selected point. An unset cast
				// range should not require the two heroes to overlap.
				if isMedic && admissionRange <= 0 {
					admissionRange = playerAIAllyLeash
				}
				if isAreaHeal && admissionRange <= 0 {
					if candidateDistance > skill.definition.Radius {
						continue
					}
					castPosition = member.playerPosition
				} else if candidateDistance > admissionRange {
					continue
				}
			}
			maximum := candidate.characterHitPointMaximum(candidate.deployedCreatureIndex)
			if maximum <= 0 {
				continue
			}
			ratio := candidate.deployedHitPoint() / maximum
			pressure := candidate.playerAI.survival.recentLoss(now)
			isCleanse := isSelf && skill.definition.Name == "TechRandom2" && candidate.isEnemyRootActive(now)
			healThreshold := float32(0.60)
			if (isHighPower && isHeal) || isTree {
				healThreshold = 0.90
			}
			if !isCleanse && (ratio > healThreshold || (isDefense && (pressure <= 0 || (ratio > 0.30 && pressure < 0.15)))) {
				continue
			}
			score := (1-ratio)*100 + pressure*100
			if isCleanse {
				score += 60
			}
			if ratio <= 0.30 {
				score += 50
			}
			if isMedic {
				if candidate.isHeroIntangible(now) || !isActivePartyRecipient(candidate, *member) ||
					e.isMedicTargetLocked(member, candidate.deployedObjectID, now) {
					continue
				}
				if ratio <= 0.30 && !candidate.binding.IsServerBot {
					score += 100
				}
			}
			if isSprite {
				if !isActivePartyRecipient(candidate, *member) {
					continue
				}
				score += 25
			}
			if isHeal {
				healing, healErr := zoneability.ProjectHealing(skill.creature, skill.definition, skill.definition.MinimumHealingPerTick)
				if healErr != nil {
					return command, false, fmt.Errorf("supportHealing: %w", healErr)
				}
				firstHealAt := timing.HitDelay
				if skill.definition.Kind == sim.AbilityKindHealingTicks {
					firstHealAt += timing.TickDuration
				}
				incoming := pressure * maximum / float32(playerAIDamageWindow.Seconds())
				// A slow heal cannot stabilize an actor likely to die before its
				// first tick. Let a shield or the existing swap roll handle it.
				if isSelf && incoming*float32(firstHealAt.Seconds()) >= candidate.deployedHitPoint() {
					continue
				}
				swapIndex, swapChance := playerAISurvivalSwap(*member, now)
				if isSelf && swapIndex >= 0 && swapChance > 0 && member.squad.IsDeployReady(now) &&
					healing < incoming*max(float32(1), float32(timing.TickDuration.Seconds())) {
					continue
				}
				minimumMissing := healing * 0.75
				if isHighPower || isTree {
					minimumMissing = max(maximum*0.05, healing*0.10)
				}
				if isMedic && ratio <= 0.30 {
					minimumMissing = 0
				}
				if healing <= 0 || maximum-candidate.deployedHitPoint() < minimumMissing {
					continue
				}
				score += 25
			}
			if score > bestScore || (score == bestScore && candidate.binding.UserID < bestTarget.binding.UserID) {
				bestScore, bestSkill, bestTarget, bestTiming, bestPosition = score, skill, candidate, timing, castPosition
			}
		}
	}
	if bestScore == 0 {
		return command, false, nil
	}
	delay := playerAICastDelay(bestTiming)
	if isCampaignBot && bestSkill.definition.Name == "FieldMedicSupport" {
		member.playerAI.medicTargetID = bestTarget.deployedObjectID
		member.playerAI.medicPendingUntil = now.Add(playerAIInterval)
	}
	member.playerAI.nextDecisionAt = now.Add(delay)
	member.playerAI.nextAttackAt = now.Add(delay)
	member.playerAI.nextAbilityAt = now.Add(playerAIAbilityIntervalFor(*member))
	// Give healing time to land before considering a swap that would cancel it.
	member.playerAI.survival.nextRollAt = now.Add(max(delay, min(4*time.Second, bestTiming.Duration)))
	command.Common.Type = raknet.ActionUseCharacterAbility
	if bestSkill.isHealingSprite() {
		// The summon belongs to the caster. The sprite picks its own healing target.
		bestTarget = *member
	}
	if bestSkill.index >= 6 && !isGenericHeroActiveKind(bestSkill.definition.Kind) {
		command.Common.Type = raknet.ActionUseSquadAbility
	}
	command.Ability = &raknet.ActionAbilityData{Index: bestSkill.index, Rank: 1,
		TargetID: bestTarget.deployedObjectID, CursorPosition: bestPosition, TargetPosition: bestPosition}
	return command, true, nil
}

func (e gameplayPendingRuntime) isMedicTargetLocked(member *gameplayPeerSession, targetID uint32, now time.Time) bool {
	for _, caster := range e.registry.sessions {
		if caster.zone != member.zone {
			continue
		}
		run := caster.heroHealingTicks
		if run != nil && run.isChanneled && run.targetObjectID == targetID {
			return true
		}
		if caster.playerAI.medicTargetID == targetID && now.Before(caster.playerAI.medicPendingUntil) {
			return true
		}
	}
	return false
}
