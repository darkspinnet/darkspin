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
		if !isOperativeParent(npc.Plan.NounName) {
			continue
		}
		count++
		if count >= limit || zonegeometry.DistanceSquared(position, npc.Origin) < 50*50 {
			return plans
		}
	}
	plan, isFound := operativePlan(director, seed, count)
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

// Build 103 gives Striders and Brutes NPC types 0 and 1 despite their agent entries.
func isOperativeParent(noun string) bool {
	name, suffix, isFound := strings.Cut(noun, ".")
	if !isFound || !strings.EqualFold(suffix, "noun") {
		return false
	}
	name = strings.TrimSuffix(strings.TrimSuffix(name, "_2"), "_3")
	return strings.EqualFold(name, "NomadCyberOne") || strings.EqualFold(name, "NomadSpacetimeAgent") ||
		strings.EqualFold(name, "NocturnaSpecialHaunt") || strings.EqualFold(name, "NomadSpecialFour") ||
		strings.EqualFold(name, "NomadPets")
}

func operativePlan(director game.CampaignDirector, seed, count uint32) (zonenpc.SpawnPlan, bool) {
	entries := director.PlanetAgentEntries()
	if len(entries) == 0 {
		return zonenpc.SpawnPlan{}, false
	}
	// Scaldron has all five families. Rotate through its roster without consuming encounter RNG.
	start := (director.RunSeed ^ uint64(seed)) % uint64(len(entries))
	for offset := range entries {
		noun := entries[(int(start)+int(count)+offset)%len(entries)].NounName
		profile := director.NPCProfilesByNoun[strings.ToLower(noun)]
		if !isOperativeParent(noun) || !profile.IsKnown || profile.HitPoint <= 0 {
			continue
		}
		return zonenpc.SpawnPlan{
			NounName: noun, NPCProfile: profile, Kind: sim.DirectorLocusWanderer,
			Introduction: zonenpc.SpawnIntroductionDormant,
		}, true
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
