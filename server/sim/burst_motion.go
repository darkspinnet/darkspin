package sim

import (
	"errors"
	"math"
	"time"
)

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
	if e.input.IsHoming {
		e.advanceHomingShot(index, elapsed)
	}
	shot.motionElapsed = e.shotFlightDuration(index, elapsed)
	shot.motionUpdated = elapsed
	shot.speedScale = scale
	return true
}

// homingShotSnapshot projects from the last retained bend without changing it.
func (e *ProjectileBurstBehavior) homingShotSnapshot(index int, elapsed time.Duration) ProjectileBurstShotSnapshot {
	shot := e.shots[index]
	duration := e.shotFlightDuration(index, elapsed) - shot.motionElapsed
	distance := min(max(float32(0), e.input.ProjectileDistance-shot.motionDistance), e.input.ProjectileSpeed*float32(duration.Seconds()))
	return ProjectileBurstShotSnapshot{
		Index: index, Position: addPosition(shot.motionPosition, scalePosition(shot.motionDirection, distance)),
		Direction: shot.motionDirection, TargetPosition: shot.targetPosition,
		RemainingDistance: max(float32(0), e.input.ProjectileDistance-shot.motionDistance-distance),
		SpeedScale:        shot.speedScale, IsTargetValid: shot.isTargetValid, IsActive: shot.isLaunched && !shot.isResolved,
	}
}

func (e *ProjectileBurstBehavior) advanceHomingShot(index int, elapsed time.Duration) {
	shot := &e.shots[index]
	snapshot := e.homingShotSnapshot(index, elapsed)
	distance := max(float32(0), e.input.ProjectileDistance-shot.motionDistance-snapshot.RemainingDistance)
	if distance > 0 {
		shot.motionSegments = append(shot.motionSegments, ProjectileMotionSegment{
			Position: shot.motionPosition, Direction: shot.motionDirection, Distance: distance,
			Speed: e.input.ProjectileSpeed * shot.speedScale,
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
	return e.homingShotSnapshot(index, elapsed)
}

// SampleHomingShot retains elapsed travel before steering the next interval.
func (e *ProjectileBurstBehavior) SampleHomingShot(index int, elapsed time.Duration, target Position, isTargetValid bool) (ProjectileBurstShotSnapshot, []ProjectileMotionSegment, error) {
	if e == nil || e.isCanceled || !e.input.IsHoming || index < 0 || index >= len(e.shots) || (isTargetValid && !isFinitePosition(target)) {
		return ProjectileBurstShotSnapshot{}, nil, errors.New("invalid homing burst sample")
	}
	shot := &e.shots[index]
	if !shot.isLaunched || shot.isResolved || elapsed < shot.motionUpdated {
		return ProjectileBurstShotSnapshot{}, nil, errors.New("homing burst unavailable")
	}
	e.advanceHomingShot(index, elapsed)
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
	return e.homingShotSnapshot(index, elapsed), segments, nil
}

func (e *ProjectileBurstBehavior) RemainingShotDelay(index int, elapsed, deadline time.Duration) time.Duration {
	if e == nil || e.isCanceled || index < 0 || index >= len(e.shots) {
		return 0
	}
	shot := e.shots[index]
	if shot.isResolved || shot.speedScale <= 0 {
		return 0
	}
	remaining := deadline - e.input.ShotDelays[index] - e.shotFlightDuration(index, elapsed)
	return time.Duration(float64(max(time.Duration(0), remaining)) / float64(shot.speedScale))
}
