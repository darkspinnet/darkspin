package npc

import (
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
)

// AuraDistance uses the same scaled body as projectile contact.
func (e SpawnPlan) AuraDistance(center game.Vec3) float32 {
	if e.IsFixture {
		return center.Sub(e.Position).Length()
	}
	return e.NPCProfile.ActorFootprint.AuraDistance(center, e.Position, e.InitialObjectScale())
}

// InitialObjectScale keeps actor creation and navigation on the authored footprint.
func (e SpawnPlan) InitialObjectScale() float32 {
	if e.PlacementScale == 0 {
		return 1
	}
	return e.PlacementScale
}

func (e SpawnPlan) SpawnObjectScale() float32 {
	return e.InitialObjectScale()
}

// EliteModifier grants the permanent scale bonus. Build 103 CaptainModifier
// (BB81DBBE) sets scaleBonus to zero.
func (e SpawnPlan) PermanentBodyScale() float32 {
	if !e.IsElite && !e.IsBoss && !e.BossIdentity.HasModifier(EliteModifierName) {
		return 0
	}
	bonus := EliteBonusForType(e.NPCProfile.NPCType).BodyScale
	if e.IsBoss || e.IsCaptain || e.IsArena || !isGroundNavigationBirth(e) || e.NPCProfile.ActorFootprint == nil {
		return bonus
	}

	// Build 103 projects radii above tuning 5 onto the sparse giant layer
	// even when the elite was created at its original size (#334).
	const maxRadius float32 = 1.77
	radius := e.ActorFootprintRadius()
	if radius <= 0 || radius > maxRadius {
		return bonus
	}
	limit := e.InitialObjectScale() * (maxRadius/radius - 1)
	if limit >= bonus {
		return bonus
	}
	return float32(math.Floor(float64(limit)*100)) / 100
}

// BodyScaleAttribute follows build 103 9E2F2F. Ordinary NPCs are exempt from
// the final cap on this attribute, while actors with a base-attribute mirror are capped.
func (e SpawnPlan) BodyScaleAttribute(bonus float32) float32 {
	scale := e.PermanentBodyScale() + bonus
	if e.AttributeMirror.SourceObjectID != 0 {
		return mirrorFinalLimit(scale, int(game.AttributeBodyScale), e.AttributeMirror.Tuning)
	}
	return scale
}

func (e Snapshot) BodyScaleAt(at time.Time) float32 {
	return e.Plan.BodyScaleAttribute(0.1*float32(e.status.oozeGrowthStack) + e.RagetuskEnrage(at).BodyScale())
}

// ReflectedObjectScale follows build 103 9E3351, adding BodyScale to the base model scale.
func (e SpawnPlan) ReflectedObjectScale(bodyScale float32) float32 {
	return e.RuntimeObjectScale() + bodyScale
}

// RuntimeObjectScale adds an optional developer preview to the normal spawn size.
func (e SpawnPlan) RuntimeObjectScale() float32 {
	objectScale := e.SpawnObjectScale()
	if e.ScalePreviewMultiplier > 0 {
		objectScale *= e.ScalePreviewMultiplier
	}
	return objectScale
}
