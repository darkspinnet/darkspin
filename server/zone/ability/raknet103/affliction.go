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

const afflictionNativeTurnRate = float32(6)

type afflictionProjection struct {
	objectID uint32
	targetID uint32
}

func (e *poisonCloudOutbox) launchAffliction(
	ctx context.Context, meta sim.EventMeta, req sim.ProjectileLaunchIntent,
) error {
	// Build 103 A0FBE0/A2EBA0 selects mover 3 for authored kHoming.
	// Projectile parameter reflection alone does not select that mover.
	movementType := uint8(3)
	packet, err := raknet.MarshalApplication(raknet.ObjectUpdateContractMessage{
		ObjectID: e.affliction.objectID,
		Object:   raknet.ObjectReflection{MovementType: &movementType},
	})
	if err != nil {
		return fmt.Errorf("afflictionMover: %w", err)
	}
	err = e.Encode(ctx, meta, req)
	if err != nil {
		return fmt.Errorf("afflictionLaunch: %w", err)
	}
	e.Append(packet)
	return nil
}

func (e *poisonCloudOutbox) moveAffliction(
	ctx context.Context, meta sim.EventMeta, req sim.ProjectileMotionIntent,
) error {
	if ctx == nil {
		return errors.New("nil affliction motion context")
	}
	err := ctx.Err()
	if err != nil {
		return fmt.Errorf("afflictionContext: %w", err)
	}
	if meta.At < 0 {
		return errors.New("negative affliction motion time")
	}
	// NewProjectileRun binds this exact role and object in its validated
	// director. Preserve the generic encoder's role/time boundary here while
	// projecting only this feature's authored native homing parameters.
	if req.Role != poisonCloudProjectileRole || e.affliction.objectID == 0 {
		return errors.New("invalid affliction motion role")
	}
	if req.IsHoming && (req.TargetRole != poisonCloudTargetRole || req.HomingDelay < 0) {
		return errors.New("invalid affliction homing motion")
	}
	direction := raknet.Vector3(req.Direction)
	lastUpdate := int32(1000)
	packet, err := raknet.MarshalApplication(raknet.LocomotionUpdateContractMessage{
		ObjectID: e.affliction.objectID,
		Locomotion: raknet.LocomotionReflection{
			Projectile: &raknet.ProjectileParameter{
				Speed: req.Speed, Acceleration: req.Acceleration,
				Range: req.Distance, Direction: direction,
				Flags: 1, TurnRate: afflictionNativeTurnRate,
				IsGroundCollisionIgnored: true, IsCreatureCollisionIgnored: true,
			},
			TargetObjectID:   &e.affliction.targetID,
			InitialDirection: &direction, ReflectedLastUpdate: &lastUpdate,
		},
	})
	if err != nil {
		return fmt.Errorf("afflictionMotion: %w", err)
	}
	e.Append(packet)
	return nil
}

// RetargetAffliction preserves build 103's authored homing mover and selected
// target. A30450 aims between native object centers, not target roots. The
// server follows its planar turning rule with installed center operands;
// native/server root-ground coordinates and frame cadence remain independent.
func (e *ProjectileRun) RetargetAffliction(now time.Time, targetID uint32, target sim.Position, turnRate float32) ([][]byte, error) {
	if e == nil || now.IsZero() || turnRate <= 0 || math.IsNaN(float64(turnRate)) || math.IsInf(float64(turnRate), 0) {
		return nil, errors.New("invalid affliction steering")
	}
	for _, coordinate := range []float32{target.X, target.Y, target.Z} {
		if math.IsNaN(float64(coordinate)) || math.IsInf(float64(coordinate), 0) {
			return nil, errors.New("nonfinite affliction target")
		}
	}
	e.motionMutex.Lock()
	defer e.motionMutex.Unlock()
	if e.ability.Name != "AfflictionBolt" {
		return nil, errors.New("affliction projectile required")
	}
	if e.outbox == nil || e.outbox.affliction == nil {
		return nil, errors.New("affliction projection missing")
	}
	if now.Before(e.launchAt) || now.Before(e.frozenUntil) || e.isFinished || e.isGravityDeflected ||
		e.behavior == nil || !e.behavior.IsProjectileActive() {
		return nil, nil
	}
	previousAt := e.afflictionTurnAt
	if previousAt.IsZero() {
		previousAt = e.launchAt
	}
	if previousAt.Before(e.frozenUntil) {
		previousAt = e.frozenUntil
	}
	if now.Before(previousAt) {
		return nil, errors.New("affliction clock regressed")
	}
	e.advanceMotionLocked(now)
	if e.motionRemaining <= 0 {
		return nil, nil
	}
	direction := e.direction
	targetObjectID := targetID
	initialDirection := raknet.Vector3(direction)
	lastUpdate := int32(1000)
	locomotionPacket, err := raknet.MarshalApplication(raknet.LocomotionUpdateContractMessage{
		ObjectID: e.objectID,
		Locomotion: raknet.LocomotionReflection{
			Projectile: &raknet.ProjectileParameter{
				Speed: e.speed * e.effectiveSpeedScaleLocked(), Range: e.motionRemaining,
				Direction: initialDirection, Flags: 1, TurnRate: turnRate,
				IsGroundCollisionIgnored: true, IsCreatureCollisionIgnored: true,
			},
			TargetObjectID: &targetObjectID, InitialDirection: &initialDirection, ReflectedLastUpdate: &lastUpdate,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("steeringMarshal: %w", err)
	}
	e.direction = direction
	e.targetObjectID = targetID
	e.outbox.affliction.targetID = targetID
	e.targetPosition = target
	e.afflictionTurnAt = now
	if e.homingMotion == nil {
		e.homingMotion = &homingMotion{}
	}
	e.homingMotion.turnRate = turnRate
	e.checkpointHomingMotionLocked()
	// Steer the existing native mover. Rewriting its position at every sample
	// makes delivery jitter visible as repeated miniature teleports.
	return [][]byte{locomotionPacket}, nil
}
