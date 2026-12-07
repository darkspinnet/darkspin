package gameplay

import (
	"math"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/zone"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

type polarisPushArc struct {
	origin game.Vec3
	facing game.Vec3
	radius float32
	cosine float32
	edges  [2]game.Vec3
}

func newPolarisPushArc(source zonenpc.Snapshot, profile zonenpc.ActionProfile) polarisPushArc {
	// MakeArc's default shifts its origin to the caster's forward footprint.
	origin := source.Plan.Position.Add(source.Facing.Scale(source.Plan.ActorFootprintRadius()))
	facing := game.Vec3{X: source.Facing.X, Y: source.Facing.Y}
	sine, cosine := math.Sincos(float64(profile.Angle) * math.Pi / 360)
	halfSine, halfCosine := float32(sine), float32(cosine)
	return polarisPushArc{origin: origin, facing: facing, radius: profile.Radius, cosine: halfCosine,
		edges: [2]game.Vec3{
			{X: (facing.X*halfCosine - facing.Y*halfSine) * profile.Radius, Y: (facing.Y*halfCosine + facing.X*halfSine) * profile.Radius},
			{X: (facing.X*halfCosine + facing.Y*halfSine) * profile.Radius, Y: (facing.Y*halfCosine - facing.X*halfSine) * profile.Radius},
		},
	}
}

func (e polarisPushArc) contains(target zone.NPCTarget, spatialRadius float32) bool {
	const maximumHeightDifference = 20
	if !zonegeometry.ContainsSphereStrict(target.Position, e.origin, e.radius+spatialRadius) {
		return false
	}
	delta := target.Position.Sub(e.origin)
	if delta.Z > maximumHeightDifference || delta.Z < -maximumHeightDifference {
		return false
	}
	delta.Z = 0
	distance := delta.Length()
	if distance >= e.radius+target.ActorFootprintRadius {
		return false
	}
	if distance > 0 && (delta.X*e.facing.X+delta.Y*e.facing.Y)/distance > e.cosine {
		return true
	}
	// CircleIntersectsArc tests each radial segment when the center is outside the angle.
	for _, edge := range e.edges {
		if chargeSegmentDistance(game.Vec3{}, edge, delta) < target.ActorFootprintRadius {
			return true
		}
	}
	return false
}

func (e polarisPushArc) damagePercent(position game.Vec3, minimum float32) float32 {
	return minimum + (1-minimum)*(1-min(position.Sub(e.origin).Length()/e.radius, 1))
}
