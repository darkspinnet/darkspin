package zone

import (
	zonebarrier "github.com/darkspinnet/darkspin/server/zone/barrier"
	zonehorde "github.com/darkspinnet/darkspin/server/zone/horde"
)

// HordeBarrierState follows the shared horde event. The selected barrier
// placements stay in the world through and between encounters.
func (e *Zone) HordeBarrierState() zonebarrier.State {
	if e == nil || e.info.Horde == nil {
		return zonebarrier.StateInitial
	}
	state := zonebarrier.StateInitial
	for _, snapshot := range e.info.Horde.Snapshots() {
		if snapshot.IsGateActive {
			return zonebarrier.StateClosed
		}
		if snapshot.Phase == zonehorde.PhaseComplete {
			state = zonebarrier.StateOpened
		}
	}
	return state
}
