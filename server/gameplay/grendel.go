package gameplay

import (
	"fmt"
	"time"
)

type campaignGrendelRetry struct {
	request          campaignNPCAttackRequest
	actionGeneration uint64
}

func (e campaignNPCAttackRequest) retryGrendelPhase(actionGeneration uint64, delay time.Duration) error {
	e.timestamp += uint64(delay / time.Millisecond)
	step := campaignGrendelRetry{request: e, actionGeneration: actionGeneration}
	err := scheduleNPCProducer(e.runtime.registry, e.packet, delay, step.produce)
	if err != nil {
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.objectID, actionGeneration)
		return fmt.Errorf("grendelSchedule: %w", err)
	}
	return nil
}

func (e campaignGrendelRetry) produce() ([][]byte, error) {
	req := e.request
	req.runtime.registry.mutex.RLock()
	member, isFound := req.runtime.registry.sessions[req.sessionKey]
	isCurrent := isFound && member.isCampaignNPCSourceGenerationActive(req.generation, req.objectID, e.actionGeneration)
	req.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	packets, err := req.produce()
	if err != nil {
		req.runtime.releaseActionGeneration(req.sessionKey, req.generation, req.objectID, e.actionGeneration)
		return packets, fmt.Errorf("grendelResume: %w", err)
	}
	return packets, nil
}
