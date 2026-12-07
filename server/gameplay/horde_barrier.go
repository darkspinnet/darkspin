package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/zone"
	zonebarrier "github.com/darkspinnet/darkspin/server/zone/barrier"
	barrierraknet "github.com/darkspinnet/darkspin/server/zone/barrier/raknet103"
)

func (e *gameplayPeerSession) openCampaignHordeBarriers(plans []zonebarrier.Plan) ([][]byte, error) {
	packets, err := barrierraknet.Open(plans, e.campaignHordeBarrierTime())
	if err != nil {
		return nil, fmt.Errorf("barrierOpen: %w", err)
	}
	return packets, nil
}

func (e *gameplayPeerSession) campaignHordeBarrierTime() uint64 {
	clock := e.campaignClock
	if clock == nil {
		return 0
	}
	elapsed := max(time.Duration(0), clock.now().Sub(clock.sourceStartedAt))
	return clock.sourceTime + uint64(elapsed/time.Millisecond)
}

func campaignClosingHordeBarriers(plans []zonebarrier.Plan, timestamp uint64) ([][]byte, error) {
	if len(plans) == 0 {
		return nil, nil
	}
	packets, err := barrierraknet.Close(plans, timestamp)
	if err != nil {
		return nil, fmt.Errorf("barrierClose: %w", err)
	}
	return packets, nil
}

func marshalCampaignHordeBarriers(campaignZone *zone.Zone) ([][]byte, error) {
	plans := campaignZone.HordeBarrierPlans()
	if len(plans) == 0 {
		return nil, nil
	}
	state := campaignZone.HordeBarrierState()
	packets, err := barrierraknet.Create(plans, state)
	if err != nil {
		return nil, fmt.Errorf("barrierBaseline: %w", err)
	}
	if state != zonebarrier.StateClosed {
		return packets, nil
	}
	statePacket, err := raknet.MarshalApplication(raknet.DirectorStateMessage{
		IsHordeSpawned: true, IsHordeSpawnedPresent: true,
	})
	if err != nil {
		return nil, fmt.Errorf("barrierDirector: %w", err)
	}
	return append(packets, statePacket), nil
}
