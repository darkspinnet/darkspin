package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
)

type campaignPullAnimationKey struct {
	world    *zone.Zone
	objectID uint32
}

type campaignPullAnimation struct {
	registry       *gameplaySessionRegistry
	key            campaignPullAnimationKey
	sourceObjectID uint32
	state          uint32
	expiresAt      time.Time
	cancel         raknet.CancelSchedule
}

func (e *gameplaySessionRegistry) startPullAnimationLocked(world *zone.Zone,
	sourceObjectID, objectID uint32, name string, at time.Time, duration time.Duration,
) error {
	if world == nil || objectID == 0 || name == "" || duration <= 0 || e.timer == nil {
		return errors.New("pull animation unavailable")
	}
	key := campaignPullAnimationKey{world: world, objectID: objectID}
	run := &campaignPullAnimation{registry: e, key: key, sourceObjectID: sourceObjectID,
		state: util.HashID(name), expiresAt: at.Add(duration)}
	packet, err := marshalPullAnimation(objectID, run.state)
	if err != nil {
		return fmt.Errorf("pullAnimationCreate: %w", err)
	}
	run.cancel, err = e.timer.Schedule(duration, run.expire)
	if err == nil && run.cancel == nil {
		err = errors.New("pull animation cancellation unavailable")
	}
	if err != nil {
		if run.cancel != nil {
			run.cancel()
		}
		return fmt.Errorf("pullAnimationSchedule: %w", err)
	}
	if previous := e.campaignPullAnimations[key]; previous != nil {
		previous.cancel()
	}
	if e.campaignPullAnimations == nil {
		e.campaignPullAnimations = make(map[campaignPullAnimationKey]*campaignPullAnimation)
	}
	e.campaignPullAnimations[key] = run
	e.queuePullAnimationLocked(world, packet)
	return nil
}

func (e *campaignPullAnimation) expire() {
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	err := e.clearLocked()
	if err != nil && e.registry.logger != nil {
		e.registry.logger.Printf("Pull animation expiry failed object=%d: %v", e.key.objectID, err)
	}
}

func (e *campaignPullAnimation) clearLocked() error {
	if e.registry.campaignPullAnimations[e.key] != e {
		return nil
	}
	packet, err := marshalPullAnimation(e.key.objectID, 0)
	if err != nil {
		return fmt.Errorf("pullAnimationClear: %w", err)
	}
	delete(e.registry.campaignPullAnimations, e.key)
	e.registry.queuePullAnimationLocked(e.key.world, packet)
	return nil
}

func (e *gameplaySessionRegistry) queuePullAnimationLocked(world *zone.Zone, packet []byte) {
	for sessionKey, member := range e.sessions {
		if member.zone == world && !member.isZoneTerminal() {
			member.queueCampaignPackets([][]byte{packet})
			e.sessions[sessionKey] = member
		}
	}
}

func (e *gameplaySessionRegistry) pullAnimationReplay(world *zone.Zone, at time.Time) ([][]byte, error) {
	e.mutex.RLock()
	defer e.mutex.RUnlock()
	var packets [][]byte
	for key, run := range e.campaignPullAnimations {
		if key.world != world || !at.Before(run.expiresAt) {
			continue
		}
		packet, err := marshalPullAnimation(key.objectID, run.state)
		if err != nil {
			return nil, fmt.Errorf("pullAnimationReplay: %w", err)
		}
		packets = append(packets, packet)
	}
	return packets, nil
}

func marshalPullAnimation(objectID, state uint32) ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.ObjectUpdateContractMessage{
		ObjectID: objectID,
		Object:   raknet.ObjectReflection{OverrideMoveIdleAnimationState: &state},
	})
	if err != nil {
		return nil, fmt.Errorf("pullAnimationEncode: %w", err)
	}
	return packet, nil
}
