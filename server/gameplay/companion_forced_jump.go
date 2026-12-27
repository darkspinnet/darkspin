package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/zone"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

type companionJumpLanding struct {
	registry *gameplaySessionRegistry
	world    *zone.Zone
	event    zonenpc.ForcedMovementEvent
	revision uint64
}

// beginCompanionForcedJump runs under the gameplay registry lock. The landing
// publishes only if the same jump still owns the live companion.
func (e campaignNPCActionRuntime) beginCompanionForcedJump(world *zone.Zone,
	plan zonenpc.AttackPlan, destination game.Vec3, timestamp uint64, now time.Time, jump zonenpc.ForcedJumpProfile,
) error {
	if e.registry.timer == nil {
		return errors.New("companion jump timer unavailable")
	}
	travel := forcedMovementTravel(plan.TargetPosition, destination, plan.Profile.ForcedMovementSpeed)
	landing := &companionJumpLanding{registry: e.registry, world: world, event: zonenpc.ForcedMovementEvent{
		Plan: plan, Destination: destination, Timestamp: timestamp + uint64(travel/time.Millisecond), IsLanding: true,
	}}
	cancel, err := e.registry.timer.Schedule(max(time.Millisecond, travel), landing.publish)
	if err != nil {
		if cancel != nil {
			cancel()
		}
		return fmt.Errorf("companionJumpSchedule: %w", err)
	}
	if cancel == nil {
		return errors.New("companion jump cancellation unavailable")
	}
	landing.revision, err = world.Companion().BeginForcedJump(plan.TargetObjectID, game.ForcedTravel{
		Origin: plan.TargetPosition, Destination: destination, StartedAt: now, Duration: travel,
	}, jump.Outro)
	if err != nil {
		cancel()
		return fmt.Errorf("companionJumpBegin: %w", err)
	}
	return nil
}

func (e *companionJumpLanding) publish() {
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	if e.registry.isClosed || e.world.Context().Err() != nil ||
		!e.world.Companion().IsCurrentForcedJump(e.event.Plan.TargetObjectID, e.revision) {
		return
	}
	e.world.PublishNPCForcedMovement(e.event, 0, 0)
}
