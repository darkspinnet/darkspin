package gameplay

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zoneinteract "github.com/darkspinnet/darkspin/server/zone/interact"
)

// Unanswered pickup approaches leave the native client waiting on its action,
// so every approach that does not arrive must end with a rejection. Retiming,
// pose reconciliation and other observers keep the approach goal; only a new
// goal, a stop or the arrival deadline ends it early.
const campaignPickupArrivalGrace = time.Second

// The timeout runs just after the arrival deadline so it still answers the
// client when no poll observes the approach.
const campaignPickupTimeoutMargin = 250 * time.Millisecond

type campaignPickupTimeout struct {
	runtime         campaignInteractionRuntime
	sessionKey      string
	generation      uint64
	motionGoal      sim.Position
	arrivalDeadline time.Time
	command         raknet.ActionCommandData
	kind            zoneinteract.PickupKind
	// isAnswered is guarded by the registry mutex. It records that the client
	// received, or no longer needs, an answer for this pickup command.
	isAnswered bool
}

func (e campaignInteractionRuntime) schedulePickupTimeout(
	packet raknet.Packet, sessionKey string, command raknet.ActionCommandData, kind zoneinteract.PickupKind,
) error {
	e.registry.mutex.Lock()
	session, isFound := e.registry.sessions[sessionKey]
	if !isFound || session.deployedObjectID != command.Common.ObjectID {
		e.registry.mutex.Unlock()
		return errors.New("pickup actor unavailable")
	}
	step := &campaignPickupTimeout{
		runtime: e, sessionKey: sessionKey, generation: session.generation,
		command: command, kind: kind,
	}
	now := e.now()
	step.motionGoal, step.arrivalDeadline = session.pickupApproach(now)
	session.pickupPursuit = step
	e.registry.sessions[sessionKey] = session
	e.registry.mutex.Unlock()
	timeout := step.arrivalDeadline.Sub(now) + campaignPickupTimeoutMargin
	e.logger.Printf(
		"RakNet campaign pickup pursuit armed source=%d target=%d sync=%d goal=(%g,%g,%g) timeout=%s",
		command.Common.ObjectID, command.Value, command.Common.Unknown[0],
		step.motionGoal.X, step.motionGoal.Y, step.motionGoal.Z, timeout,
	)
	cancel, err := packet.ScheduleProducers([]raknet.ScheduledPacketProducer{{
		Delay: timeout, Produce: step.produce,
	}})
	if err == nil && cancel == nil {
		err = errors.New("nil pursuit cancellation")
	}
	if err != nil {
		e.registry.mutex.Lock()
		session, isFound = e.registry.sessions[sessionKey]
		if isFound && session.pickupPursuit == step {
			step.isAnswered = true
			session.pickupPursuit = nil
			e.registry.sessions[sessionKey] = session
		}
		e.registry.mutex.Unlock()
		return fmt.Errorf("pickupTimeout: %w", err)
	}
	return nil
}

