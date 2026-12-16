package population

import (
	"strings"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonehero "github.com/darkspinnet/darkspin/server/zone/hero"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// AddOperative gives co-op encounters their own slots even on an empty director tick.
func (e *Session) AddOperative(
	director game.CampaignDirector, plans []zonenpc.SpawnPlan, position game.Vec3,
	heroes []zonehero.Actor, snapshots []zonenpc.Snapshot,
) []zonenpc.SpawnPlan {
	if len(director.EntryPositions) > 0 && zonegeometry.DistanceSquared(position, director.EntryPositions[0]) < 25*25 {
		return plans
	}
	seed := util.HashID(director.Level)
	limit := 1 + seed%2
	var count uint32
	// Defeated actors still spend the map budget after checkpoint recovery.
	for index := range snapshots {
		npc := &snapshots[index]
		if _, isOperative := zonenpc.OperativeProfile(npc.Plan.NounName); !isOperative {
			continue
		}
		count++
		if count >= limit || zonegeometry.DistanceSquared(position, npc.Origin) < 50*50 {
			return plans
		}
	}
	plan, isFound := operativePlan(director, seed+count)
	if !isFound {
		return plans
	}
	spawn, isAvailable := e.operativePosition(position, heroes, plans, snapshots)
	if !isAvailable {
		return plans
	}
	plan.Position = spawn
	return append(plans, plan)
}

func operativePlan(director game.CampaignDirector, seed uint32) (zonenpc.SpawnPlan, bool) {
	names := [...]string{"NomadCyberOne", "NomadSpacetimeAgent"}
	if seed%2 != 0 {
		names[0], names[1] = names[1], names[0]
	}
	suffixes := [...]string{".Noun", "_2.Noun", "_3.Noun"}
	tier := int((max(director.Difficulty, 1) - 1) / 24)
	for rank := min(tier, len(suffixes)-1); rank >= 0; rank-- {
		for _, name := range names {
			noun := name + suffixes[rank]
			profile := director.NPCProfilesByNoun[strings.ToLower(noun)]
			if profile.IsKnown && profile.HitPoint > 0 {
				return zonenpc.SpawnPlan{
					NounName: noun, NPCProfile: profile, Kind: sim.DirectorLocusWanderer,
					Introduction: zonenpc.SpawnIntroductionDormant,
				}, true
			}
		}
	}
	return zonenpc.SpawnPlan{}, false
}

func (e *Session) operativePosition(
	position game.Vec3, heroes []zonehero.Actor, plans []zonenpc.SpawnPlan, snapshots []zonenpc.Snapshot,
) (game.Vec3, bool) {
	mesh := e.navigation
	options := navigation.ProjectionOptions{PlanLayer: e.navigationPlanLayer, MaxDistance: populationNavigationProjectionDistance}
	var start navigation.Projection
	if mesh != nil {
		var err error
		start, err = mesh.Project(navigation.Vec3(position), options)
		if err != nil {
			return game.Vec3{}, false
		}
	}
	for _, distance := range [...]float32{14, 9, 5} {
		for _, direction := range [...]game.Vec3{{X: 1}, {X: -1}, {Y: 1}, {Y: -1}} {
			point := game.Vec3{X: position.X + direction.X*distance, Y: position.Y + direction.Y*distance, Z: position.Z}
			if mesh != nil {
				goal, err := mesh.Project(navigation.Vec3(point), options)
				if err != nil || !mesh.IsReachable(start, goal, options.PlanLayer) ||
					!mesh.IsSegmentClear(start.Position, goal.Position, options.PlanLayer) {
					continue
				}
				point = game.Vec3(goal.Position)
			}
			if zonegeometry.DistanceSquared(position, point) >= 4*4 && isOperativeSpaceFree(point, heroes, plans, snapshots) {
				return point, true
			}
		}
	}
	return game.Vec3{}, false
}

func isOperativeSpaceFree(point game.Vec3, heroes []zonehero.Actor, plans []zonenpc.SpawnPlan, snapshots []zonenpc.Snapshot) bool {
	for _, hero := range heroes {
		if zonegeometry.DistanceSquared(point, hero.Position) < 4*4 {
			return false
		}
	}
	for index := range plans {
		if zonegeometry.DistanceSquared(point, plans[index].Position) < 3*3 {
			return false
		}
	}
	for index := range snapshots {
		npc := &snapshots[index]
		if !npc.IsDefeated && zonegeometry.DistanceSquared(point, npc.Plan.Position) < 3*3 {
			return false
		}
	}
	return true
}
