package npc

import (
	"errors"
	"fmt"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
)

// Prepare the entire batch before admitting any actor. A publication must use
// these returned plans, including their initial navigation position.
func (e *Session) prepareBirthPlans(plans []SpawnPlan, isDormant bool) ([]SpawnPlan, []navigation.ActorNavigation, error) {
	plans = rewardSpawnPlans(plans)
	err := e.canAdd(plans)
	if err != nil {
		return nil, nil, fmt.Errorf("birthValidate: %w", err)
	}
	actorNavigations := make([]navigation.ActorNavigation, len(plans))
	for index, plan := range plans {
		plan = e.attachActorFootprint(plan).Clone()
		actorNavigation, navigationErr := e.navigationForPlan(plan)
		if navigationErr != nil {
			return nil, nil, fmt.Errorf("birthNavigation[%d]: %w", plan.ObjectID, navigationErr)
		}
		e.observeScenarioBirthPlacement(plan, actorNavigation)
		plan, navigationErr = e.normalizeBirthPosition(plan, actorNavigation)
		if navigationErr != nil {
			return nil, nil, fmt.Errorf("birthPosition[%d]: %w", plan.ObjectID, navigationErr)
		}
		plans[index] = plan
		actorNavigations[index] = actorNavigation
	}
	// Startup draws occur only after every navigation operation has succeeded.
	for index, plan := range plans {
		if isDormant {
			plan = e.prepareIntroduction(plan)
		} else {
			plan = WithPendingIntroduction(plan)
		}
		plans[index] = e.prepareAffixPlan(plan)
	}
	return plans, actorNavigations, nil
}

func (e *Session) normalizeBirthPosition(plan SpawnPlan, actor navigation.ActorNavigation) (SpawnPlan, error) {
	if !isGroundNavigationBirth(plan) || e.navigationMesh == nil || !actor.IsPresent {
		return plan, nil
	}
	projection, err := e.navigationMesh.ProjectSpawnNearest(navigation.Vec3(plan.Position), actor.PlanLayer)
	if errors.Is(err, navigation.ErrProjectionUnavailable) {
		// A5A2D0 retains its supplied position when the layer has no polygon.
		return plan, nil
	}
	if err != nil {
		return SpawnPlan{}, fmt.Errorf("birthClosest: %w", err)
	}
	plan.Position = game.Vec3(projection.Position)
	return plan, nil
}

func isGroundNavigationBirth(plan SpawnPlan) bool {
	return plan.NPCProfile.NativeNavigationMode == game.NativeNavigationGround &&
		!plan.IsFixture && !plan.ActionProfile.IsNativeOrbitControlled
}

// AdmitOne is the single-actor form of Admit, including its publication plan.
func (e *Session) AdmitOne(plan SpawnPlan, targetObjectID uint32) (SpawnPlan, error) {
	plans, err := e.Admit([]SpawnPlan{plan}, targetObjectID)
	if err != nil {
		return SpawnPlan{}, fmt.Errorf("oneAdmit: %w", err)
	}
	return plans[0], nil
}
