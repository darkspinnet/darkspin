package raknet

import (
	"errors"
	"math"
)

// NewForcePhysicsUpdate encodes the actor-world pose used by build103's
// nPhysics.ForceClientUpdate (A00360 -> A1FF90). Velocity is not object scale.
func NewForcePhysicsUpdate(
	objectID uint32, position Vector3, orientation Quaternion, linearVelocity Vector3,
) (ForcePhysicsUpdateMessage, error) {
	if objectID == 0 || !isFinitePhysicsVector(position) || !isFinitePhysicsVector(linearVelocity) ||
		!isFinitePhysicsScalar(orientation.X) || !isFinitePhysicsScalar(orientation.Y) ||
		!isFinitePhysicsScalar(orientation.Z) || !isFinitePhysicsScalar(orientation.W) {
		return ForcePhysicsUpdateMessage{}, errors.New("force physics pose invalid")
	}
	length := math.Sqrt(float64(orientation.X)*float64(orientation.X) +
		float64(orientation.Y)*float64(orientation.Y) + float64(orientation.Z)*float64(orientation.Z) +
		float64(orientation.W)*float64(orientation.W))
	if length == 0 {
		return ForcePhysicsUpdateMessage{}, errors.New("force physics orientation unavailable")
	}
	x, y := float32(float64(orientation.X)/length), float32(float64(orientation.Y)/length)
	z, w := float32(float64(orientation.Z)/length), float32(float64(orientation.W)/length)
	//52E420 stores this quaternion matrix as floats before52E3B0 extracts
	// XYZ radians. Retain its singularity branch; asin alone is insufficient.
	m00 := 1 - 2*(z*z+y*y)
	m01 := 2 * (w*z + y*x)
	m02 := 2 * (z*x - w*y)
	m11 := 1 - 2*(z*z+x*x)
	m12 := 2 * (w*x + z*y)
	m21 := 2 * (z*y - w*x)
	m22 := 1 - 2*(y*y+x*x)
	horizontal := math.Sqrt(float64(m01)*float64(m01) + float64(m00)*float64(m00))
	rotation := Vector3{Y: float32(math.Atan2(-float64(m02), horizontal))}
	if horizontal <= .001 {
		rotation.X = float32(math.Atan2(-float64(m21), float64(m11)))
	} else {
		rotation.X = float32(math.Atan2(float64(m12), float64(m22)))
		rotation.Z = float32(math.Atan2(float64(m01), float64(m00)))
	}
	if !isFinitePhysicsVector(rotation) {
		return ForcePhysicsUpdateMessage{}, errors.New("force physics rotation invalid")
	}
	return ForcePhysicsUpdateMessage{ObjectID: objectID, Position: position,
		Rotation: rotation, LinearVelocity: linearVelocity}, nil
}

func isFinitePhysicsVector(position Vector3) bool {
	return isFinitePhysicsScalar(position.X) && isFinitePhysicsScalar(position.Y) && isFinitePhysicsScalar(position.Z)
}

func isFinitePhysicsScalar(component float32) bool {
	return !math.IsNaN(float64(component)) && !math.IsInf(float64(component), 0)
}
