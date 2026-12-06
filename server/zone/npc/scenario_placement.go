//go:build scenario

package npc

import (
	"log"
	"math"

	"github.com/darkspinnet/darkspin/server/navigation"
)

// Called once while admitting the actual actor, before its client publication.
// This observes the installed mesh; it never changes the plan or admission.
func (e *Session) observeScenarioBirthPlacement(plan SpawnPlan, actor navigation.ActorNavigation) {
	if !isGroundNavigationBirth(plan) {
		return
	}
	if e.navigationMesh == nil || !actor.IsPresent {
		log.Printf("Scenario NPC birth placement build=103 object=%d noun=%q available=false reason=actor_navigation_unavailable", plan.ObjectID, plan.NounName)
		return
	}
	layer, isLayerFound := e.navigationMesh.LayerInfo(actor.PlanLayer)
	if !isLayerFound {
		log.Printf("Scenario NPC birth placement build=103 object=%d noun=%q available=false reason=layer_unavailable layer=%d", plan.ObjectID, plan.NounName, actor.PlanLayer)
		return
	}
	point := navigation.Vec3(plan.Position)
	dx := max(math.Abs(float64(point.X)-float64(layer.BoundsMin.X)), math.Abs(float64(point.X)-float64(layer.BoundsMax.X)))
	dy := max(math.Abs(float64(point.Y)-float64(layer.BoundsMin.Y)), math.Abs(float64(point.Y)-float64(layer.BoundsMax.Y)))
	dz := max(math.Abs(float64(point.Z)-float64(layer.BoundsMin.Z)), math.Abs(float64(point.Z)-float64(layer.BoundsMax.Z)))
	// The spatial index rejects FLT_MAX cell coordinates. A radius covering
	// this entire installed layer queries the same polygon universe without
	// inventing a gameplay distance bound or changing movement validation.
	cover := math.Nextafter32(float32(math.Sqrt(dx*dx+dy*dy+dz*dz)), float32(math.Inf(1)))
	if cover <= 0 || math.IsNaN(float64(cover)) || math.IsInf(float64(cover), 0) ||
		math.IsInf(float64(cover*cover), 0) {
		log.Printf("Scenario NPC birth placement build=103 object=%d noun=%q available=false reason=layer_cover_nonfinite layer=%d", plan.ObjectID, plan.NounName, actor.PlanLayer)
		return
	}
	projection, err := e.navigationMesh.ProjectNearest(point, actor.PlanLayer)
	if err != nil {
		log.Printf("Scenario NPC birth placement build=103 object=%d noun=%q available=false radius=%.9g layer=%d mode=%d original=(%.9g,%.9g,%.9g) native_query=FLT_MAX layer_cover=%.9g reason=%q", plan.ObjectID, plan.NounName, actor.Radius, actor.PlanLayer, actor.Mode, point.X, point.Y, point.Z, cover, err)
		return
	}
	log.Printf("Scenario NPC birth placement build=103 object=%d noun=%q locus=%d marker_set=%q radius=%.9g layer=%d mode=%d layer_radius=%.9g layer_height=%.9g original=(%.9g,%.9g,%.9g) predicted_nav=(%.9g,%.9g,%.9g) distance=%.9g polygon=%d component=%d native_query=FLT_MAX layer_cover=%.9g prediction_only=true", plan.ObjectID, plan.NounName, plan.LocusID, plan.MarkerSetName, actor.Radius, actor.PlanLayer, actor.Mode, layer.Radius, layer.Height, point.X, point.Y, point.Z, projection.Position.X, projection.Position.Y, projection.Position.Z, projection.Distance, projection.PolygonID, projection.ComponentID, cover)
}
