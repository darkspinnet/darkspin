package zone

import (
	"errors"
	"fmt"
	"strings"

	"github.com/darkspinnet/darkspin/server/game"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	zonepopulation "github.com/darkspinnet/darkspin/server/zone/population"
)

type PopulationRequest struct {
	Position game.Vec3
	// Nil retains the explicit local doing-well policy. A supplied result must
	// come from a trusted performance classifier; the native producer is not
	// recovered, so current gameplay callers leave this unset.
	IsDoingWell *bool
}

type PopulationTransition struct {
	Decisions  []zonepopulation.Decision
	SpawnPlans []zonenpc.SpawnPlan
	Acquired   []zonenpc.Snapshot
}

func (e *Zone) PrimePopulation(
	req PopulationRequest,
) (PopulationTransition, error) {
	if e == nil {
		return PopulationTransition{}, errors.New("nil zone")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.state != StateActive {
		return PopulationTransition{}, errors.New("zone inactive")
	}
	transition := PopulationTransition{}
	if !e.isPopulationPrimed {
		initialNPCPlans, err := e.introduceInitialNPCs()
		if err != nil {
			return PopulationTransition{}, fmt.Errorf("initialNPCIntroduce: %w", err)
		}
		transition.SpawnPlans = append(transition.SpawnPlans, initialNPCPlans...)
		if len(e.info.FixturePlans) != 0 {
			err = e.info.NPCs.AddDormant(e.info.FixturePlans)
			if err != nil {
				return PopulationTransition{}, fmt.Errorf("fixtureAdd: %w", err)
			}
		}
		if !e.info.IsAmbientPopulationSuppressed {
			transition.Decisions, err = e.info.Population.PrimeOpening(req.Position)
			if err != nil {
				return PopulationTransition{}, fmt.Errorf("openingPrime: %w", err)
			}
			introducedPlans, planErr := e.planPopulation(transition.Decisions)
			if planErr != nil {
				return PopulationTransition{}, fmt.Errorf("openingPlan: %w", planErr)
			}
			transition.SpawnPlans = append(transition.SpawnPlans, introducedPlans...)
		}
		e.isPopulationPrimed = true
	}
	targets := e.livePlayerAlignedTargets()
	published, err := e.info.NPCs.PublishInTargetRange(targets)
	if err != nil {
		return PopulationTransition{}, fmt.Errorf("openingPublish: %w", err)
	}
	for _, npc := range published {
		transition.SpawnPlans = append(transition.SpawnPlans, npc.Plan)
	}
	acquired, err := e.info.NPCs.AcquireTargets(targets, true)
	if err != nil {
		return PopulationTransition{}, fmt.Errorf("openingAcquire: %w", err)
	}
	transition.Acquired = acquired
	return transition, nil
}

func (e *Zone) AdvancePopulation(
	req PopulationRequest,
) (PopulationTransition, error) {
	if e == nil {
		return PopulationTransition{}, errors.New("nil zone")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.state != StateActive {
		return PopulationTransition{}, errors.New("zone inactive")
	}
	initialNPCPlans, err := e.introduceInitialNPCs()
	if err != nil {
		return PopulationTransition{}, fmt.Errorf("initialNPCIntroduce: %w", err)
	}
	isDoingWell := true
	isPerformanceFallback := req.IsDoingWell == nil
	if req.IsDoingWell != nil {
		isDoingWell = *req.IsDoingWell
	}
	var decisions []zonepopulation.Decision
	if !e.info.IsAmbientPopulationSuppressed {
		decisions, err = e.info.Population.Observe(req.Position, isDoingWell)
		if err != nil {
			return PopulationTransition{}, fmt.Errorf("populationObserve: %w", err)
		}
	}
	for index := range decisions {
		if decisions[index].SpikeOutcome == 0 {
			continue
		}
		decisions[index].IsDoingWell = isDoingWell
		decisions[index].IsPerformanceFallback = isPerformanceFallback
	}
	introducedPlans, err := e.planPopulation(decisions)
	if err != nil {
		return PopulationTransition{}, fmt.Errorf("populationPlan: %w", err)
	}
	targets := e.livePlayerAlignedTargets()
	published, err := e.info.NPCs.PublishInTargetRange(targets)
	if err != nil {
		return PopulationTransition{}, fmt.Errorf("populationPublish: %w", err)
	}
	spawnPlans := make([]zonenpc.SpawnPlan, 0, len(introducedPlans)+len(published))
	spawnPlans = append(spawnPlans, introducedPlans...)
	for _, npc := range published {
		spawnPlans = append(spawnPlans, npc.Plan)
	}
	acquired, err := e.info.NPCs.AcquireTargets(targets, true)
	if err != nil {
		return PopulationTransition{}, fmt.Errorf("populationAcquire: %w", err)
	}
	return PopulationTransition{
		Decisions:  decisions,
		SpawnPlans: append(initialNPCPlans, spawnPlans...),
		Acquired:   acquired,
	}, nil
}

// introduceInitialNPCs publishes fixed map actors before the player approaches.
// Target acquisition remains governed by the ordinary aggro boundary.
func (e *Zone) introduceInitialNPCs() ([]zonenpc.SpawnPlan, error) {
	if len(e.info.InitialNPCPlans) == 0 {
		return nil, nil
	}
	introducedObjectIDs := make(map[uint32]bool)
	for _, npc := range e.info.NPCs.Snapshots() {
		introducedObjectIDs[npc.Plan.ObjectID] = true
	}
	plans := make([]zonenpc.SpawnPlan, 0)
	for _, plan := range e.info.InitialNPCPlans {
		if introducedObjectIDs[plan.ObjectID] {
			continue
		}
		plan.Introduction = zonenpc.SpawnIntroductionDormant
		plans = append(plans, plan)
	}
	if len(plans) == 0 {
		return nil, nil
	}
	plans = e.info.NPCs.PrepareIntroductions(plans)
	plans, err := e.info.NPCs.AdmitDormant(plans)
	if err != nil {
		return nil, fmt.Errorf("initialNPCAdd: %w", err)
	}
	return plans, nil
}

func (e *Zone) planPopulation(
	decisions []zonepopulation.Decision,
) ([]zonenpc.SpawnPlan, error) {
	if e.info.Population == nil || e.info.Population.Random() == nil {
		return nil, errors.New("population random unavailable")
	}
	randomSnapshot := e.info.Population.Random().Snapshot()
	mixedState := e.info.Population.MixedRandomState()
	plans, err := e.commitPopulationPlans(decisions)
	if err != nil {
		restoreErr := e.info.Population.RestoreRandom(randomSnapshot, mixedState)
		return nil, fmt.Errorf("populationRollback: %w", errors.Join(err, restoreErr))
	}
	return plans, nil
}

// Commit the ordinary plans and their reconstructed policy draws together.
// Rejected policy, validation, and insertion branches restore both RNG streams.
func (e *Zone) commitPopulationPlans(
	decisions []zonepopulation.Decision,
) ([]zonenpc.SpawnPlan, error) {
	occupiedSpawnGroups := make(map[uint32]struct{})
	operativeCount := 0
	compositionContext := zonepopulation.GroupCompositionContext{}
	agentEntries := zonepopulation.PoolEntries(e.info.DirectorDefinition, "agent")
	for _, hero := range e.info.Hero.Snapshots() {
		member, isMemberFound := e.members[hero.UserID]
		if isMemberFound && member.IsConnected && member.PeerGeneration == hero.PeerGeneration && hero.HitPoint > 0 {
			compositionContext.AlivePartyCount++
		}
	}
	for spawnGroupID := range e.clearedSpawnGroups {
		occupiedSpawnGroups[spawnGroupID] = struct{}{}
	}
	for _, npc := range e.info.NPCs.Snapshots() {
		if !npc.IsDefeated && npc.HitPoint > 0 {
			for _, entry := range agentEntries {
				if strings.EqualFold(entry.NounName, npc.Plan.NounName) {
					compositionContext.ActiveAgentCount++
					break
				}
			}
		}
		// Defeated actors remain in durable snapshots and spend the map budget.
		profile, isOperative := zonenpc.OperativeProfile(npc.Plan.NounName)
		if isOperative && zonenpc.IsOperativeCage(profile.ModifierName) {
			operativeCount++
		}
		if npc.Plan.LocusID != 0 {
			occupiedSpawnGroups[npc.Plan.LocusID] = struct{}{}
		}
	}
	filteredDecisions := make([]zonepopulation.Decision, 0, len(decisions))
	for _, decision := range decisions {
		if decision.LocusID != 0 {
			if _, isOccupied := occupiedSpawnGroups[decision.LocusID]; isOccupied {
				continue
			}
		}
		filteredDecisions = append(filteredDecisions, decision)
	}
	plans, _, err := e.info.Population.PlanCampaignSpawnsWithContext(
		e.info.DirectorDefinition, filteredDecisions, e.info.ObjectID.Next(),
		e.info.ChainLevelIndex, compositionContext,
	)
	if err != nil {
		return nil, fmt.Errorf("spawnPlan: %w", err)
	}
	if len(plans) == 0 {
		return nil, nil
	}
	// Matchmaking bots join the zone as connected members. Summoned pets do not.
	connectedCount := 0
	for _, member := range e.members {
		if member.IsConnected {
			connectedCount++
		}
	}
	plans = e.info.Population.AddOperatives(
		e.info.DirectorDefinition, plans, connectedCount > 1, operativeCount,
	)
	plans, err = e.info.Population.ApplyRules(e.info.DirectorDefinition, plans, e.info.NPCs.Snapshots())
	if err != nil {
		return nil, fmt.Errorf("populationPolicy: %w", err)
	}
	firstObjectID, err := e.info.ObjectID.Reserve(uint32(len(plans)))
	if err != nil {
		return nil, fmt.Errorf("objectIDReserve: %w", err)
	}
	for index := range plans {
		plans[index].ObjectID = firstObjectID + uint32(index)
	}
	err = e.info.NPCs.CanAddDormant(plans)
	if err != nil {
		return nil, fmt.Errorf("enemyValidate: %w", err)
	}
	plans = e.info.NPCs.PrepareIntroductions(plans)
	introducedPlans := make([]zonenpc.SpawnPlan, 0, len(plans))
	stagedPlans := make([]zonenpc.SpawnPlan, 0, len(plans))
	for _, plan := range plans {
		switch plan.Introduction {
		case zonenpc.SpawnIntroductionFloorWarp,
			zonenpc.SpawnIntroductionDormant,
			zonenpc.SpawnIntroductionAmbush:
			introducedPlans = append(introducedPlans, plan)
		default:
			stagedPlans = append(stagedPlans, plan)
		}
	}
	if len(introducedPlans) != 0 {
		introducedPlans, err = e.info.NPCs.AdmitDormant(introducedPlans)
		if err != nil {
			return nil, fmt.Errorf("enemyIntroduce: %w", err)
		}
	}
	if len(stagedPlans) != 0 {
		stagedPlans, err = e.info.NPCs.AdmitStaged(stagedPlans)
		if err != nil {
			if len(introducedPlans) != 0 {
				rollbackErr := e.info.NPCs.RollbackAdd(introducedPlans)
				return nil, fmt.Errorf("enemyStageRollback: %w", errors.Join(err, rollbackErr))
			}
			return nil, fmt.Errorf("enemyStage: %w", err)
		}
	}
	return introducedPlans, nil
}
