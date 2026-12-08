package raknet103

import (
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/sim"
)

// homingMotion is a semantic checkpoint, never a diagnostic-read checkpoint.
// Projection uses the existing collision tick as a maximum numerical step; it
// does not claim to reproduce a particular client's variable frame schedule.
type homingMotion struct {
	at        time.Time
	position  sim.Position
	direction sim.Position
	speed     float32
	remaining float32
	turnRate  float32
}

func (e *ProjectileRun) checkpointHomingMotionLocked() {
	if e.homingMotion == nil {
		return
	}
	e.homingMotion.at = e.motionUpdated
	e.homingMotion.position = e.motionPosition
	e.homingMotion.direction = e.direction
	e.homingMotion.speed = e.speed
	e.homingMotion.remaining = e.motionRemaining
}

func (e *ProjectileRun) advanceHomingMotionLocked(now time.Time) {
	state := *e.homingMotion
	if state.at.Before(e.launchAt) {
		state.at = e.launchAt
	}
	if state.at.Before(e.frozenUntil) {
		state.at = e.frozenUntil
	}
	previousAt := e.motionUpdated
	scale := e.effectiveSpeedScaleLocked()
	for state.at.Before(now) && state.remaining > 0 {
		duration := min(ProjectileCollisionTick, now.Sub(state.at))
		seconds := float32(duration.Seconds())
		direction := state.direction
		if e.targetObjectID != 0 {
			delta := sim.Position{
				X: e.targetPosition.X - state.position.X,
				Y: e.targetPosition.Y - state.position.Y,
				Z: e.targetPosition.Z - state.position.Z,
			}
			direction = nativeHomingDirection(direction, delta, state.speed*scale,
				float64(state.turnRate)*duration.Seconds())
		}
		distance := (state.speed*seconds + 0.5*e.acceleration*seconds*seconds) * scale
		distance = min(state.remaining, max(float32(0), distance))
		if e.isCollisionSampled && distance > 0 && state.at.Add(duration).After(previousAt) {
			e.appendHomingSegmentLocked(state, direction, duration, distance, previousAt, scale)
		}
		state.position.X += direction.X * distance
		state.position.Y += direction.Y * distance
		state.position.Z += direction.Z * distance
		state.direction = direction
		state.remaining -= distance
		state.speed += e.acceleration * seconds
		state.at = state.at.Add(duration)
	}
	// Retain only the projected result. A later read starts at the same
	// semantic checkpoint, so a fractional diagnostic sample cannot change
	// the subsequent integration partition or charge elapsed distance twice.
	e.motionPosition = state.position
	e.direction = state.direction
	e.speed = state.speed
	e.motionRemaining = state.remaining
	e.motionUpdated = now
}

func (e *ProjectileRun) appendHomingSegmentLocked(
	state homingMotion, direction sim.Position, duration time.Duration,
	distance float32, previousAt time.Time, scale float32,
) {
	offset := max(time.Duration(0), previousAt.Sub(state.at))
	offset = min(offset, duration)
	seconds := float32(offset.Seconds())
	priorDistance := (state.speed*seconds + 0.5*e.acceleration*seconds*seconds) * scale
	priorDistance = min(distance, max(float32(0), priorDistance))
	distance -= priorDistance
	if distance <= 0 {
		return
	}
	position := sim.Position{
		X: state.position.X + direction.X*priorDistance,
		Y: state.position.Y + direction.Y*priorDistance,
		Z: state.position.Z + direction.Z*priorDistance,
	}
	e.motionSegments = append(e.motionSegments, sim.ProjectileMotionSegment{
		Position: position, Direction: direction, Distance: distance,
		Speed:                    (state.speed + e.acceleration*seconds) * scale,
		Acceleration:             e.acceleration * scale,
		IsGroundCollisionIgnored: e.ability.Name == "AfflictionBolt",
	})
}

// nativeHomingDirection follows build 103 A30450 -> A2E8B0 -> 44BE50.
// The upright projectile basis has positive local-up Z; only that sign enters
// 7B1640's planar signed-angle branch. Native center operands and frame-step
// cadence remain separate from this turning rule.
func nativeHomingDirection(direction, delta sim.Position, speed float32, maximumAngle float64) sim.Position {
	if maximumAngle <= 0 || speed <= 0 {
		return direction
	}
	const epsilon = float64(float32(1e-8))
	targetLength := math.Sqrt(float64(delta.X)*float64(delta.X) +
		float64(delta.Y)*float64(delta.Y) + float64(delta.Z)*float64(delta.Z) + epsilon)
	targetX := float64(delta.X) / targetLength
	targetY := float64(delta.Y) / targetLength
	targetZ := float64(delta.Z) / targetLength
	velocityX := float64(direction.X) * float64(speed)
	velocityY := float64(direction.Y) * float64(speed)
	currentLength := math.Sqrt(velocityX*velocityX + velocityY*velocityY + epsilon)
	currentX := velocityX / currentLength
	currentY := velocityY / currentLength
	planarLength := math.Sqrt(targetX*targetX + targetY*targetY + epsilon)
	desiredX := targetX / planarLength
	desiredY := targetY / planarLength
	dot := currentX*desiredX + currentY*desiredY
	if dot > float64(float32(0.99)) {
		// Native leaves physical Z unchanged inside its planar deadzone too.
		return direction
	}
	angle := math.Acos(max(-1.0, min(1.0, dot)))
	if currentX*desiredY-currentY*desiredX <= 0 {
		angle = float64(float32(2*math.Pi)) - angle
	}
	angle = min(angle, maximumAngle)
	// Preserve the native current x desired axis and zero-axis behavior.
	// Substituting a shortest arc or a fabricated opposite-direction axis
	// changes the authored mover's orbit.
	axisZ := currentX*desiredY - currentY*desiredX
	axisZ /= math.Sqrt(axisZ*axisZ + epsilon)
	quaternionZ := axisZ * math.Sin(angle*0.5)
	quaternionW := math.Cos(angle * 0.5)
	rotationScale := 1 - 2*quaternionZ*quaternionZ
	rotationCross := 2 * quaternionZ * quaternionW
	turnedX := rotationScale*currentX - rotationCross*currentY
	turnedY := rotationCross*currentX + rotationScale*currentY
	length := math.Sqrt(turnedX*turnedX + turnedY*turnedY + targetZ*targetZ + epsilon)
	return sim.Position{
		X: float32(turnedX / length),
		Y: float32(turnedY / length),
		Z: float32(targetZ / length),
	}
}
