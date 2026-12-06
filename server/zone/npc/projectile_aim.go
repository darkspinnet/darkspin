package npc

import (
	"math"

	"github.com/darkspinnet/darkspin/server/game"
)

// PredictFacingProjectileTarget follows build-103 TargetUtils chunk 406,
// InterceptPointMaxAngle. Its angular limit is relative to the actor's heading,
// and its clamped direction rotates about world Z rather than the target ray.
func PredictFacingProjectileTarget(
	sourcePosition game.Vec3, sourceFacing game.Vec3,
	targetPosition game.Vec3, targetVelocity game.Vec3,
	projectileSpeed float32, maximumLeadAngle float32,
) game.Vec3 {
	facingLength := sourceFacing.Length()
	if facingLength <= 0 || projectileSpeed <= 0 || maximumLeadAngle < 0 {
		return targetPosition
	}
	sourceFacing = sourceFacing.Scale(1 / facingLength)
	maximumAngle := maximumLeadAngle * math.Pi / 180
	intercept, isFound := facingProjectileIntercept(sourcePosition, targetPosition, targetVelocity, projectileSpeed)
	if !isFound {
		// The authored fallback uses the target's travel side when the
		// interception equation has no solution. Slow targets retain their root.
		if targetVelocity.Length() < 0.1 {
			return targetPosition
		}
		return rotateProjectileAim(sourcePosition, sourceFacing, targetVelocity,
			targetPosition.Length(), maximumAngle)
	}
	interceptDelta := intercept.Sub(sourcePosition)
	distance := interceptDelta.Length()
	if distance <= 0 {
		return targetPosition
	}
	direction := interceptDelta.Scale(1 / distance)
	dot := max(float32(-1), min(float32(1), projectileDot(sourceFacing, direction)))
	angle := float32(math.Acos(float64(dot)))
	if angle <= maximumAngle {
		return intercept
	}
	// The script passes six coordinates to Vector.len, whose three-argument
	// implementation retains only the intercept's world-position magnitude.
	return rotateProjectileAim(sourcePosition, sourceFacing, direction, intercept.Length(), maximumAngle)
}

func facingProjectileIntercept(
	sourcePosition game.Vec3, targetPosition game.Vec3,
	targetVelocity game.Vec3, projectileSpeed float32,
) (game.Vec3, bool) {
	if targetVelocity.Length() < 0.01 {
		return targetPosition, true
	}
	relative := targetPosition.Sub(sourcePosition)
	quadratic := projectileSpeed*projectileSpeed - projectileDot(targetVelocity, targetVelocity)
	linear := -2 * projectileDot(targetVelocity, relative)
	constant := -projectileDot(relative, relative)
	discriminant := linear*linear - 4*quadratic*constant
	if discriminant < 0 || quadratic == 0 {
		return targetPosition, false
	}
	// Native InterceptPoint selects this one root, including a negative time;
	// substituting the nearest positive root changes its fallback behavior.
	interceptTime := (linear + float32(math.Sqrt(float64(discriminant)))) / (2 * quadratic)
	return targetPosition.Add(targetVelocity.Scale(interceptTime)), true
}

func rotateProjectileAim(
	sourcePosition game.Vec3, sourceFacing game.Vec3, sideDirection game.Vec3,
	distance float32, angle float32,
) game.Vec3 {
	// dot(direction, normalize(cross(facing, worldUp))) chooses the
	// authored clockwise/counterclockwise sign. Normalization keeps its sign.
	if sideDirection.X*sourceFacing.Y-sideDirection.Y*sourceFacing.X > 0 {
		angle = -angle
	}
	sine, cosine := math.Sincos(float64(angle))
	direction := game.Vec3{
		X: sourceFacing.X*float32(cosine) - sourceFacing.Y*float32(sine),
		Y: sourceFacing.X*float32(sine) + sourceFacing.Y*float32(cosine),
		Z: sourceFacing.Z,
	}
	return sourcePosition.Add(direction.Scale(distance))
}
