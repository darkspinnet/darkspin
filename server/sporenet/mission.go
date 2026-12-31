package sporenet

import (
	"context"
	"fmt"

	"github.com/darkspinnet/darkspin/server/activity"
)

type campaignMissionObserver interface {
	BeginMission(context.Context, activity.MissionStart) (bool, error)
}

func (e *UserManager) ObserveMissionProgress(ctx context.Context, req activity.MissionProgress) error {
	e.mu.RLock()
	observer, isSupported := e.activityObserver.(activity.MissionProgressStore)
	e.mu.RUnlock()
	if !isSupported {
		return nil
	}
	err := observer.RecordMissionProgress(ctx, req)
	if err != nil {
		return fmt.Errorf("progressObserve: %w", err)
	}
	return nil
}

// ObserveCampaignMissionStart forwards accepted gameplay participation to the
// optional metrics owner. The metrics store verifies the current account state.
func (e *UserManager) ObserveCampaignMissionStart(ctx context.Context, req activity.MissionStart) (bool, error) {
	if e == nil {
		return false, nil
	}
	e.mu.RLock()
	observer := e.activityObserver
	e.mu.RUnlock()
	missionObserver, isSupported := observer.(campaignMissionObserver)
	if !isSupported {
		return false, nil
	}
	isBest, err := missionObserver.BeginMission(ctx, req)
	if err != nil {
		return false, fmt.Errorf("missionBegin: %w", err)
	}
	return isBest, nil
}
