package raknet103

import (
	"errors"
	"fmt"
	"math"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/zone/geometry"
)

// LobRotation converts build 103's horizontal launch direction into create-packet Euler degrees.
func LobRotation(direction raknet.Vector3) raknet.Vector3 {
	if direction.X == 0 && direction.Y == 0 {
		return raknet.Vector3{}
	}
	return raknet.Vector3{Z: float32(math.Atan2(-float64(direction.X), float64(direction.Y)) * 180 / math.Pi)}
}

// LobOrientation matches the reflected quaternion to the launch yaw.
func LobOrientation(rotation raknet.Vector3) raknet.Quaternion {
	sine, cosine := math.Sincos(float64(rotation.Z) * math.Pi / 360)
	return raknet.Quaternion{Z: float32(sine), W: float32(cosine)}
}

// CreateRotation converts a world orientation into the create message's Euler degrees.
func CreateRotation(orientation raknet.Quaternion) (raknet.Vector3, error) {
	unit, err := unitOrientation(orientation)
	if err != nil {
		return raknet.Vector3{}, fmt.Errorf("createOrientation: %w", err)
	}
	x, y, z, w := float64(unit.X), float64(unit.Y), float64(unit.Z), float64(unit.W)
	return raknet.Vector3{
		X: float32(math.Atan2(2*(w*x+y*z), 1-2*(x*x+y*y)) * 180 / math.Pi),
		Y: float32(math.Asin(max(-1, min(1, 2*(w*y-z*x)))) * 180 / math.Pi),
		Z: float32(math.Atan2(2*(w*z+x*y), 1-2*(y*y+z*z)) * 180 / math.Pi),
	}, nil
}

func Distance(start raknet.Vector3, end raknet.Vector3) float32 {
	return geometry.Distance(game.Vec3(start), game.Vec3(end))
}

func Direction(start raknet.Vector3, end raknet.Vector3) raknet.Vector3 {
	return raknet.Vector3(geometry.Direction(game.Vec3(start), game.Vec3(end)))
}

func Forward(orientation raknet.Quaternion) (raknet.Vector3, error) {
	orientation, err := unitOrientation(orientation)
	if err != nil {
		return raknet.Vector3{}, fmt.Errorf("forwardOrientation: %w", err)
	}
	x, y, z, w := orientation.X, orientation.Y, orientation.Z, orientation.W
	return raknet.Vector3{
		X: 2 * (x*y - w*z),
		Y: 1 - 2*(x*x+z*z),
		Z: 2 * (y*z + w*x),
	}, nil
}

func RotateVector(orientation raknet.Quaternion, vector game.Vec3) (game.Vec3, error) {
	orientation, err := unitOrientation(orientation)
	if err != nil {
		return game.Vec3{}, fmt.Errorf("rotateOrientation: %w", err)
	}
	x, y, z, w := orientation.X, orientation.Y, orientation.Z, orientation.W
	return game.Vec3{
		X: (1-2*(y*y+z*z))*vector.X + 2*(x*y-w*z)*vector.Y + 2*(x*z+w*y)*vector.Z,
		Y: 2*(x*y+w*z)*vector.X + (1-2*(x*x+z*z))*vector.Y + 2*(y*z-w*x)*vector.Z,
		Z: 2*(x*z-w*y)*vector.X + 2*(y*z+w*x)*vector.Y + (1-2*(x*x+y*y))*vector.Z,
	}, nil
}

func unitOrientation(orientation raknet.Quaternion) (raknet.Quaternion, error) {
	lengthSquared := orientation.X*orientation.X + orientation.Y*orientation.Y +
		orientation.Z*orientation.Z + orientation.W*orientation.W
	if math.IsNaN(float64(lengthSquared)) || math.IsInf(float64(lengthSquared), 0) ||
		lengthSquared <= 0 {
		return raknet.Quaternion{}, errors.New("invalid orientation")
	}
	length := float32(math.Sqrt(float64(lengthSquared)))
	return raknet.Quaternion{
		X: orientation.X / length, Y: orientation.Y / length,
		Z: orientation.Z / length, W: orientation.W / length,
	}, nil
}
