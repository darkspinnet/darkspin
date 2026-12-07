package gameplay

import (
	"fmt"
	"time"
)

func (e campaignNPCProjectileSchedule) waitRayKiller(delay time.Duration) error {
	e.nextDelay = delay
	err := scheduleNPCProducer(e.runtime.registry, e.packet, delay, e.retryRayKiller)
	if err != nil {
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.sourceObjectID, e.plan.ActionGeneration)
		return fmt.Errorf("rayKillerWait: %w", err)
	}
	return nil
}

func (e campaignNPCProjectileSchedule) retryRayKiller() ([][]byte, error) {
	packets, err := e.resumeZelem(e.timestamp + uint64(e.nextDelay/time.Millisecond))
	if err != nil {
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.sourceObjectID, e.plan.ActionGeneration)
		return packets, fmt.Errorf("rayKillerResume: %w", err)
	}
	return packets, nil
}
