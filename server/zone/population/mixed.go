package population

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const (
	directorAgentNPCType = uint32(5)
	// Build 103 LabsTuning 0xDBAE1599 and 0xDF7E68D1.
	minimumAgentDifficulty = 7
	agentChance            = 0.10
)

// GroupCompositionContext supplies the party and cumulative agent counts read
// by build 103 9FAA40. Defeated actors still spend their group's agent budget.
type GroupCompositionContext struct {
	agentEntries            []game.CampaignDirectorEntry
	agentCountsBySection    [sim.DirectorRouteSectionAny + 1]uint32
	alivePartyCount         int
	spawnedAgentCount       int
	maximumAgentsPerSection uint32
}

func (e *Session) GroupCompositionContext(director game.CampaignDirector, alivePartyCount int, snapshots []zonenpc.Snapshot) GroupCompositionContext {
	rules := director.EnemyPopulationRules.Resolved()
	context := GroupCompositionContext{alivePartyCount: alivePartyCount, maximumAgentsPerSection: rules.AgentsPerSection}
	if director.Difficulty < minimumAgentDifficulty || alivePartyCount < 2 || rules.AgentsPerSection == 0 {
		return context
	}
	context.agentEntries = director.OrdinaryAgentEntries
	if rules.AgentSelection == "authored_external" {
		context.agentEntries = director.PlanetAgentEntries()
	}
	for _, actor := range snapshots {
		if actor.Plan.LocusID == 0 {
			continue
		}
		if actor.Plan.NPCProfile.NPCType == directorAgentNPCType {
			context.countAgent(e.sectionForLocus(actor.Plan.LocusID), directorAgentNPCType)
			continue
		}
		// Striders and Brutes use ordinary NPC types in the planet's Agent roster.
		for _, entry := range context.agentEntries {
			if strings.EqualFold(entry.NounName, actor.Plan.NounName) {
				context.countAgent(e.sectionForLocus(actor.Plan.LocusID), actor.Plan.NPCProfile.NPCType)
				break
			}
		}
	}
	return context
}

func (e *GroupCompositionContext) countAgent(section sim.DirectorRouteSection, npcType uint32) {
	// Build 103 9FEB33 increments the director counter only for class type 5.
	if npcType == directorAgentNPCType {
		e.spawnedAgentCount++
	}
	if section <= sim.DirectorRouteSectionAny {
		e.agentCountsBySection[section]++
	}
}

type groupMember struct {
	entry     game.CampaignDirectorEntry
	isCaptain bool
	isAgent   bool
}

// Mixed composition's probability rolls use a global LCG, separate from the
// simulator MT used for noun selection. Its original global seed is unknown;
// the session seed keeps our stream stable across the map session.
type mixedGroupRandom struct {
	mu    sync.Mutex
	state uint32
}

func (e *mixedGroupRandom) draw() float64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.state *= 663608941
	return float64(int32(e.state))*(1.0/4294967296.0) + 0.5
}

