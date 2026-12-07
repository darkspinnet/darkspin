package raknet103

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/sim"
)

func (e *BurstRun) HomingShotSnapshot(index int, now time.Time) ProjectileSnapshot {
	if e == nil || e.behavior == nil || now.IsZero() || now.Before(e.startedAt) {
		return ProjectileSnapshot{}
	}
	shot := e.behavior.HomingShotSnapshot(index, now.Sub(e.startedAt))
	if !shot.IsActive {
		return ProjectileSnapshot{}
	}
	return ProjectileSnapshot{
		ObjectID: e.projectileObjectIDs[index], SourceObjectID: e.sourceObjectID,
		TargetObjectID: e.targetObjectIDs[index], Position: shot.Position, IsActive: true,
	}
}

func (e *BurstRun) SetDeferredHomingShotTarget(index int, targetObjectID uint32, target sim.Position) ([]byte, error) {
	if e == nil || index < 0 || index >= len(e.deferredHomingTargetIDs) {
		return nil, errors.New("deferred burst target unavailable")
	}
	var packet []byte
	if e.deferredHomingTargetIDs[index] != targetObjectID {
		var err error
		packet, err = marshalHomingTargetUpdate(e.projectileObjectIDs[index], targetObjectID, target)
		if err != nil {
			return nil, fmt.Errorf("burstHomingTarget: %w", err)
		}
		e.deferredHomingTargetIDs[index] = targetObjectID
	}
	e.targetObjectIDs[index] = targetObjectID
	return packet, nil
}

// SampleHomingShot returns swept travel before steering toward the next target sample.
func (e *BurstRun) SampleHomingShot(index int, now time.Time, target sim.Position, isTargetValid bool) (ProjectileSnapshot, []sim.ProjectileMotionSegment, error) {
	if e == nil || e.behavior == nil || now.IsZero() || now.Before(e.startedAt) {
		return ProjectileSnapshot{}, nil, errors.New("invalid homing burst clock")
	}
	shot, segments, err := e.behavior.SampleHomingShot(index, now.Sub(e.startedAt), target, isTargetValid)
	if err != nil {
		return ProjectileSnapshot{}, nil, fmt.Errorf("homingSample: %w", err)
	}
	duration := time.Duration(0)
	speed := e.ability.Speed * shot.SpeedScale
	if speed > 0 && shot.RemainingDistance > 0 {
		duration = time.Duration(float64(shot.RemainingDistance) / float64(speed) * float64(time.Second))
	}
	targetObjectID := uint32(0)
	if shot.IsTargetValid {
		targetObjectID = e.targetObjectIDs[index]
	}
	return ProjectileSnapshot{
		ObjectID: e.projectileObjectIDs[index], SourceObjectID: e.sourceObjectID, TargetObjectID: targetObjectID,
		AbilityName: e.ability.Name, ProjectileNoun: e.ability.ProjectileNoun,
		Position: shot.Position, Direction: shot.Direction, TargetPosition: shot.TargetPosition,
		Speed: speed, RemainingDistance: shot.RemainingDistance, RemainingFlightDuration: duration, IsActive: shot.IsActive,
	}, segments, nil
}

func (e *BurstRun) SetSpeedScale(objectID uint32, now time.Time, scale float32) bool {
	if e == nil || e.behavior == nil {
		return false
	}
	for index, projectileID := range e.projectileObjectIDs {
		if projectileID == objectID {
			return e.behavior.SetShotSpeed(index, now.Sub(e.startedAt), scale)
		}
	}
	return false
}

func (e *BurstRun) RemainingFlightDelay(index int, now time.Time, deadline time.Duration) time.Duration {
	if e == nil || e.behavior == nil {
		return 0
	}
	return e.behavior.RemainingShotDelay(index, now.Sub(e.startedAt), deadline)
}
