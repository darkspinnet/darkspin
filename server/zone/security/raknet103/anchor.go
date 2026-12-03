package raknet103

import (
	"errors"
	"fmt"
	"math"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	zonesecurity "github.com/darkspinnet/darkspin/server/zone/security"
)

// Anchor retains the authored teleporter's render model. Native 103
// sub_5057B0 silently skips force-attached effects without a render component;
// SweepingBeamMarker's null model cannot own these persistent effect slots.
func Anchor(objectID uint32, teleport zonesecurity.Teleport) ([]byte, error) {
	return AnchorWithRotation(objectID, teleport, raknet.Vector3{})
}

// AnchorWithRotation preserves the authored placement of campaign portals.
func AnchorWithRotation(objectID uint32, teleport zonesecurity.Teleport, rotation raknet.Vector3) ([]byte, error) {
	packet, err := AnchorWithTransform(objectID, teleport, rotation, 1)
	if err != nil {
		return nil, fmt.Errorf("anchorTransform: %w", err)
	}
	return packet, nil
}

// AnchorWithTransform retains the selected build-103 marker's complete pose.
func AnchorWithTransform(objectID uint32, teleport zonesecurity.Teleport, rotation raknet.Vector3, scale float32) ([]byte, error) {
	// Legacy or constructed routes omit scale; retain their unit baseline.
	if scale == 0 {
		scale = 1
	}
	if objectID == 0 || scale < 0 || math.IsNaN(float64(scale)) || math.IsInf(float64(scale), 0) {
		return nil, errors.New("security anchor object invalid")
	}
	nounName := "SecurityTeleporter.Noun"
	if teleport.IsBoss {
		nounName = "BossSecurityTeleporter.Noun"
	}
	packet, err := raknet.MarshalApplication(raknet.ObjectCreateMessage{
		ObjectID: objectID, Noun: util.HashID(nounName),
		PositionX: teleport.Source.X, PositionY: teleport.Source.Y, PositionZ: teleport.Source.Z,
		Rotation: rotation,
		Scale:    scale, IsCollisionEnabled: false,
	})
	if err != nil {
		return nil, fmt.Errorf("anchorMarshal: %w", err)
	}
	return packet, nil
}
