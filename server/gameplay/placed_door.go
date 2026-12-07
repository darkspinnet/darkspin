package gameplay

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/zone"
	barrierraknet "github.com/darkspinnet/darkspin/server/zone/barrier/raknet103"
)

func marshalPlacedDoor(door game.CampaignPlacedDoorState, timestamp uint64) ([][]byte, error) {
	packets, err := barrierraknet.SetDoorState(door.MarkerID, door.IsClosed, timestamp)
	if err != nil {
		return nil, fmt.Errorf("placedDoor[%d]: %w", door.MarkerID, err)
	}
	return packets, nil
}

func marshalPlacedDoorStates(world *zone.Zone, timestamp uint64) ([][]byte, error) {
	doors := world.PlacedDoorStates()
	packets := make([][]byte, 0, len(doors)*2)
	for _, door := range doors {
		doorPackets, err := marshalPlacedDoor(door, timestamp)
		if err != nil {
			return nil, fmt.Errorf("placedDoorStates: %w", err)
		}
		packets = append(packets, doorPackets...)
	}
	return packets, nil
}
