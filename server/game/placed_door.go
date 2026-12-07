package game

import (
	"fmt"
	"strings"

	"github.com/darkspinnet/darkspin/server/util"
)

type CampaignPlacedDoorState struct {
	MarkerID uint32
	IsClosed bool
}

// These build-103 cover nouns use the native collision and GFX fallback.
func (e CampaignDirector) isPlacedDoorNoun(nounName string) bool {
	switch strings.ToLower(e.Level) {
	case "tnx173_3":
		return strings.EqualFold(nounName, "DEST_prefab_tnx_object_interactivecover.Noun")
	case "test_ai_arena":
		return strings.EqualFold(nounName, "tnx_object_interactivecover.Noun")
	default:
		return false
	}
}

func (e CampaignDirector) IsPlacedDoor(markerID uint32) bool {
	marker, isFound := e.SelectedMarkerDefinition(markerID)
	return isFound && e.isPlacedDoorNoun(marker.NounName)
}

func (e CampaignDirector) PlacedDoorEvents(eventHash uint32) []CampaignPlacedDoorState {
	if eventHash == 0 || !e.IsInitialLayoutSelected {
		return nil
	}
	openHash := util.HashID("OpenDoor")
	closeHash := util.HashID("CloseDoor")
	var doors []CampaignPlacedDoorState
	for _, set := range e.MarkerSets {
		for _, marker := range set.Markers {
			if marker.MarkerID == 0 || marker.EventListener == nil || !e.isPlacedDoorNoun(marker.NounName) {
				continue
			}
			for _, entry := range marker.EventListener.Entries {
				if entry.EventHash != eventHash || (entry.NativeCallbackHash != openHash && entry.NativeCallbackHash != closeHash) {
					continue
				}
				doors = append(doors, CampaignPlacedDoorState{
					MarkerID: marker.MarkerID, IsClosed: entry.NativeCallbackHash == closeHash,
				})
			}
		}
	}
	return doors
}

func (e *CampaignDirectorSession) OccupiedPressureSwitchIDs() []uint32 {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	var markerIDs []uint32
	for _, pressure := range e.pressureTriggers {
		if pressure.isInside {
			markerIDs = append(markerIDs, pressure.marker.MarkerID)
		}
	}
	return markerIDs
}

func (e *CampaignDirectorSession) RestorePressureOccupancy(markerIDs []uint32) error {
	if len(markerIDs) == 0 {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, markerID := range markerIDs {
		isRestored := false
		for index := range e.pressureTriggers {
			pressure := &e.pressureTriggers[index]
			if pressure.marker.MarkerID == markerID && !pressure.isInside {
				pressure.isInside = true
				isRestored = true
				break
			}
		}
		if !isRestored {
			return fmt.Errorf("pressureOccupancy[%d]: invalid marker", markerID)
		}
	}
	return nil
}
