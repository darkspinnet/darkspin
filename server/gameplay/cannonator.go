package gameplay

import (
	"fmt"
	"time"

	zone "github.com/darkspinnet/darkspin/server/zone"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const cannonatorRangedDistance = 8

func isCannonatorMeleeFallback(actor zonenpc.Snapshot, target zone.NPCTarget, at time.Time) bool {
	// Both build-103 Distance conditions are inclusive. At eight, melee
	// can win only after the earlier projectile gambit is unavailable.
	return at.Before(actor.CannonatorShotReadyAt()) &&
		campaignNPCSurfaceDistance(actor.Plan, target.Position, target.ActorFootprintRadius) <= cannonatorRangedDistance
}

func (e campaignNPCProjectileSchedule) retryCannonatorPhase(delay time.Duration) error {
	e.nextDelay = delay
	err := scheduleNPCProducer(e.runtime.registry, e.packet, delay, e.resumeCannonatorPhase)
	if err != nil {
		return fmt.Errorf("cannonatorSchedule: %w", err)
	}
	return nil
}

func (e campaignNPCProjectileSchedule) resumeCannonatorPhase() ([][]byte, error) {
	packets, err := e.resumeZelem(e.timestamp + uint64(e.nextDelay/time.Millisecond))
	if err != nil {
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.sourceObjectID, e.plan.ActionGeneration)
		return nil, fmt.Errorf("cannonatorResume: %w", err)
	}
	return packets, nil
}

func (e campaignNPCAttackRequest) retryCannonatorMelee(actor zonenpc.Snapshot, target zone.NPCTarget, at time.Time) error {
	retryAt := actor.CannonatorMeleeReadyAt()
	shotReadyAt := actor.CannonatorShotReadyAt()
	if shotReadyAt.Before(retryAt) && campaignNPCSurfaceDistance(actor.Plan, target.Position, target.ActorFootprintRadius) >= cannonatorRangedDistance {
		retryAt = shotReadyAt
	}
	schedule := campaignNPCProjectileSchedule{
		runtime: e.runtime, packet: e.packet, sessionKey: e.sessionKey, generation: e.generation,
		sourceObjectID: e.objectID, timestamp: e.timestamp, kind: campaignNPCProjectileZelem,
		plan: zonenpc.AttackPlan{ActionGeneration: actor.ActionGeneration},
	}
	err := schedule.retryCannonatorPhase(retryAt.Sub(at))
	if err != nil {
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.objectID, actor.ActionGeneration)
		return fmt.Errorf("cannonatorMeleeWait: %w", err)
	}
	return nil
}
