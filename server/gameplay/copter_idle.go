package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

// The caller holds registry.mutex. nBehavior_Wander (chunk 973) uses a
// 5-unit area and a 35% chance of a 4.4-second flavor pause between goals.
func (e *campaignScaldronCopterRun) idleLocked(
	member *gameplayPeerSession, source zonenpc.Snapshot,
) ([][]byte, error) {
	now := e.runtime.now()
	e.idleDelay = campaignScaldronCopterMoveTick
	if now.Before(e.idlePauseUntil) {
		return nil, nil
	}
	if !e.isIdleMoving {
		desired := source.Plan.Position.Add(behaviorSquareOffset(member.zone.NPCRandom(), 5))
		mesh := member.zone.Navigation()
		destination, isFound, err := zoneaction.NPCProjectPosition(
			mesh, desired, source.NavigationRadius(), source.Navigation,
		)
		if err != nil {
			return nil, fmt.Errorf("copterWanderGoal: %w", err)
		}
		if mesh != nil && !isFound {
			e.idlePauseUntil = now.Add(campaignScaldronCopterTick)
			return nil, nil
		}
		e.idleDestination = destination
		e.isIdleMoving = true
		e.idleWaypoint = game.Vec3{}
		e.idleMovedAt = now
	}
	elapsed := max(time.Millisecond, min(now.Sub(e.idleMovedAt), 2*campaignScaldronCopterMoveTick))
	e.idleMovedAt = now
	profile, isProfileFound := zonenpc.ActionProfileForPlan(source.Plan)
	if !isProfileFound {
		return nil, nil
	}
	stopDistance := source.NavigationRadius() * 1.5
	step, err := member.zone.NPCs().AdvancePursuit(member.zone.Navigation(), e.objectID,
		e.idleDestination, stopDistance, profile.NonCombatMovementSpeed, source.NavigationRadius(), elapsed)
	if err != nil {
		return nil, fmt.Errorf("copterWanderMove: %w", err)
	}
	if !step.IsInRange && !step.IsBlocked {
		e.idleDelay = (&npcMoveClock{}).nextTick(step, e.idleDestination, stopDistance,
			profile.NonCombatMovementSpeed, campaignScaldronCopterMoveTick)
	}
	e.strafeTimestamp += uint64(e.idleDelay / time.Millisecond)
	if step.IsInRange || step.IsBlocked {
		e.isIdleMoving = false
		packets, stopErr := npcraknet.StopAtPose(e.objectID, step.Position, source.Facing)
		if stopErr != nil {
			return nil, fmt.Errorf("copterWanderStop: %w", stopErr)
		}
		if member.zone.NPCRandom().Float64() < 0.35 {
			e.idlePauseUntil = now.Add(4400 * time.Millisecond)
		}
		return packets, nil
	}
	waypoint := e.idleDestination
	if step.IsWaypointKnown {
		waypoint = step.Waypoint
	}
	if waypoint == e.idleWaypoint {
		return nil, nil
	}
	// Goal flag 0x20 is native Stop (9EA1A0): the client would hover in place
	// and jump to every wander goal. Install the point move once instead.
	if e.idleWaypoint == (game.Vec3{}) {
		packets, moveErr := npcraknet.PursuitWaypoint(e.objectID, waypoint)
		if moveErr != nil {
			return nil, fmt.Errorf("copterWanderPacket: %w", moveErr)
		}
		e.idleWaypoint = waypoint
		return packets, nil
	}
	packet, err := npcraknet.MovementGoalUpdate(e.objectID, waypoint)
	if err != nil {
		return nil, fmt.Errorf("copterWanderGoalUpdate: %w", err)
	}
	e.idleWaypoint = waypoint
	return [][]byte{packet}, nil
}
