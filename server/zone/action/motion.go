package action

import (
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
	"github.com/darkspinnet/darkspin/server/sim"
	zonenavigation "github.com/darkspinnet/darkspin/server/zone/navigation"
)

type Motion struct {
	forcedTravel              *game.ForcedTravel
	gravity                   sim.Position
	baseSpeed                 float32
	mu                        sync.RWMutex
	movement                  *sim.LinearMovement
	position                  sim.Position
	startedAt                 time.Time
	revision                  uint64
	placementRevision         uint64
	navigation                *navigation.Mesh
	footprintRadius           float32
	navigationActor           navigation.ActorNavigation
	navigationObjectID        uint32
	navigationAnchor          sim.Position
	isNavigationAnchorPresent bool
	projectionRange           float32
}

type MotionSnapshot struct {
	forcedTravel              *game.ForcedTravel
	gravity                   sim.Position
	baseSpeed                 float32
	navigationObjectID        uint32
	navigationAnchor          sim.Position
	isNavigationAnchorPresent bool
	navigationActor           navigation.ActorNavigation
	movement                  *sim.LinearMovement
	position                  sim.Position
	startedAt                 time.Time
	Revision                  uint64
	placementRevision         uint64
	projectionRange           float32
}

func (e MotionSnapshot) Position() sim.Position {
	return e.position
}

func (e MotionSnapshot) StartedAt() time.Time {
	return e.startedAt
}

func (e MotionSnapshot) Movement() sim.LinearMovementSnapshot {
	if e.movement == nil {
		return sim.LinearMovementSnapshot{}
	}
	return e.movement.Snapshot()
}

func NewMotion(position sim.Position, startedAt time.Time) (*Motion, error) {
	movement, err := sim.NewLinearMovement(position, 0)
	if err != nil {
		return nil, fmt.Errorf("motionMovement: %w", err)
	}
	return &Motion{
		movement: movement, position: position, startedAt: startedAt,
		projectionRange: zonenavigation.ProjectionDistance,
	}, nil
}

func (m *Motion) Position() sim.Position {
	if m == nil {
		return sim.Position{}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.position
}

// SamplePosition follows the retained path without consuming movement that
// command-driven encounter observers still need to process.
func (e *Motion) SamplePosition(now time.Time) (sim.Position, error) {
	movement, err := e.SampleMovement(now)
	if err != nil {
		return sim.Position{}, fmt.Errorf("positionSample: %w", err)
	}
	return movement.Position, nil
}

// SampleMovement includes completion of the retained path without consuming
// command-driven trigger intervals. A blocked projection is terminal for this
// sample, even though the retained command is left untouched.
func (e *Motion) SampleMovement(now time.Time) (sim.LinearMovementSnapshot, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if travel := e.forcedTravel; travel != nil && now.Before(travel.StartedAt.Add(travel.Duration)) {
		sample := e.movement.Snapshot()
		sample.Position = sim.Position(travel.PositionAt(now))
		sample.At = max(sample.At, now.Sub(e.startedAt))
		return sample, nil
	}
	movement := e.movement.Clone()
	at := max(now.Sub(e.startedAt), movement.Snapshot().At)
	position, isBlocked, err := e.advanceClearPathLocked(movement, at)
	if err != nil {
		return sim.LinearMovementSnapshot{}, fmt.Errorf("motionSample: %w", err)
	}
	snapshot := movement.Snapshot()
	snapshot.Position = position
	if isBlocked {
		snapshot.IsMoving = false
		snapshot.Velocity = sim.Position{}
	}
	return snapshot, nil
}

// SetSpeed retimes a retained path without consuming the position interval
// needed by command-driven encounter and trigger observers.
func (e *Motion) SetSpeed(now time.Time, speed float32) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	err := e.retimeLocked(now, speed, e.gravity)
	if err != nil {
		return fmt.Errorf("motionSpeed: %w", err)
	}
	return nil
}