func (s *Session) composeSpikeGroup(
	director game.CampaignDirector, decision Decision, context GroupCompositionContext,
) ([]groupMember, error) {
	if decision.Challenge == 0 {
		return nil, nil
	}
	if s.mixedRandom == nil {
		return nil, errors.New("mixedRandom: unavailable")
	}
	minionEntries := PoolEntries(director, "minion")
	specialEntries := PoolEntries(director, "special")
	currentMinionEntries := minionEntries
	currentSpecialEntries := specialEntries
	nextMinionEntries := minionEntries
	for _, roster := range s.sectionRosters {
		if roster.Section == decision.Section {
			currentMinionEntries = roster.Minions
			currentSpecialEntries = roster.Specials
		}
		if roster.Section == nextMixedSection(decision.Section) {
			nextMinionEntries = roster.Minions
		}
	}
	currentMinions := NewGroupRoster(currentMinionEntries)
	combinedEntries := append([]game.CampaignDirectorEntry(nil), nextMinionEntries...)
	combinedEntries = append(combinedEntries, currentMinionEntries...)
	combinedMinions := NewGroupRoster(combinedEntries)
	globalMinions := NewGroupRoster(minionEntries)
	currentSpecials := NewGroupRoster(currentSpecialEntries)
	globalSpecials := NewGroupRoster(specialEntries)
	agents := NewGroupRoster(context.agentEntries)
	composer, err := NewGroupComposer(GroupComposerInput{
		Random: s.Random(), Budget: decision.Challenge, Multiplier: s.groupChallengeMultiplier,
		IsSourceWeighted: director.EnemyPopulationRules.Resolved().RosterSelection == "local_and_external", ExternalWeightPercent: director.EnemyPopulationRules.Resolved().ExternalRosterWeightPercent,
	})
	if err != nil {
		return nil, fmt.Errorf("mixedComposer: %w", err)
	}
	specialCeiling := mixedSpecialCeiling(s.mixedRandom.draw())
	// Build 103 9FDA9C checks the party threshold once before composing the group.
	agentLimit := context.agentLimit(decision.Section)
	members := make([]groupMember, 0, maximumGroupMemberCount)
	minionCount, specialCount, agentCount := 0, 0, 0
	activeMinions := currentMinions
	for composer.Count() < maximumGroupMemberCount && composer.Cost() < float32(decision.Challenge) &&
		activeMinions.Count() != 0 {
		// The native mixed loop consumes this draw even when it selects a minion.
		s.mixedRandom.draw()
		activeMinions = currentMinions
		if minionCount >= 8 {
			activeMinions = globalMinions
		} else if minionCount >= 4 {
			activeMinions = combinedMinions
		}
		activeSpecials := currentSpecials
		if specialCount >= 2 {
			activeSpecials = globalSpecials
		}
		chosenRoster := activeMinions
		isAgent := false
		isSpecial := false
		if activeSpecials.Count() != 0 && specialCount+agentCount < specialCeiling {
			chosenRoster = activeSpecials
			isSpecial = true
			if agentCount < agentLimit && agents.Count() != 0 && s.mixedRandom.draw() < agentChance {
				chosenRoster = agents
				isAgent = true
				isSpecial = false
			}
		}
		if chosenRoster.Count() == 0 {
			break
		}
		isAccepted, addErr := composer.tryAdd(chosenRoster)
		if addErr != nil {
			return nil, fmt.Errorf("mixedAdd: %w", addErr)
		}
		if !isAccepted {
			continue
		}
		entry := composer.selectedEntries[len(composer.selectedEntries)-1]
		members = append(members, groupMember{entry: entry, isAgent: isAgent})
		switch {
		case isAgent:
			agentCount++
		case isSpecial:
			specialCount++
		default:
			minionCount++
		}
	}
	return members, nil
}

func mixedSpecialCeiling(draw float64) int {
	switch {
	case draw < 0.05:
		return 99
	case draw < 0.20:
		return 2
	case draw < 0.70:
		return 1
	default:
		return 0
	}
}

func (e GroupCompositionContext) agentLimit(section sim.DirectorRouteSection) int {
	if len(e.agentEntries) == 0 || section > sim.DirectorRouteSectionAny || e.agentCountsBySection[section] >= e.maximumAgentsPerSection {
		return 0
	}
	limit := e.alivePartyCount - 2
	if e.alivePartyCount == 2 {
		limit = 1
	}
	if e.spawnedAgentCount >= limit {
		return 0
	}
	return int(e.maximumAgentsPerSection - e.agentCountsBySection[section])
}

func nextMixedSection(section sim.DirectorRouteSection) sim.DirectorRouteSection {
	switch section {
	case sim.DirectorRouteSectionA:
		return sim.DirectorRouteSectionB
	case sim.DirectorRouteSectionB:
		return sim.DirectorRouteSectionC
	case sim.DirectorRouteSectionC:
		return sim.DirectorRouteSectionA
	default:
		return section
	}
}
