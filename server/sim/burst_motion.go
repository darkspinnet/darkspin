package sim

import (
	"errors"
	"math"
	"time"
)

func (e *ProjectileBurstBehavior) IsSwept() bool {
	return e != nil && (e.input.IsHoming || e.input.IsSwept)
}

func (e *ProjectileBurstBehavior) shotFlightDuration(index int, elapsed time.Duration) time.Duration {
	shot := e.shots[index]
	return shot.motionElapsed + time.Duration(float64(max(time.Duration(0), elapsed-shot.motionUpdated))*float64(shot.speedScale))
}

// SetShotSpeed retains distance already traveled before applying a field slow.
func (e *ProjectileBurstBehavior) SetShotSpeed(index int, elapsed time.Duration, scale float32) bool {
	if e == nil || e.isCanceled || index < 0 || index >= len(e.shots) || scale <= 0 || math.IsNaN(float64(scale)) || math.IsInf(float64(scale), 0) {
		return false
	}
	shot := &e.shots[index]
	if !shot.isLaunched || shot.isResolved || elapsed < shot.motionUpdated {
		return false
	}
	if e.IsSwept() {
		e.advanceSweptShot(index, elapsed)
	}
	shot.motionElapsed = e.shotFlightDuration(index, elapsed)
	shot.motionUpdated = elapsed
	shot.speedScale = scale
	return true
}

// sweptShotSnapshot projects from the last retained bend without changing it.
func (e *ProjectileBurstBehavior) sweptShotSnapshot(index int, elapsed time.Duration) ProjectileBurstShotSnapshot {
	shot := e.shots[index]
	duration := e.shotFlightDuration(index, elapsed) - shot.motionElapsed
	distance := min(max(float32(0), e.input.ProjectileDistance-shot.motionDistance), shot.motionSpeed*float32(duration.Seconds()))
	return ProjectileBurstShotSnapshot{
		Index: index, Position: addPosition(shot.motionPosition, scalePosition(shot.motionDirection, distance)),
		Direction: shot.motionDirection, TargetPosition: shot.targetPosition,
		RemainingDistance: max(float32(0), e.input.ProjectileDistance-shot.motionDistance-distance),
		SpeedScale:        shot.speedScale * shot.motionSpeed / e.input.ProjectileSpeed, IsGravityDeflected: shot.isGravityDeflected,
		IsTargetValid: shot.isTargetValid, IsActive: shot.isLaunched && !shot.isResolved,
	}
}

func (e *ProjectileBurstBehavior) advanceSweptShot(index int, elapsed time.Duration) {
	shot := &e.shots[index]
	snapshot := e.sweptShotSnapshot(index, elapsed)
	distance := max(float32(0), e.input.ProjectileDistance-shot.motionDistance-snapshot.RemainingDistance)
	if distance > 0 {
		shot.motionSegments = append(shot.motionSegments, ProjectileMotionSegment{
			Position: shot.motionPosition, Direction: shot.motionDirection, Distance: distance,
			Speed: shot.motionSpeed * shot.speedScale,
		})
	}
	shot.motionPosition = snapshot.Position
	shot.motionDistance += distance
	shot.motionElapsed = e.shotFlightDuration(index, elapsed)
	shot.motionUpdated = elapsed
}

func (e *ProjectileBurstBehavior) HomingShotSnapshot(index int, elapsed time.Duration) ProjectileBurstShotSnapshot {
	if e == nil || e.isCanceled || !e.input.IsHoming || index < 0 || index >= len(e.shots) ||
		!e.shots[index].isLaunched || e.shots[index].isResolved {
		return ProjectileBurstShotSnapshot{}
	}
	return e.sweptShotSnapshot(index, elapsed)
}

// SampleSweptShot retains elapsed travel before steering the next interval.
func (e *ProjectileBurstBehavior) SampleSweptShot(index int, elapsed time.Duration, target Position, isTargetValid bool) (ProjectileBurstShotSnapshot, []ProjectileMotionSegment, error) {
	if !e.IsSwept() || e.isCanceled || index < 0 || index >= len(e.shots) || (isTargetValid && !isFinitePosition(target)) {
		return ProjectileBurstShotSnapshot{}, nil, errors.New("invalid swept burst sample")
	}
	shot := &e.shots[index]
	if !shot.isLaunched || shot.isResolved || elapsed < shot.motionUpdated {
		return ProjectileBurstShotSnapshot{}, nil, errors.New("swept burst unavailable")
	}
	e.advanceSweptShot(index, elapsed)
	isTargetValid = isTargetValid && !shot.isGravityDeflected && e.input.IsHoming
	shot.isTargetValid = isTargetValid
	if isTargetValid && elapsed >= e.input.ShotDelays[index]+e.input.HomingDelay {
		delta := subtractPosition(target, shot.motionPosition)
		length := float32(math.Sqrt(float64(delta.X*delta.X + delta.Y*delta.Y + delta.Z*delta.Z)))
		if length > 0 {
			shot.motionDirection = scalePosition(delta, 1/length)
		}
		shot.targetPosition = target
	}
	segments := shot.motionSegments
	shot.motionSegments = nil
	return e.sweptShotSnapshot(index, elapsed), segments, nil
}

// DeflectShot preserves the incoming segment for the next collision sweep.
func (e *ProjectileBurstBehavior) DeflectShot(index int, elapsed time.Duration, direction Position, speed float32) bool {
	if !e.IsSwept() || e.isCanceled || index < 0 || index >= len(e.shots) ||
		!isFinitePosition(direction) || speed <= 0 || math.IsNaN(float64(speed)) || math.IsInf(float64(speed), 0) {
		return false
	}
	shot := &e.shots[index]
	if !shot.isLaunched || shot.isResolved || elapsed < shot.motionUpdated {
		return false
	}
	e.advanceSweptShot(index, elapsed)
	remaining := e.input.ProjectileDistance - shot.motionDistance
	if remaining <= 0 {
		return false
	}
	shot.motionSpeed = speed / shot.speedScale
	shot.motionDirection = direction
	shot.targetPosition = addPosition(shot.motionPosition, scalePosition(direction, remaining))
	shot.isGravityDeflected = true
	shot.isTargetValid = false
	return true
}

func (e *ProjectileBurstBehavior) RemainingShotDelay(index int, elapsed, deadline time.Duration) time.Duration {
	if e == nil || e.isCanceled || index < 0 || index >= len(e.shots) {
		return 0
	}
	shot := e.shots[index]
	if shot.isResolved || shot.speedScale <= 0 {
		return 0
	}
	remaining := deadline - e.input.ShotDelays[index] - e.input.AscentDelay - e.shotFlightDuration(index, elapsed)
	return time.Duration(float64(max(time.Duration(0), remaining)) / float64(shot.speedScale))
}