// SetGravity changes only walking speed. A stationary hero retains the force for the next path.
func (e *Motion) SetGravity(now time.Time, force sim.Position) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.gravity == force && force == (sim.Position{}) {
		return nil
	}
	if !e.movement.IsMoving() {
		if e.gravity != force {
			e.gravity = force
			e.revision++
		}
		return nil
	}
	err := e.retimeLocked(now, e.baseSpeed, force)
	if err != nil {
		return fmt.Errorf("gravityRetime: %w", err)
	}
	return nil
}

// Build 103 0x9ea855 projects the capped force onto the mover's local axes.
func gravitySpeed(speed float32, velocity, force sim.Position) float32 {
	if force.X == 0 && force.Y == 0 {
		return speed
	}
	length := math.Hypot(float64(velocity.X), float64(velocity.Y))
	if length == 0 {
		return speed
	}
	x, y := float64(force.X), float64(force.Y)
	scale := max(1, math.Hypot(x, y)/0.8)
	dx, dy := float64(velocity.X)/length, float64(velocity.Y)/length
	side := (x*dy - y*dx) / scale
	forward := (x*dx + y*dy) / scale
	return speed * float32(min(2, max(0.1, math.Sqrt(1-side*side)+forward)))
}

func (e *Motion) retimeLocked(now time.Time, speed float32, force sim.Position) error {
	elapsed, err := e.elapsed(now)
	if err != nil {
		return fmt.Errorf("speedTime: %w", err)
	}
	movement := e.movement.Clone()
	at := max(elapsed, movement.Snapshot().At)
	position, isBlocked, err := e.advanceClearPathLocked(movement, at)
	if err != nil {
		return fmt.Errorf("speedCollision: %w", err)
	}
	err = movement.SetSpeed(at, gravitySpeed(speed, movement.Velocity(), force))
	if err != nil {
		return fmt.Errorf("speedPath: %w", err)
	}
	e.gravity, e.baseSpeed = force, speed
	e.movement = movement
	if isBlocked {
		e.position = position
		e.rememberNavigationPositionLocked(position)
	}
	e.revision++
	return nil
}

