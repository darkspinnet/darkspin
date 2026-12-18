package zone

import (
	"log"
	"strings"

	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

func (e *Zone) isPlacedNavigationFixture(plan zonenpc.SpawnPlan) bool {
	return plan.IsFixture && plan.IsPlacementKnown && plan.IsPlacementCollidable &&
		plan.LocusID != 0 && e.info.DirectorDefinition.IsDestructibleNavigationBlocker(plan.NounName)
}

func (e *Zone) applyFixtureNavigationDeaths(deaths []zonenpc.DeathEvent) {
	if e.info.Navigation == nil || e.info.NPCs == nil {
		return
	}
	for _, death := range deaths {
		if death.Kind != zonenpc.DeathCollision && death.Kind != zonenpc.DeathDelete {
			continue
		}
		actor, isFound := e.info.NPCs.NPC(death.TargetObjectID)
		if !isFound || !e.isPlacedNavigationFixture(actor.Plan) {
			continue
		}
		isEnabled := death.Kind == zonenpc.DeathCollision && death.IsCollisionEnabled
		e.info.Navigation.SetObstacleEnabled(actor.Plan.LocusID, isEnabled)
		if actor.IsNavigationCollisionEnabled == isEnabled {
			continue
		}
		err := e.info.NPCs.SetNavigationCollision(actor.Plan.ObjectID, isEnabled)
		if err != nil {
			log.Printf("Fixture navigation state object=%d: %v", actor.Plan.ObjectID, err)
		}
	}
}

func (e *Zone) restoreFixtureNavigation(actors []zonenpc.Snapshot) {
	if e.info.Navigation == nil {
		return
	}
	for _, actor := range actors {
		if !actor.IsDefeated || !e.isPlacedNavigationFixture(actor.Plan) {
			continue
		}
		// Same-object remnants can remain solid. An AC replacement is a
		// separate object and no longer owns the original placement's box.
		isSameObjectRemnant := zonenpc.IsGraviticRemnant(actor.Plan) || zonenpc.IsWarpTotem(actor.Plan) ||
			zonenpc.IsVerdanthTotem(actor.Plan) || strings.EqualFold(actor.Plan.NounName, "DEST_citadel_factoryvent_boss.Noun")
		if !isSameObjectRemnant || !actor.IsNavigationCollisionEnabled {
			e.info.Navigation.DisableObstacle(actor.Plan.LocusID)
		}
	}
}
