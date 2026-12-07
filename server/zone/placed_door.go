package zone

import (
	"fmt"
	"sort"

	"github.com/darkspinnet/darkspin/server/game"
	zoneprojection "github.com/darkspinnet/darkspin/server/zone/projection"
)

func (e *Zone) DispatchPlacedDoorEvent(eventHash uint32, timestamp uint64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.applyPlacedDoorEventLocked(eventHash, timestamp)
}

func (e *Zone) applyPlacedDoorEventLocked(eventHash uint32, timestamp uint64) {
	if e.state != StateActive {
		return
	}
	for _, door := range e.info.DirectorDefinition.PlacedDoorEvents(eventHash) {
		isClosed, isKnown := e.placedDoorStates[door.MarkerID]
		if isKnown && isClosed == door.IsClosed {
			continue
		}
		e.setPlacedDoorStateLocked(door)
		e.projection.PublishPlacedDoor(zoneprojection.PlacedDoor{State: door, Timestamp: timestamp})
	}
}

func (e *Zone) setPlacedDoorStateLocked(door game.CampaignPlacedDoorState) {
	if e.placedDoorStates == nil {
		e.placedDoorStates = make(map[uint32]bool)
	}
	e.placedDoorStates[door.MarkerID] = door.IsClosed
	e.info.Navigation.SetObstacleEnabled(door.MarkerID, door.IsClosed)
}

func (e *Zone) restorePlacedDoors(doors []game.CampaignPlacedDoorState) error {
	for _, door := range doors {
		_, isDuplicate := e.placedDoorStates[door.MarkerID]
		if isDuplicate || !e.info.DirectorDefinition.IsPlacedDoor(door.MarkerID) {
			return fmt.Errorf("placedDoor[%d]: invalid marker", door.MarkerID)
		}
		e.setPlacedDoorStateLocked(door)
	}
	return nil
}

func (e *Zone) PlacedDoorStates() []game.CampaignPlacedDoorState {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.placedDoorStatesLocked()
}

func (e *Zone) placedDoorStatesLocked() []game.CampaignPlacedDoorState {
	if len(e.placedDoorStates) == 0 {
		return nil
	}
	doors := make([]game.CampaignPlacedDoorState, 0, len(e.placedDoorStates))
	for markerID, isClosed := range e.placedDoorStates {
		doors = append(doors, game.CampaignPlacedDoorState{MarkerID: markerID, IsClosed: isClosed})
	}
	sort.Slice(doors, func(i, j int) bool { return doors[i].MarkerID < doors[j].MarkerID })
	return doors
}
