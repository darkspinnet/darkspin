package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

const (
	// npcMoveMinimumTick bounds how often a mover may run close to a corner.
	npcMoveMinimumTick = 10 * time.Millisecond
	// npcMoveRefresh repeats a complete facing move in case another command
	// (a hit reaction or a correction) replaced it on the client.
	npcMoveRefresh = 500 * time.Millisecond
)

// npcMoveClock keeps the authoritative actor beside the mover that build 103
// started from the published command: both begin when the command leaves and
// both walk for the time that really passed.
type npcMoveClock struct {
	advancedAt     time.Time
	position       game.Vec3
	waypoint       game.Vec3
	targetObjectID uint32
	publishedAt    time.Time
}

// start forgets the previous movement. The next elapsed call covers no travel.
func (e *npcMoveClock) start(now time.Time) {
	*e = npcMoveClock{advancedAt: now}
}

// elapsed returns the time since the last step. The first step after start only
// installs the command, so it advances by the smallest amount a step accepts.
func (e *npcMoveClock) elapsed(now time.Time) time.Duration {
	if e.advancedAt.IsZero() {
		e.advancedAt = now
	}
	elapsed := max(time.Millisecond, now.Sub(e.advancedAt))
	e.advancedAt = now
	return elapsed
}

// nextTick lands on the moment the actor reaches its waypoint or its goal.
// A later step would leave the client waiting at a corner or past the goal.
func (e *npcMoveClock) nextTick(step zonenpc.PursuitStep, goal game.Vec3, stopDistance, speed float32, tick time.Duration) time.Duration {
	if speed <= 0 {
		return tick
	}
	distance := zonegeometry.Distance(step.Position, goal) - stopDistance
	if step.IsWaypointKnown {
		distance = min(distance, zonegeometry.Distance(step.Position, step.Waypoint))
	}
	return min(tick, max(npcMoveMinimumTick, time.Duration(float64(distance/speed)*float64(time.Second))))
}

// facingMove publishes a move that keeps facing its target (0x101). Native
// 5393D0 installs the mode once; 539810 (0x95) then replaces only the goal.
func (e *npcMoveClock) facingMove(objectID uint32, source, position, waypoint game.Vec3,
	targetObjectID uint32, target game.Vec3, stopDistance float32, now time.Time,
) ([][]byte, error) {
	isMovedElsewhere := e.publishedAt.IsZero() || source != e.position
	e.position = position
	if isMovedElsewhere || targetObjectID != e.targetObjectID || now.Sub(e.publishedAt) >= npcMoveRefresh {
		packets, err := npcraknet.BoundedStrafe(objectID, position, waypoint, targetObjectID, target, stopDistance)
		if err != nil {
			return nil, fmt.Errorf("facingMove: %w", err)
		}
		e.waypoint, e.targetObjectID, e.publishedAt = waypoint, targetObjectID, now
		return packets, nil
	}
	if waypoint == e.waypoint {
		return nil, nil
	}
	packet, err := npcraknet.MovementGoalUpdate(objectID, waypoint)
	if err != nil {
		return nil, fmt.Errorf("facingGoal: %w", err)
	}
	e.waypoint = waypoint
	return [][]byte{packet}, nil
}

// isMoveDue reports whether the client needs the whole move again: for a new
// goal or target, when something else displaced the actor, or as a refresh.
func (e *npcMoveClock) isMoveDue(targetObjectID uint32, goal, source, position game.Vec3, now time.Time) bool {
	isDue := e.publishedAt.IsZero() || source != e.position || targetObjectID != e.targetObjectID ||
		goal != e.waypoint || now.Sub(e.publishedAt) >= npcMoveRefresh
	e.position = position
	if isDue {
		e.waypoint, e.targetObjectID, e.publishedAt = goal, targetObjectID, now
	}
	return isDue
}

// npcMoveSpeedPackets mirrors the scale used by the authoritative step. The
// client (9E49D0) multiplies the walking speed by 1 + attribute 48; without it
// the client keeps its old speed until the next pursuit publishes one.
func npcMoveSpeedPackets(npcs *zonenpc.Session, actor zonenpc.Snapshot, scale float32, now time.Time) ([][]byte, error) {
	packet, err := marshalNPCSlowMovement(npcs, actor.Plan, scale, actor.IsFearSpeedActive(now))
	if err != nil {
		return nil, fmt.Errorf("moveSpeed: %w", err)
	}
	if packet == nil {
		return nil, nil
	}
	return [][]byte{packet}, nil
}
