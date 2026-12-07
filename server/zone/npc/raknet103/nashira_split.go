package raknet103

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const nashiraSplitShaderSlot = 17

func NashiraSplitBurst(objectID uint32) ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.ObjectEffectMessage{
		ObjectID: objectID, Asset: util.HashID("shadow_boss_duplicate_effect.ServerEventDef"),
	})
	if err != nil {
		return nil, fmt.Errorf("splitBurstMarshal: %w", err)
	}
	return packet, nil
}

func NashiraSplitShader(objectID uint32, isRemovalRequested bool) ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
		ObjectID: objectID, Slot: nashiraSplitShaderSlot, Asset: util.HashID(zonenpc.NashiraSplitShader),
		IsForceAttached: !isRemovalRequested, IsRemovalRequested: isRemovalRequested, IsHardStop: isRemovalRequested,
	})
	if err != nil {
		return nil, fmt.Errorf("splitShaderMarshal: %w", err)
	}
	return packet, nil
}
