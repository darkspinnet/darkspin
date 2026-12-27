package raknet103

import (
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	geometryraknet "github.com/darkspinnet/darkspin/server/zone/geometry/raknet103"
)

// RollingGrenade starts or redirects the build 103 type 7 mover on the same object.
func RollingGrenade(id uint32, noun string, origin, direction sim.Position, speed, distance float32, isLaunch bool) ([][]byte, error) {
	facing := positionVector(direction)
	velocity := raknet.Vector3{X: facing.X * speed, Y: facing.Y * speed, Z: facing.Z * speed}
	position := positionVector(origin)
	messages := make([]raknet.ApplicationMessage, 0, 2)
	if isLaunch {
		rotation := geometryraknet.LobRotation(facing)
		messages = append(messages, raknet.ProjectileObjectCreateMessage{
			ObjectID: id, Noun: util.HashID(noun), Position: position, Rotation: rotation, Orientation: geometryraknet.LobOrientation(rotation),
			LinearVelocity: velocity, Scale: 1, MovementType: 7,
		})
	} else {
		messages = append(messages, raknet.ObjectUpdateContractMessage{ObjectID: id, Object: raknet.ObjectReflection{Position: &position, LinearVelocity: &velocity}})
	}
	lastUpdate := int32(1000)
	messages = append(messages, raknet.LocomotionUpdateContractMessage{ObjectID: id, Locomotion: raknet.LocomotionReflection{
		Projectile:       &raknet.ProjectileParameter{Speed: speed, Range: distance, Direction: facing, IsPiercing: true},
		InitialDirection: &facing, ReflectedLastUpdate: &lastUpdate,
	}})
	return marshalApplicationMessages(messages, "rollingGrenade")
}
