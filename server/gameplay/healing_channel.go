package gameplay

import (
	"fmt"

	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
)

func (e campaignAbilityCommandRuntime) interruptHealingForBasic(req campaignCharacterAbilityRequest) ([][]byte, error) {
	key := req.packet.Address.String()
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	member, isFound := e.registry.sessions[key]
	if !isFound || member.generation != req.commandSession.generation ||
		member.deployedObjectID != req.command.Common.ObjectID || member.heroHealingTicks != req.commandSession.heroHealingTicks {
		return nil, nil
	}
	run := member.heroHealingTicks
	packets, err := run.interruptionPacketsAt(req.packet.SourceTime)
	if err != nil {
		return nil, fmt.Errorf("healingInterrupt: %w", err)
	}
	run.Stop()
	member.heroHealingTicks = nil
	member.resetAbilityRelease()
	e.registry.sessions[key] = member
	e.registry.commitChannelRemovalsLocked()
	return packets, nil
}

func (e *heroHealingTicksRun) interruptionPacketsAt(timestamp uint64) ([][]byte, error) {
	if e == nil || !e.isChanneled {
		return nil, nil
	}
	packets := make([][]byte, 0, 4)
	e.retireEffects()
	resetPacket, err := abilityraknet.AnimationReset(e.sourceObjectID, timestamp)
	if err != nil {
		return nil, fmt.Errorf("healingAnimationStop: %w", err)
	}
	packets = append(packets, resetPacket)
	if len(e.releasePacket) != 0 {
		packets = append(packets, e.releasePacket)
	}
	return packets, nil
}
