package npc

import (
	"strings"

	"github.com/darkspinnet/darkspin/server/sim"
)

// BindStartupRandom shares the zone's checkpointed simulator stream. Build 103
// A22A50 gates one startup draw on a positive definition probability; 9BCF40
// calls AE54A0 for its simulator float. Sharing our checkpointed population
// stream is Dark Spin policy, not proof of historical interleaved draw order.
func (e *Session) BindStartupRandom(random *sim.SimulatorRandom) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.startupRandom = random
}

// PrepareIntroductions resolves idle presentation before admission AND packet
// construction. Its returned plans must be used for both, preserving one choice
// for all peers. Already prepared/restored plans consume no additional draws.
func (e *Session) PrepareIntroductions(plans []SpawnPlan) []SpawnPlan {
	plans = e.PrepareAffixPlans(plans)
	preparedPlans := make([]SpawnPlan, len(plans))
	if e == nil {
		copy(preparedPlans, plans)
		return preparedPlans
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for index, plan := range plans {
		preparedPlans[index] = e.prepareIntroduction(plan)
	}
	return preparedPlans
}

func (e *Session) prepareIntroduction(plan SpawnPlan) SpawnPlan {
	if plan.IsStartupInitialized || plan.OwnerObjectID != 0 || plan.IsFixture {
		return plan
	}
	graph := plan.NPCProfile.AIGraph
	if graph == nil || !graph.IsResolved {
		return plan
	}
	plan.IsStartupInitialized = true
	if graph.UseSecondaryStart > 0 && e.startupRandom != nil {
		plan.IsSecondaryStart = float64(graph.UseSecondaryStart) > e.startupRandom.Float64()
	}
	// Floor-warp encounters have their own reveal timeline and never enter the
	// pre-aggro idle. Keep that presentation independent of ambient startup.
	plan.IsIntroductionHidden = plan.Introduction != SpawnIntroductionFloorWarp &&
		isHiddenPreAggroIdle(plan.selectedPreAggroIdle())
	return plan
}

func (e SpawnPlan) selectedPreAggroIdle() string {
	graph := e.NPCProfile.AIGraph
	if graph == nil || !graph.IsResolved {
		return ""
	}
	if e.IsSecondaryStart {
		return graph.PreAggroIdle2
	}
	return graph.PreAggroIdle
}

func isHiddenPreAggroIdle(idle string) bool {
	return strings.EqualFold(idle, "nBehavior_Invisible") || strings.EqualFold(idle, "nBehavior_Stealthed")
}

func (e SpawnPlan) isInvisibleBeforeAggro() bool {
	return e.IsIntroductionHidden && e.Introduction != SpawnIntroductionFloorWarp &&
		strings.EqualFold(e.selectedPreAggroIdle(), "nBehavior_Invisible")
}

// IsStealthedBeforeAggro projects the temporary behavior's supernatural
// stealth. The entrance's visibility commitment retires the same projection.
func (e SpawnPlan) IsStealthedBeforeAggro() bool {
	return e.IsStartupInitialized && e.IsIntroductionHidden && e.Introduction != SpawnIntroductionFloorWarp &&
		strings.EqualFold(e.selectedPreAggroIdle(), "nBehavior_Stealthed")
}
