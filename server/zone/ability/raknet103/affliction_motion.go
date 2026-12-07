package raknet103

import (
	"time"

	"github.com/darkspinnet/darkspin/server/sim"
)

// afflictionMotion is a semantic checkpoint, never a diagnostic-read checkpoint.
// Projection uses the existing collision tick as a maximum numerical step; it
// does not claim to reproduce a particular client's variable frame schedule.
type afflictionMotion struct {
	at        time.Time
	position  sim.Position
	direction sim.Position
	speed     float32
	remaining float32
	turnRate  float32
}

func (e *ProjectileRun) checkpointAfflictionMotionLocked() {
	if e.afflictionMotion == nil {
		return
	}
	e.afflictionMotion.at = e.motionUpdated
	e.afflictionMotion.position = e.motionPosition
	e.afflictionMotion.direction = e.direction
	e.afflictionMotion.speed = e.speed
	e.afflictionMotion.remaining = e.motionRemaining
}

func (e *ProjectileRun) advanceAfflictionMotionLocked(now time.Time) {
	state := *e.afflictionMotion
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
			direction = afflictionDirection(direction, delta, state.speed*scale,
				float64(state.turnRate)*duration.Seconds())
		}
		distance := (state.speed*seconds + 0.5*e.acceleration*seconds*seconds) * scale
		distance = min(state.remaining, max(float32(0), distance))
		if e.isCollisionSampled && distance > 0 && state.at.Add(duration).After(previousAt) {
			e.appendAfflictionSegmentLocked(state, direction, duration, distance, previousAt, scale)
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

func (e *ProjectileRun) appendAfflictionSegmentLocked(
	state afflictionMotion, direction sim.Position, duration time.Duration,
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
		IsGroundCollisionIgnored: true,
	})
}