func (e gameplayPendingRuntime) pollPickupPursuit(ctx context.Context, packet raknet.Packet) ([][]byte, error) {
	sessionKey := packet.Address.String()
	e.registry.mutex.Lock()
	session, isFound := e.registry.sessions[sessionKey]
	if !isFound || session.pickupPursuit == nil {
		e.registry.mutex.Unlock()
		return nil, nil
	}
	pursuit := session.pickupPursuit
	if session.generation != pursuit.generation || session.transportGeneration != packet.TransportGeneration {
		pursuit.isAnswered = true
		session.pickupPursuit = nil
		e.registry.sessions[sessionKey] = session
		e.registry.mutex.Unlock()
		pursuit.runtime.logger.Printf(
			"RakNet campaign pickup pursuit dropped source=%d target=%d reason=generation",
			pursuit.command.Common.ObjectID, pursuit.command.Value,
		)
		return nil, nil
	}
	if !session.isPickupActorAvailable() {
		pursuit.isAnswered = true
		session.pickupPursuit = nil
		e.registry.sessions[sessionKey] = session
		e.registry.mutex.Unlock()
		packets, err := pursuit.runtime.rejectPickup(pursuit.command, "pursuit actor unavailable")
		if err != nil {
			return nil, fmt.Errorf("pickupActorReject: %w", err)
		}
		return packets, nil
	}
	now := e.now()
	var pickup zoneinteract.Pickup
	var isPickupFound bool
	var maximumDistance float32
	if pursuit.kind == zoneinteract.PickupQuestCrystal {
		crystal, isFound := session.zone.QuestCrystals().Crystal(pursuit.command.Value, now)
		isPickupFound = isFound
		pickup.Position = game.Vec3(crystal.Flight.Position)
		maximumDistance = questCrystalDistance(session)
	} else {
		pickup, isPickupFound = session.zone.Pickups().Pickup(pursuit.command.Value)
		maximumDistance = session.campaignPickupMaximumDistance()
	}
	if !isPickupFound {
		pursuit.isAnswered = true
		session.pickupPursuit = nil
		e.registry.sessions[sessionKey] = session
		e.registry.mutex.Unlock()
		packets, err := pursuit.runtime.rejectPickup(pursuit.command, "pursuit target unavailable")
		if err != nil {
			return nil, fmt.Errorf("pickupPursuitReject: %w", err)
		}
		return packets, nil
	}
	position := game.Vec3(session.playerPosition)
	if session.playerMotion != nil {
		sampledPosition, err := session.playerMotion.SamplePosition(now)
		if err != nil {
			e.registry.mutex.Unlock()
			return nil, fmt.Errorf("pickupPursuitPosition: %w", err)
		}
		position = game.Vec3(sampledPosition)
	}
	distance := zoneability.Distance(position, pickup.Position)
	if pickup.IsSourcePositionKnown {
		distance = min(distance, zoneability.Distance(position, pickup.SourcePosition))
	}
	if distance <= maximumDistance {
		command := pursuit.command
		command.Common.Position = raknet.Vector3(position)
		pursuit.isAnswered = true
		session.pickupPursuit = nil
		e.registry.sessions[sessionKey] = session
		e.registry.mutex.Unlock()
		pursuit.runtime.logger.Printf(
			"RakNet campaign pickup pursuit arrived source=%d target=%d distance=%g maximum=%g",
			command.Common.ObjectID, command.Value, distance, maximumDistance,
		)
		packets, err := pursuit.runtime.handlePickup(ctx, packet, command, pursuit.sessionKey)
		if err != nil {
			return nil, fmt.Errorf("pickupPursuitArrival: %w", err)
		}
		return packets, nil
	}
	isApproachCurrent := session.isPickupApproachCurrent(pursuit.motionGoal)
	if isApproachCurrent && now.Before(pursuit.arrivalDeadline) {
		e.registry.mutex.Unlock()
		return nil, nil
	}
	pursuit.isAnswered = true
	session.pickupPursuit = nil
	var stopPackets [][]byte
	if isApproachCurrent {
		// The approach still owns the hero but cannot reach the pickup. Stop
		// it here so the rejection does not leave the hero walking on.
		err := session.stopPlayerMovement(now)
		if err != nil {
			e.registry.sessions[sessionKey] = session
			e.registry.mutex.Unlock()
			return nil, fmt.Errorf("pickupApproachStop: %w", err)
		}
		stopPackets, err = marshalZonePlayerStop(session.deployedObjectID, session.playerPosition)
		if err != nil {
			e.registry.sessions[sessionKey] = session
			e.registry.mutex.Unlock()
			return nil, fmt.Errorf("pickupApproachStopMarshal: %w", err)
		}
	}
	e.registry.sessions[sessionKey] = session
	e.registry.mutex.Unlock()
	reason := "approach replaced"
	if isApproachCurrent {
		reason = "approach did not arrive"
	}
	packets, err := pursuit.runtime.rejectPickup(pursuit.command, reason)
	if err != nil {
		return nil, fmt.Errorf("pickupApproachReject: %w", err)
	}
	return append(stopPackets, packets...), nil
}

// pickupApproach returns the goal of the approach movement just started for a
// pickup and the time by which the hero should have walked it.
func (e *gameplayPeerSession) pickupApproach(now time.Time) (sim.Position, time.Time) {
	deadline := now.Add(campaignPickupArrivalGrace)
	if e.playerMotion == nil {
		return sim.Position{}, deadline
	}
	movement := e.playerMotion.Snapshot().Movement()
	if !movement.IsMoving || movement.Speed <= 0 {
		return movement.Goal, deadline
	}
	remaining := zoneability.Distance(game.Vec3(movement.Position), game.Vec3(movement.Goal))
	travel := time.Duration(float64(remaining/movement.Speed) * float64(time.Second))
	return movement.Goal, now.Add(min(travel+campaignPickupArrivalGrace, zoneaction.PursuitTimeout))
}

// isPickupApproachCurrent reports whether the hero is still on the approach
// started for the pickup. A stop or a newly commanded goal replaces it.
func (e *gameplayPeerSession) isPickupApproachCurrent(goal sim.Position) bool {
	if e.playerMotion == nil {
		return false
	}
	return e.playerMotion.Snapshot().Movement().Goal == goal
}

func (e *campaignPickupTimeout) produce() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	session, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !isFound || session.generation != e.generation || e.isAnswered {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	e.isAnswered = true
	isRecordCurrent := session.pickupPursuit == e
	if isRecordCurrent {
		session.pickupPursuit = nil
		e.runtime.registry.sessions[e.sessionKey] = session
	}
	e.runtime.registry.mutex.Unlock()
	if !isRecordCurrent {
		// Nothing answered this command, yet the session no longer holds it.
		e.runtime.logger.Printf(
			"RakNet campaign pickup pursuit record lost source=%d target=%d sync=%d",
			e.command.Common.ObjectID, e.command.Value, e.command.Common.Unknown[0],
		)
	}
	if session.deployedObjectID != e.command.Common.ObjectID {
		return nil, nil
	}
	packets, err := e.runtime.rejectPickup(e.command, "pursuit timed out")
	if err != nil {
		return nil, fmt.Errorf("pickupRelease: %w", err)
	}
	return packets, nil
}
