package raknet103

import (
	"errors"
	"fmt"
	"math"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/zone/geometry"
)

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