func (m *Motion) Revision() uint64 {
	if m == nil {
		return 0
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.revision
}

// PlacementRevision changes only when the actor is placed elsewhere or gets a
// new goal. Samples, stops and speed changes keep it, so a forced movement can
// tell that it still owns the actor's position.
func (m *Motion) PlacementRevision() uint64 {
	if m == nil {
		return 0
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.placementRevision
}

func (m *Motion) Velocity() sim.Position {
	if m == nil {
		return sim.Position{}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.movement.Velocity()
}

func (m *Motion) Snapshot() MotionSnapshot {
	if m == nil {
		return MotionSnapshot{}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.snapshot()
}

func (m *Motion) snapshot() MotionSnapshot {
	return MotionSnapshot{
		forcedTravel: m.forcedTravel,
		gravity:      m.gravity, baseSpeed: m.baseSpeed,
		navigationActor:  m.navigationActor,
		navigationAnchor: m.navigationAnchor, isNavigationAnchorPresent: m.isNavigationAnchorPresent,
		navigationObjectID: m.navigationObjectID,
		movement:           m.movement.Clone(), position: m.position,
		startedAt: m.startedAt, Revision: m.revision,
		placementRevision: m.placementRevision,
		projectionRange:   m.projectionRange,
	}
}

func (m *Motion) Restore(snapshot MotionSnapshot, expectedRevision uint64) (sim.Position, bool) {
	if m == nil {
		return sim.Position{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.revision != expectedRevision {
		return m.position, false
	}
	m.gravity, m.baseSpeed = snapshot.gravity, snapshot.baseSpeed
	m.forcedTravel = snapshot.forcedTravel
	m.navigationObjectID = snapshot.navigationObjectID
	m.navigationActor = snapshot.navigationActor
	m.navigationAnchor = snapshot.navigationAnchor
	m.isNavigationAnchorPresent = snapshot.isNavigationAnchorPresent
	m.movement = snapshot.movement.Clone()
	m.position = snapshot.position
	m.startedAt = snapshot.startedAt
	m.projectionRange = snapshot.projectionRange
	m.placementRevision = snapshot.placementRevision
	m.revision++
	return m.position, true
}

func (m *Motion) Advance(
	now time.Time,
	reported sim.Position,
	goal sim.Position,
	isReported bool,
	isStop bool,
	correctionRange float32,
	speed float32,
) (sim.Position, sim.Position, error) {
	return m.advance(
		now, reported, goal, isReported, isStop, correctionRange, speed,
		zonenavigation.ProjectionDistance,
	)
}

// AdvancePursuit allows an NPC goal near the edge of authored navigation to
// use the same wider projection range as NPC pursuit while retaining a routed
// player path.
func (m *Motion) AdvancePursuit(
	now time.Time,
	reported sim.Position,
	goal sim.Position,
	isReported bool,
	isStop bool,
	correctionRange float32,
	speed float32,
) (sim.Position, sim.Position, error) {
	return m.advance(
		now, reported, goal, isReported, isStop, correctionRange, speed,
		pursuitProjectionDistance,
	)
}

func (m *Motion) advance(
	now time.Time,
	reported sim.Position,
	goal sim.Position,
	isReported bool,
	isStop bool,
	correctionRange float32,
	speed float32,
	projectionRange float32,
) (sim.Position, sim.Position, error) {
	if m == nil {
		return sim.Position{}, sim.Position{}, errors.New("nil motion")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if position, isForced := m.advanceForcedTravelLocked(now); isForced && m.forcedTravel != nil {
		return position, position, nil
	}
	previous := m.position
	elapsed, err := m.elapsed(now)
	if err != nil {
		return sim.Position{}, sim.Position{}, fmt.Errorf("advanceTime: %w", err)
	}
	movement := m.movement.Clone()
	position, isBlocked, err := m.advanceClearPathLocked(movement, elapsed)
	if err != nil {
		return sim.Position{}, sim.Position{}, fmt.Errorf("motionAdvance: %w", err)
	}
	if isReported && !isBlocked {
		var isAccepted bool
		position, isAccepted, err = m.reconcilePosition(movement, elapsed, reported, correctionRange)
		if err != nil {
			return sim.Position{}, sim.Position{}, fmt.Errorf("motionReconcile: %w", err)
		}
		// Rejected observations retain the advanced authoritative position.
		if !isAccepted {
			position = movement.Snapshot().Position
		}
	}
	isStop = isStop || isBlocked
	if isStop {
		position, err = movement.Stop(elapsed)
		if err != nil {
			return sim.Position{}, sim.Position{}, fmt.Errorf("motionStop: %w", err)
		}
	} else {
		position, err = m.setGoal(
			movement, elapsed, position, goal, speed, projectionRange,
		)
		if err != nil {
			return sim.Position{}, sim.Position{}, fmt.Errorf("motionGoal: %w", err)
		}
		if m.gravity != (sim.Position{}) {
			err = movement.SetSpeed(elapsed, gravitySpeed(speed, movement.Velocity(), m.gravity))
			if err != nil {
				return sim.Position{}, sim.Position{}, fmt.Errorf("gravityGoal: %w", err)
			}
		}
		m.baseSpeed = speed
	}
	m.movement = movement
	m.position = position
	m.projectionRange = projectionRange
	if isStop {
		m.rememberNavigationPositionLocked(position)
	} else {
		m.placementRevision++
	}
	m.revision++
	return previous, position, nil
}

func (m *Motion) AdvancePosition(
	now time.Time, reported sim.Position, isReported bool, correctionRange float32,
) (sim.Position, error) {
	if m == nil {
		return sim.Position{}, errors.New("nil motion")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if position, isForced := m.advanceForcedTravelLocked(now); isForced {
		return position, nil
	}
	elapsed, err := m.elapsed(now)
	if err != nil {
		return sim.Position{}, fmt.Errorf("positionTime: %w", err)
	}
	movement := m.movement.Clone()
	position, isBlocked, err := m.advanceClearPathLocked(movement, elapsed)
	if err != nil {
		return sim.Position{}, fmt.Errorf("motionPosition: %w", err)
	}
	if isReported && !isBlocked {
		var isAccepted bool
		position, isAccepted, err = m.reconcilePosition(movement, elapsed, reported, correctionRange)
		if err != nil {
			return sim.Position{}, fmt.Errorf("motionReconcile: %w", err)
		}
		if isAccepted && movement.IsMoving() {
			snapshot := movement.Snapshot()
			projectionRange := m.projectionRange
			if projectionRange <= 0 {
				projectionRange = zonenavigation.ProjectionDistance
			}
			position, err = m.setGoal(
				movement, elapsed, position, snapshot.Goal, snapshot.Speed,
				projectionRange,
			)
			if err != nil {
				return sim.Position{}, fmt.Errorf("reconcilePath: %w", err)
			}
		}
	}
	m.movement = movement
	m.position = position
	if isBlocked {
		m.rememberNavigationPositionLocked(position)
	}
	m.revision++
	return position, nil
}

func (m *Motion) Stop(now time.Time) (sim.Position, error) {
	if m == nil {
		return sim.Position{}, errors.New("nil motion")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if position, isForced := m.advanceForcedTravelLocked(now); isForced {
		return position, nil
	}
	elapsed, err := m.elapsed(now)
	if err != nil {
		return sim.Position{}, fmt.Errorf("stopTime: %w", err)
	}
	movement := m.movement.Clone()
	position, isBlocked, err := m.advanceClearPathLocked(movement, elapsed)
	if err != nil {
		return sim.Position{}, fmt.Errorf("stopCollision: %w", err)
	}
	if !isBlocked {
		position, err = movement.Stop(elapsed)
	}
	if err != nil {
		return sim.Position{}, fmt.Errorf("motionStop: %w", err)
	}
	m.movement = movement
	m.position = position
	m.projectionRange = zonenavigation.ProjectionDistance
	m.rememberNavigationPositionLocked(position)
	m.revision++
	return position, nil
}

// RetainForcedTravel samples a previously validated landing without routing
// the airborne segment through walking navigation or changing its revision.
func (e *Motion) RetainForcedTravel(travel game.ForcedTravel) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.forcedTravel = &travel
	e.position = sim.Position(travel.Origin)
}

// AdvanceForcedTravel preserves the revision used by landing callbacks.
func (e *Motion) AdvanceForcedTravel(now time.Time) (sim.Position, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.advanceForcedTravelLocked(now)
}

func (e *Motion) advanceForcedTravelLocked(now time.Time) (sim.Position, bool) {
	travel := e.forcedTravel
	if travel == nil {
		return e.position, false
	}
	e.position = sim.Position(travel.PositionAt(now))
	if !now.Before(travel.StartedAt.Add(travel.Duration)) {
		e.forcedTravel = nil
	}
	return e.position, true
}

func (m *Motion) Teleport(now time.Time, destination sim.Position) error {
	if m == nil {
		return errors.New("nil motion")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	elapsed, err := m.elapsed(now)
	if err != nil {
		return fmt.Errorf("teleportTime: %w", err)
	}
	err = m.movement.Teleport(elapsed, destination)
	if err != nil {
		return fmt.Errorf("motionTeleport: %w", err)
	}
	m.gravity = sim.Position{}
	m.forcedTravel = nil
	m.position = destination
	m.projectionRange = zonenavigation.ProjectionDistance
	m.isNavigationAnchorPresent = false
	m.rememberNavigationPositionLocked(destination)
	m.placementRevision++
	m.revision++
	return nil
}

func (m *Motion) elapsed(now time.Time) (time.Duration, error) {
	if m.movement == nil {
		return 0, errors.New("movement unavailable")
	}
	// Callers read the clock before they wait for the session lock, so a sample
	// can be a few milliseconds older than one that was already applied. The
	// hero then simply has not moved since; failing here would discard the
	// command or the scheduled ability step that carried the sample.
	return max(now.Sub(m.startedAt), m.movement.Snapshot().At, 0), nil
}
