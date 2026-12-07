package raknet103

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/util"
	zoneeffect "github.com/darkspinnet/darkspin/server/zone/effect"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// BlastopodStance uses the same instance in live transitions and a rejoin.
func BlastopodStance(objectID uint32, timestamp uint64, isDeployed bool) ([]byte, error) {
	instanceID := zoneeffect.BlastopodStanceInstanceID(objectID)
	if !isDeployed {
		packet, err := effectraknet.ModifierDelete(objectID, instanceID)
		if err != nil {
			return nil, fmt.Errorf("blastopodRemove: %w", err)
		}
		return packet, nil
	}
	packet, err := effectraknet.ModifierCreate(effectraknet.ModifierCreateRequest{
		SourceObjectID: objectID, TargetObjectID: objectID,
		ModifierID: util.HashID(zonenpc.BlastopodStanceModifierName), InstanceID: instanceID,
		Timestamp: timestamp, IsIndefinite: true,
	})
	if err != nil {
		return nil, fmt.Errorf("blastopodCreate: %w", err)
	}
	return packet, nil
}
