package gameplay

import (
	"math/rand/v2"
	"strings"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const playerAIEngagementDistance = float32(20)
const playerAIAllyLeash = float32(30)
const playerAITankScanDistance = float32(20)
const playerAITankPursuitDistance = float32(28)

type playerAITarget struct {
	objectID      uint32
	position      raknet.Vector3
	radius        float32
	aggroTargetID uint32
	healthRatio   float32
	isPriority    bool
	isRescue      bool
	isGroupFight  bool
}

type playerAITargetChoice struct {
	target   playerAITarget
	score    float32
	distance float32
}

func (e gameplayPendingRuntime) playerAIAllyLocked(member gameplayPeerSession) (gameplayPeerSession, bool) {
	ally := gameplayPeerSession{}
	isFound := false
	closestDistance := float32(0)
	for _, candidate := range e.registry.sessions {
		if candidate.binding.GameID != member.binding.GameID ||
			candidate.binding.UserID == member.binding.UserID ||
			candidate.binding.Mode != member.binding.Mode || !isPlayerAISession(candidate) ||
			candidate.deployedHitPoint() <= 0 || candidate.playerAI.isEnabled ||
			(member.binding.Mode == game.ModeArena && candidate.binding.Team != member.binding.Team) ||
			(member.binding.Mode == game.ModeChain && candidate.zone != member.zone) {
			continue
		}
		distance := zonegeometry.Distance(game.Vec3(member.playerPosition), game.Vec3(candidate.playerPosition))
		if !isFound || distance < closestDistance ||
			(distance == closestDistance && candidate.binding.UserID < ally.binding.UserID) {
			ally, isFound, closestDistance = candidate, true, distance
		}
	}
	return ally, isFound
}

func (e gameplayPendingRuntime) playerAITargetLocked(
	member *gameplayPeerSession, ally gameplayPeerSession, isAllyFound bool, now time.Time, isRanged bool,
) (playerAITarget, bool) {
	isCampaignBot := member.binding.IsServerBot && member.binding.Mode == game.ModeChain
	targets := make([]playerAITarget, 0)
	if member.binding.Mode == game.ModeArena {
		for _, candidate := range e.registry.sessions {
			if candidate.binding.GameID != member.binding.GameID ||
				candidate.binding.Mode != game.ModeArena || candidate.binding.Team == member.binding.Team ||
				!isPlayerAISession(candidate) || candidate.deployedHitPoint() <= 0 ||
				!candidate.isArenaCombatActive || candidate.isTrapperStealthed {
				continue
			}
			targets = append(targets, playerAITarget{objectID: candidate.deployedObjectID,
				position: candidate.playerPosition, radius: candidate.deployedCampaignActorFootprintRadius(),
				healthRatio: candidate.deployedHitPoint() / max(float32(1), candidate.characterHitPointMaximum(candidate.deployedCreatureIndex))})
		}
	} else if member.zone != nil && member.zone.NPCs() != nil {
		for _, npc := range member.zone.NPCs().TargetSnapshots() {
			if !isRanged && member.isInsideAcid(npc.Position) {
				continue
			}
			target := playerAITarget{objectID: npc.ObjectID,
				position: raknet.Vector3(npc.Position), radius: npc.Radius, aggroTargetID: npc.TargetObjectID,
				healthRatio: npc.HealthRatio, isPriority: npc.IsPriority}
			if member.binding.IsServerBot && npc.IsDestructible &&
				(npc.TargetObjectID != member.deployedObjectID || member.playerAI.survival.recentLoss(now) <= 0) {
				continue
			}
			targets = append(targets, target)
		}
	}
	selected := playerAITarget{}
	bestScore := float32(0)
	bestDistance := float32(0)
	isBestUrgent := false
	choices := make([]playerAITargetChoice, 0, len(targets))
	isTankBot := member.binding.IsServerBot && member.binding.Mode == game.ModeChain && isAllyFound &&
		strings.EqualFold(member.binding.Creatures[member.deployedCreatureIndex].ClassType, "sentinel")
	for _, target := range targets {
		distance := zonegeometry.Distance(game.Vec3(member.playerPosition), game.Vec3(target.position))
		allyDistance := float32(0)
		if isAllyFound {
			allyDistance = zonegeometry.Distance(game.Vec3(ally.playerPosition), game.Vec3(target.position))
		}
		isTankScanTarget := isTankBot && allyDistance <= playerAITankScanDistance &&
			distance <= playerAITankPursuitDistance
		if member.binding.Mode != game.ModeArena && distance > playerAIEngagementDistance && !isTankScanTarget {
			continue
		}
		isAssisting := isAllyFound && ally.assistTargetObjectID == target.objectID && now.Sub(ally.assistTargetAt) < 8*time.Second
		isDefending := isAllyFound && target.aggroTargetID == ally.deployedObjectID
		if member.binding.Mode != game.ModeArena && isAllyFound && allyDistance > playerAIAllyLeash {
			continue
		}
		if isCampaignBot && allyDistance > playerAIEngagementDistance && !isAssisting && !isDefending {
			continue
		}
		if isCampaignBot && e.isBotShotBlocked(member, target) {
			continue
		}
		score := distance
		if isTankBot {
			score = allyDistance + distance*0.25
		}
		if target.healthRatio <= 0.20 && distance <= 10 {
			score -= 15
		}
		isUrgent := isDefending &&
			ally.deployedHitPoint() < ally.characterHitPointMaximum(ally.deployedCreatureIndex)*0.40
		if isUrgent {
			score -= 100
		}
		if isAssisting {
			score -= 100
		} else if isDefending {
			score -= 50
		} else if member.assistTargetObjectID == target.objectID {
			score -= 10
		}
		choices = append(choices, playerAITargetChoice{target: target, score: score, distance: distance})
		if selected.objectID == 0 || score < bestScore ||
			(score == bestScore && target.objectID < selected.objectID) {
			selected, bestScore, bestDistance, isBestUrgent = target, score, distance, isUrgent
		}
	}
	if !isCampaignBot || selected.objectID == 0 {
		return selected, selected.objectID != 0
	}
	isGroupFight := len(choices) >= 3
	botCount, _ := e.campaignBotFormationLocked(*member)
	if botCount < 2 {
		selected.isGroupFight = isGroupFight
		return selected, true
	}
	// A recent choice stays put briefly, unless a much better nearby threat appears.
	if now.Before(member.playerAI.targetUntil) {
		for _, choice := range choices {
			if choice.target.objectID == member.playerAI.targetObjectID &&
				(choice.score <= bestScore+3 || (!isBestUrgent && choice.distance <= bestDistance+3)) {
				choice.target.isGroupFight = isGroupFight
				return choice.target, true
			}
		}
	}
	nearChoices := make([]playerAITargetChoice, 0, len(choices))
	for _, choice := range choices {
		if choice.target.objectID != selected.objectID &&
			(choice.score <= bestScore+3 || (!isBestUrgent && choice.distance <= bestDistance+3)) {
			nearChoices = append(nearChoices, choice)
		}
	}
	if len(nearChoices) > 0 && rand.Float64() < 0.4 {
		selected = nearChoices[rand.IntN(len(nearChoices))].target
	}
	member.playerAI.targetObjectID = selected.objectID
	member.playerAI.targetUntil = now.Add(2 * time.Second)
	selected.isGroupFight = isGroupFight
	return selected, selected.objectID != 0
}

func (e *gameplayPendingRuntime) isBotShotBlocked(member *gameplayPeerSession, target playerAITarget) bool {
	ability := &e.action.ability
	creature := member.binding.Creatures[member.deployedCreatureIndex]
	basic := ability.program.PlayerBasicAbility[creature.Noun]
	if basic.Kind != sim.AbilityKindProjectile || member.zone.Navigation() == nil {
		return false
	}
	volume := ability.program.ProjectileDefinition(basic.ProjectileNoun, 0).OtherVolume
	if volume.Kind == sim.ProjectileVolumeNone {
		return false
	}
	npc, isFound := member.zone.NPCs().NPC(target.objectID)
	if !isFound || npc.IsDefeated {
		return true
	}
	geometry, isFallback, err := campaignTargetProjectileGeometry(ability.program, npc)
	if err != nil {
		e.logger.Printf("Bot shot geometry target=%d: %v", target.objectID, err)
		return false
	}
	origin := game.Vec3(member.playerPosition)
	footprint := member.deployedCampaignActorFootprintRadius()
	origin.Z += ability.heroProjectileHeight(creature.Noun, footprint)
	aim := campaignProjectileAimPosition(npc.Plan.Position, npc.Plan.NPCProfile.FootprintRadius, geometry)
	origin = campaignProjectileLaunchPosition(origin, aim, footprint)
	contact, isBlocked, err := projectileWorldContact(member.zone.Navigation(), origin, sim.Position(aim), volume)
	if err != nil {
		e.logger.Printf("Bot shot obstacle target=%d fallback=%t: %v", target.objectID, isFallback, err)
		return false
	}
	return isBlocked && zonegeometry.Distance(game.Vec3(contact), aim) > target.radius
}

func (e gameplayPendingRuntime) playerAIRescueTargetLocked(
	member *gameplayPeerSession, now time.Time,
) playerAITarget {
	var selected playerAITarget
	if !member.binding.IsServerBot || member.binding.Mode != game.ModeChain || member.zone == nil {
		return selected
	}
	var closest float32
	for _, teammate := range e.registry.sessions {
		if teammate.zone != member.zone || teammate.binding.UserID == member.binding.UserID ||
			!teammate.stage.IsDungeon() || teammate.isRejoinPending || !teammate.isOperativeCaged(now) {
			continue
		}
		sourceID := teammate.operativeCage.record.SourceObjectID
		npc, isLive := member.zone.NPCs().LiveNPC(sourceID)
		if !isLive || npc.Faction != zonenpc.FactionNonPlayerAligned || npc.IsSpawnStealthActive ||
			!npc.Plan.NPCProfile.IsTargetable {
			continue
		}
		distance := zonegeometry.Distance(game.Vec3(member.playerPosition), npc.Plan.Position)
		if selected.isRescue && (distance > closest || distance == closest && sourceID >= selected.objectID) {
			continue
		}
		closest = distance
		selected = playerAITarget{objectID: sourceID, position: raknet.Vector3(npc.Plan.Position),
			radius: npc.Plan.ActorFootprintRadius(), aggroTargetID: npc.TargetObjectID,
			healthRatio: npc.HitPoint / max(float32(1), npc.Plan.NPCProfile.HitPoint),
			isPriority:  true, isRescue: true}
	}
	return selected
}

func playerAIApproach(source raknet.Vector3, target raknet.Vector3, stopDistance float32) raknet.Vector3 {
	distance := zonegeometry.Distance(game.Vec3(source), game.Vec3(target))
	if distance <= stopDistance {
		return source
	}
	ratio := stopDistance / distance
	return raknet.Vector3{X: target.X + (source.X-target.X)*ratio,
		Y: target.Y + (source.Y-target.Y)*ratio, Z: target.Z + (source.Z-target.Z)*ratio}
}
