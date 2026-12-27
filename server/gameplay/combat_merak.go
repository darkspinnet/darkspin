package gameplay

import (
	"errors"
	"fmt"
	"math"

	"github.com/darkspinnet/darkspin/server/game"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonedifficulty "github.com/darkspinnet/darkspin/server/zone/difficulty"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
	zoneprojection "github.com/darkspinnet/darkspin/server/zone/projection"
)

const (
	campaignMerakAddNounName      = "CryosPlasmaAdd.Noun"
	campaignMerakMaximumAddCount  = 20
	campaignMerakAddSpawnDistance = float32(5)
)

func (s *gameplayPeerSession) planCampaignMerakAdds(
	result zonenpc.DamageResult,
) ([]zonenpc.SpawnPlan, [][]byte, error) {
	if s == nil || s.zone == nil || s.zone.NPCs() == nil ||
		result.ObjectID == 0 || result.IsDamageImmune || result.Damage <= 0 ||
		math.IsNaN(float64(result.Damage)) || math.IsInf(float64(result.Damage), 0) {
		return nil, nil, nil
	}
	merak, isFound := s.zone.NPCs().NPC(result.ObjectID)
	// The damage transition already retired Merak's existing summons on a
	// lethal hit. That same hit cannot earn another summon.
	if !isFound || merak.IsDefeated || merak.Plan.OwnerObjectID != 0 {
		return nil, nil, nil
	}
	if !zonenpc.IsMerakNoun(merak.Plan.NounName) {
		return nil, nil, nil
	}
	rank := merak.Plan.NPCProfile.NPCRank
	damageFractions := [...]float32{0.15, 0.10, 0.05}
	if rank < 1 || rank > int32(len(damageFractions)) {
		return nil, nil, nil
	}
	// The live profile contains the effective, run-scaled maximum health.
	maximumHitPoint := merak.Plan.NPCProfile.HitPoint
	damageThreshold := maximumHitPoint * damageFractions[rank-1]
	if damageThreshold <= 0 || math.IsNaN(float64(damageThreshold)) ||
		math.IsInf(float64(damageThreshold), 0) {
		return nil, nil, nil
	}
	earnedCount := s.zone.NPCs().AccrueMerakDamage(result.ObjectID, result.Damage, damageThreshold, campaignMerakMaximumAddCount)
	if earnedCount == 0 {
		return nil, nil, nil
	}
	availableCount := campaignMerakMaximumAddCount - s.zone.NPCs().OwnedActiveCount(result.ObjectID)
	requestedCount := min(earnedCount, availableCount)
	if requestedCount <= 0 {
		return nil, nil, nil
	}

	plans, packets, err := s.spawnMerakAdds(merak, requestedCount)
	if err != nil {
		s.zone.NPCs().RestoreMerakDamage(result.ObjectID, float32(requestedCount)*damageThreshold)
		return nil, nil, fmt.Errorf("merakSpawn: %w", err)
	}
	return plans, packets, nil
}

func (e *gameplayPeerSession) spawnMerakAdds(merak zonenpc.Snapshot, requestedCount int) ([]zonenpc.SpawnPlan, [][]byte, error) {
	director := e.zone.DirectorDefinition()
	npcProfile, profileErr := zonedifficulty.ProjectOwnedSummon(director, campaignMerakAddNounName)
	if profileErr != nil {
		return nil, nil, fmt.Errorf("merakAddClass: %w", profileErr)
	}
	actionProfile, isActionFound := zonenpc.ActionProfileForNoun(
		campaignMerakAddNounName,
	)
	if !isActionFound {
		return nil, nil, errors.New("Merak add profile unavailable")
	}
	targetObjectID := merak.TargetObjectID
	if targetObjectID == 0 {
		targetObjectID = e.deployedObjectID
	}
	if targetObjectID == 0 {
		return nil, nil, errors.New("Merak add target unavailable")
	}
	random := e.zone.NPCRandom()
	if random == nil {
		return nil, nil, errors.New("Merak add placement random unavailable")
	}
	plans := make([]zonenpc.SpawnPlan, 0, requestedCount)
	for addIndex := 0; addIndex < requestedCount; addIndex++ {
		objectID, err := e.reserveCampaignObjectID()
		if err != nil {
			return nil, nil, fmt.Errorf("merakAddReserve[%d]: %w", addIndex, err)
		}
		plan := zonenpc.SpawnPlan{
			ObjectID: objectID, OwnerObjectID: merak.Plan.ObjectID,
			NounName: campaignMerakAddNounName, Position: merak.Plan.Position,
			LocusID: merak.Plan.LocusID, MarkerSetName: merak.Plan.MarkerSetName,
			IsEncounterAuxiliary: true, NPCProfile: npcProfile,
			ActionProfile: actionProfile, IsActionKnown: true,
		}
		angle := random.Float64() * 2 * math.Pi
		desired := plan.Position.Add(game.Vec3{
			X: float32(math.Cos(angle)) * campaignMerakAddSpawnDistance,
			Y: float32(math.Sin(angle)) * campaignMerakAddSpawnDistance,
		})
		position, isPlaced, err := zoneaction.NPCSpawnDestination(
			e.zone.Navigation(), plan.Position, desired, plan.ActorFootprintRadius(),
		)
		if err != nil {
			return nil, nil, fmt.Errorf("merakAddPlacement[%d]: %w", addIndex, err)
		}
		if isPlaced {
			plan.Position = position
		}
		plans = append(plans, plan)
	}
	plans, err := e.zone.NPCs().Admit(plans, targetObjectID)
	if err != nil {
		return nil, nil, fmt.Errorf("merakAdd: %w", err)
	}
	packets, err := npcraknet.TargetedSpawns(plans, targetObjectID)
	if err != nil {
		rollbackErr := e.zone.NPCs().RollbackAdd(plans)
		return nil, nil, fmt.Errorf("merakAddMarshal: %w", errors.Join(err, rollbackErr))
	}
	err = e.zone.PublishNPCSpawn(zoneprojection.NPCSpawn{
		Plans: plans, TargetObjectID: targetObjectID,
	}, e.binding.UserID, e.generation)
	if err != nil {
		rollbackErr := e.zone.NPCs().RollbackAdd(plans)
		return nil, nil, fmt.Errorf(
			"merakAddPublish: %w", errors.Join(err, rollbackErr),
		)
	}
	return plans, packets, nil
}
