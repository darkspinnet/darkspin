package game

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/darkspinnet/darkspin/server/util"
)

type campaignPressureTrigger struct {
	marker    CampaignMarkerDefinition
	enterHash uint32
	exitHash  uint32
	isInside  bool
}

func (e CampaignDirector) placedPressureTriggers() ([]campaignPressureTrigger, error) {
	var triggers []campaignPressureTrigger
	for _, marker := range e.selectedDefinitionsByMarkerID {
		if !strings.EqualFold(marker.NounName, "PressureSwitch.Noun") ||
			marker.Teleporter == nil || marker.Teleporter.IsTriggerCreationDeferred {
			continue
		}
		volume := marker.Teleporter.TriggerVolume
		if volume == nil || volume.OnEnterEvent == nil || *volume.OnEnterEvent == "" ||
			volume.OnExitEvent == nil || *volume.OnExitEvent == "" ||
			volume.OnEnterHash != 0xeaaae35b || volume.OnExitHash != 0x1d867609 ||
			volume.TriggerActivationType != uint32(TriggerAnyObject) || volume.TimeToActivate != 0 ||
			volume.IsUsingObjectDimensions || volume.IsKinematic || volume.IsTriggerOnceOnly ||
			volume.IsTriggerIfNotBeaten || volume.IsPersistentTimer {
			continue
		}
		isSphere := volume.Shape == uint32(TriggerSphere) && volume.SphereRadius > 0 &&
			!math.IsInf(float64(volume.SphereRadius), 0)
		isBox := volume.Shape == uint32(TriggerBox) && isFiniteCampaignPosition(volume.BoxDimensions) &&
			volume.BoxDimensions.X > 0 && volume.BoxDimensions.Y > 0 && volume.BoxDimensions.Z > 0
		if (!isSphere && !isBox) || !isFiniteCampaignPosition(volume.Offset) ||
			!isFiniteCampaignPosition(marker.Position) || !isFiniteCampaignPosition(marker.Rotation) {
			return nil, fmt.Errorf("pressureVolume[%d]: invalid", marker.MarkerID)
		}
		triggers = append(triggers, campaignPressureTrigger{marker: marker,
			enterHash: util.HashID(*volume.OnEnterEvent), exitHash: util.HashID(*volume.OnExitEvent)})
	}
	slices.SortFunc(triggers, func(left, right campaignPressureTrigger) int {
		if left.marker.MarkerID < right.marker.MarkerID {
			return -1
		}
		if left.marker.MarkerID > right.marker.MarkerID {
			return 1
		}
		return 0
	})
	return triggers, nil
}

// AdvancePlacedPressureSwitches emits the two native type-2 edges: the first
// player entering (A16163), and the last player leaving (A161FB). The callers
// supply only live players and dispatch changes while holding the zone lock.
func (e *CampaignDirectorSession) AdvancePlacedPressureSwitches(req CampaignTriggerRequest) []uint32 {
	if len(e.pressureTriggers) == 0 {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if req.Elapsed < e.pressureSampledAt {
		return nil
	}
	e.pressureSampledAt = req.Elapsed
	var events []uint32
	for index := range e.pressureTriggers {
		pressure := &e.pressureTriggers[index]
		marker := pressure.marker
		volume := marker.Teleporter.TriggerVolume
		isInside := false
		isCrossed := false
		for _, participant := range req.Participants {
			if campaignVolumeCrossed(volume, marker.Position, marker.Rotation, participant.Position,
				participant.Position, participant.FootprintRadius) {
				isInside = true
				break
			}
			if participant.ObjectID == req.ActorObjectID && !pressure.isInside {
				isCrossed = campaignVolumeCrossed(volume, marker.Position, marker.Rotation, req.Previous,
					req.Current, participant.FootprintRadius)
			}
		}
		if !pressure.isInside && (isInside || isCrossed) {
			events = append(events, pressure.enterHash)
		}
		if !isInside && (pressure.isInside || isCrossed) {
			events = append(events, pressure.exitHash)
		}
		pressure.isInside = isInside
	}
	return events
}
