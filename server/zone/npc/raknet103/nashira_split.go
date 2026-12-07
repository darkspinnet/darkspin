package raknet103

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

func NashiraSplitBurst(objectID uint32) ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.ObjectEffectMessage{
		ObjectID: objectID, Asset: util.HashID("shadow_boss_duplicate_effect.ServerEventDef"),
	})
	if err != nil {
		return nil, fmt.Errorf("splitBurstMarshal: %w", err)
	}
	return packet, nil
}

func NashiraSplitShader(objectID uint32, slot uint8) ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
		ObjectID: objectID, Slot: slot, Asset: util.HashID(zonenpc.NashiraSplitShader),
		IsForceAttached: true,
	})
	if err != nil {
		return nil, fmt.Errorf("splitShaderMarshal: %w", err)
	}
	return packet, nil
}
