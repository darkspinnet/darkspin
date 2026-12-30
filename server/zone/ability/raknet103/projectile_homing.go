package raknet103

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
)

func (e *poisonCloudOutbox) launchDeferredHoming(
	ctx context.Context, meta sim.EventMeta, intent sim.ProjectileLaunchIntent,
) error {
	// Build 103 A2EBA0 selects mover 3 even while the validator has no
	// target. The locomotion reflection alone leaves the shot ballistic.
	movementType := uint8(3)
	packet, err := raknet.MarshalApplication(raknet.ObjectUpdateContractMessage{
		ObjectID: e.deferredHomingObjectID,
		Object:   raknet.ObjectReflection{MovementType: &movementType},
	})
	if err != nil {
		return fmt.Errorf("deferredHomingMover: %w", err)
	}
	err = e.Encode(ctx, meta, intent)
	if err != nil {
		return fmt.Errorf("deferredHomingLaunch: %w", err)
	}
	e.Append(packet)
	return nil
}

// SteerHomingTarget preserves travelled segments before changing direction.
// The native projectile already tracks this target; collision must follow the
// same moving target rather than resolve its entire launch ray on a fixed timer.
func (e *ProjectileRun) SteerHomingTarget(now time.Time, target sim.Position) error {
	if e == nil || now.IsZero() {
		return errors.New("homing clock unavailable")
	}
	for _, coordinate := range []float32{target.X, target.Y, target.Z} {
		if math.IsNaN(float64(coordinate)) || math.IsInf(float64(coordinate), 0) {
			return errors.New("homing target is nonfinite")
		}
	}
	e.motionMutex.Lock()
	defer e.motionMutex.Unlock()
	if !e.isCollisionSampled || !e.isHoming || e.isFinished || e.isGravityDeflected ||
		now.Before(e.launchAt.Add(e.homingDelay)) || now.Before(e.frozenUntil) {
		return nil
	}
	e.advanceMotionLocked(now)
	e.steerHomingLocked(target)
	return nil
}

func (e *ProjectileRun) steerHomingLocked(target sim.Position) {
	delta := sim.Position{X: target.X - e.motionPosition.X, Y: target.Y - e.motionPosition.Y, Z: target.Z - e.motionPosition.Z}
	length := float32(math.Sqrt(float64(delta.X*delta.X + delta.Y*delta.Y + delta.Z*delta.Z)))
	if length > 0 {
		e.direction = sim.Position{X: delta.X / length, Y: delta.Y / length, Z: delta.Z / length}
	}
	e.targetPosition = target
}

// A build-103 homing mover can retain target zero and move ballistically
// until the validator supplies a live target. Update the native target field
// only on an identity change, without resetting its travel or mover type.
func (e *ProjectileRun) SetDeferredHomingTarget(now time.Time, objectID uint32, target sim.Position) ([]byte, error) {
	if e == nil || e.outbox.deferredHomingObjectID == 0 || now.IsZero() {
		return nil, errors.New("deferred homing target unavailable")
	}
	e.motionMutex.Lock()
	defer e.motionMutex.Unlock()
	validationAt := e.launchAt
	if !e.isHomingBlaster() {
		validationAt = validationAt.Add(e.homingDelay)
	}
	if !e.isHoming || !e.isCollisionSampled || e.isFinished || e.isGravityDeflected ||
		now.Before(validationAt) || now.Before(e.frozenUntil) {
		return nil, nil
	}
	e.advanceMotionLocked(now)
	if e.motionRemaining <= 0 {
		return nil, nil
	}
	var packet []byte
	if e.retargetID != objectID {
		var err error
		packet, err = marshalHomingTargetUpdate(e.objectID, objectID, target)
		if err != nil {
			return nil, fmt.Errorf("deferredHomingTarget: %w", err)
		}
		e.retargetID = objectID
	}
	e.targetObjectID = objectID
	if objectID != 0 {
		e.targetPosition = target
		if e.homingMotion == nil && !e.isHomingBlaster() {
			// Native A30450 defaults to pi radians per second when no
			// turn rate is authored on the projectile.
			e.homingMotion = &homingMotion{turnRate: math.Pi}
		}
	}
	e.checkpointHomingMotionLocked()
	return packet, nil
}

func (e *ProjectileRun) isHomingBlaster() bool {
	return e.homingDelay > 0 && e.ability.Name == "ZelemBasicRangedHomingProjectile"
}

func (e *ProjectileRun) isBlasterTracking() bool {
	return e.isHomingBlaster() && e.retargetID != 0 && !e.isGravityDeflected
}

// Build 103 A3069D counts the delay only with a target, alternating
// straight flight and a pause before locking the next heading.
func (e *ProjectileRun) advanceBlasterLocked(start, now time.Time) {
	for start.Before(now) && e.motionRemaining > 0 {
		isPaused := e.blasterPhase >= e.homingDelay
		step := min(now.Sub(start), e.homingDelay-e.blasterPhase%e.homingDelay)
		end := start.Add(step)
		if isPaused {
			e.motionUpdated = end
		} else {
			e.advanceLinearLocked(start, end)
		}
		e.blasterPhase += step
		if e.blasterPhase == 2*e.homingDelay {
			e.blasterPhase = 0
			e.steerHomingLocked(e.targetPosition)
		}
		start = end
	}
}

func marshalHomingTargetUpdate(objectID, targetObjectID uint32, target sim.Position) ([]byte, error) {
	position := raknet.Vector3(target)
	packet, err := raknet.MarshalApplication(raknet.LocomotionUpdateContractMessage{
		ObjectID: objectID,
		Locomotion: raknet.LocomotionReflection{
			TargetObjectID: &targetObjectID, TargetPosition: &position,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("homingTargetMarshal: %w", err)
	}
	return packet, nil
}

func marshalDeferredHomingMotion(objectID uint32, intent sim.ProjectileMotionIntent) ([]byte, error) {
	targetID := uint32(0)
	direction := raknet.Vector3(intent.Direction)
	lastUpdate := int32(1000)
	packet, err := raknet.MarshalApplication(raknet.LocomotionUpdateContractMessage{
		ObjectID: objectID,
		Locomotion: raknet.LocomotionReflection{
			Projectile: &raknet.ProjectileParameter{
				Speed: intent.Speed, Acceleration: intent.Acceleration, Range: intent.Distance,
				Direction: direction, Flags: 1, HomingDelay: float32(intent.HomingDelay.Seconds()),
			},
			TargetObjectID: &targetID, InitialDirection: &direction, ReflectedLastUpdate: &lastUpdate,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("deferredHomingMarshal: %w", err)
	}
	return packet, nil
}
