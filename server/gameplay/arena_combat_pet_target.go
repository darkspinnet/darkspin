package gameplay

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/combat"
	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

func (e arenaAbilityTargets) combatPet(objectID uint32) (*arenaCombatPetRun, zonecompanion.Actor, bool) {
	match := e.runtime.registry.arenaMatches[e.source.binding.GameID]
	if match == nil || !match.isCombatActive || match.abilityWorld == nil || match.abilityWorld.companion == nil {
		return nil, zonecompanion.Actor{}, false
	}
	run := match.abilityWorld.combatPets[objectID]
	if run == nil || !run.isPublished || run.world != match.abilityWorld ||
		run.gameID != e.source.binding.GameID || run.objectID != objectID {
		return nil, zonecompanion.Actor{}, false
	}
	owner, actor, isCurrent := run.currentLocked()
	if !isCurrent || owner.binding.Team == e.source.binding.Team || !actor.IsTargetable {
		return nil, zonecompanion.Actor{}, false
	}
	for _, motion := range run.world.companion.MotionSnapshots(e.runtime.now()) {
		if motion.Actor.ObjectID == objectID {
			actor.Position = motion.Actor.Position
			break
		}
	}
	return run, actor, true
}

func (e arenaAbilityTargets) combatPetSnapshot(objectID uint32) (zonenpc.Snapshot, bool) {
	_, actor, isFound := e.combatPet(objectID)
	if !isFound {
		return zonenpc.Snapshot{}, false
	}
	profile := game.CampaignNPCProfile{FootprintRadius: actor.FootprintRadius, IsTargetable: true}
	if footprint, isFound := e.runtime.program.NavigationFootprintsByNoun[actor.Noun]; isFound {
		profile.ActorFootprint = &footprint
	}
	return zonenpc.Snapshot{
		Plan: zonenpc.SpawnPlan{
			ObjectID: objectID, Position: actor.Position,
			NPCProfile: profile,
		},
		HitPoint: actor.HitPoint, Faction: zonenpc.FactionNonPlayerAligned, IsPublished: true,
	}, true
}

func (e *arenaAbilityTargets) hitCombatPetLocked(run *arenaCombatPetRun, actor zonecompanion.Actor, req zonenpc.HitRequest) (zonenpc.DamageResult, error) {
	previousHealth := actor.HitPoint
	damage, flags, err := e.companionHitDamage(actor, req)
	if err != nil {
		return zonenpc.DamageResult{}, fmt.Errorf("arenaPetDefense: %w", err)
	}
	hitPoint := previousHealth - damage
	healthPacket, err := raknet.MarshalApplication(raknet.CombatantDataDeltaMessage{
		ObjectID: run.objectID, HitPoints: hitPoint, IsHitPointChanged: true,
	})
	if err != nil {
		return zonenpc.DamageResult{}, fmt.Errorf("arenaPetHealth: %w", err)
	}
	deadActor := zonecompanion.Actor{}
	if damage > 0 {
		_, deadActor, err = run.world.companion.SetHitPoint(run.objectID, hitPoint)
		if err != nil {
			return zonenpc.DamageResult{}, fmt.Errorf("arenaPetHit: %w", err)
		}
		if req.Metadata.DescriptorMask&1 != 0 {
			run.queueArenaHoundThornsLocked(actor.Position, req.SourceObjectID, e.timestamp)
		}
	}
	packets := [][]byte{healthPacket}
	if hitPoint <= 0 {
		run.world.retireCompanionStatusesLocked(run.objectID)
		if _, isKnown := zonecompanion.DeathProfileForNoun(actor.Noun); isKnown {
			deathPackets, deathErr := run.beginDeathLocked(deadActor, e.timestamp)
			if deathErr == nil {
				packets = deathPackets
			} else if e.runtime.logger != nil {
				e.runtime.logger.Printf("Arena pet death fallback object=%d: %v", run.objectID, deathErr)
			}
		}
		if !run.isCorpseRetained {
			if len(run.modifierPacket) != 0 {
				packets = append(packets, run.modifierPacket)
			}
			run.isPublished = false
			run.retireLocked()
			packets = append(packets, run.deletePacket)
		}
		owner := e.runtime.registry.sessions[run.sessionKey]
		refreshes := e.runtime.registry.refreshArenaArborealMightLocked(run.gameID, owner.binding.Team,
			actor.Position, e.runtime.now(), e.timestamp)
		packets = append(packets, refreshes...)
	}
	if hitPoint > 0 && damage > 0 && !e.isEnvironment && !req.IsPeriodic && req.Metadata.DescriptorMask&4 == 0 {
		e.applyCompanionPoisonLocked(run.world, req.SourceObjectID, run.objectID)
	}
	e.hits[run.objectID] = arenaAbilityHit{sourceObjectID: req.SourceObjectID, packets: packets, flags: flags}
	return zonenpc.DamageResult{
		ObjectID: run.objectID, PreviousHealth: previousHealth, HitPoint: hitPoint,
		Damage: damage, ResolvedDamage: damage, IsDefeated: hitPoint <= 0, IsDamageImmune: flags != 0,
	}, nil
}

func (e *arenaAbilityTargets) companionHitDamage(actor zonecompanion.Actor, req zonenpc.HitRequest) (float32, uint16, error) {
	match := e.runtime.registry.arenaMatches[e.source.binding.GameID]
	if match != nil && match.abilityWorld != nil {
		statuses := match.abilityWorld.companionStatuses[actor.ObjectID]
		switch req.Metadata.DamageSource {
		case uint32(physicalDamageSource):
			req.Damage *= 1 + arenaBeastDamageIncrease(statuses, e.runtime.now()) + arenaMarkIncrease(statuses)
		case uint32(energyDamageSource):
			req.Damage *= 1 + arenaMarkIncrease(statuses)
		}
	}
	damage := max(float32(0), min(req.Damage, actor.HitPoint))
	if !actor.MirroredAttributes.IsMirrored {
		return damage, 0, nil
	}
	if match == nil {
		return damage, 0, nil
	}
	request := combat.DefenseRequest{Damage: req.Damage, DamageSource: uint8(req.Metadata.DamageSource),
		IsSourceKnown: e.definition.IsDamageSourceFound, IsPeriodic: req.IsPeriodic}
	profile := combat.DefenseProfile{DodgeRating: actor.MirroredAttributes.PhysicalDefense,
		ResistRating: actor.MirroredAttributes.EnergyDefense}
	isAvoided, err := combat.RollAvoidance(match.random, profile, request, e.source.binding.Difficulty, e.runtime.program.Critical.RatingConversions)
	if err != nil {
		return 0, 0, fmt.Errorf("companionAvoidance: %w", err)
	}
	if !isAvoided {
		return damage, 0, nil
	}
	if request.DamageSource == energyDamageSource {
		return 0, 0x80, nil
	}
	return 0, 0x20, nil
}
