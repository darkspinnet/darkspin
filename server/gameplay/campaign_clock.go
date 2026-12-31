package gameplay

import (
	"errors"
	"fmt"
	"log"
	"sync/atomic"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/zone"
)

const campaignClockPublishInterval = time.Second

type campaignClockRun struct {
	nextObservation       time.Time
	isObservationFinished atomic.Bool
	survival              *survivalClock
	landedPickups         map[uint32]bool
	registry              *gameplaySessionRegistry
	packet                raknet.Packet
	sessionKey            string
	generation            uint64
	transportGeneration   uint64
	sourceTime            uint64
	sourceStartedAt       time.Time
	now                   func() time.Time
	logger                *log.Logger
}

func campaignElapsedMilliseconds(currentZone *zone.Zone, now time.Time) uint64 {
	elapsed := currentZone.Elapsed(now)
	if elapsed <= 0 {
		return 0
	}
	return uint64(elapsed / time.Millisecond)
}

func campaignGameType(binding game.GameplayBinding) raknet.GameType {
	switch binding.Mode {
	case game.ModeTutorial:
		return raknet.GameTypeTutorial
	case game.ModeArena:
		return raknet.GameTypeArena
	default:
		return raknet.GameTypeChain
	}
}

func marshalCampaignClock(
	binding game.GameplayBinding, gameTime uint64, timeElapsed uint64,
) ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.GameStateMessage{
		Data: raknet.GameStateData{
			GameTime: gameTime, TimeElapsed: timeElapsed,
			State: raknet.GameDungeon, Type: campaignGameType(binding),
		},
	})
	if err != nil {
		return nil, fmt.Errorf("campaignClockMarshal: %w", err)
	}
	return packet, nil
}

func (e *campaignClockRun) schedule() error {
	if e.registry == nil || e.sessionKey == "" || e.generation == 0 ||
		e.transportGeneration == 0 ||
		(e.packet.ScheduleGroupResult == nil && e.packet.ScheduleGroup == nil) ||
		e.now == nil {
		return errors.New("campaign clock unavailable")
	}
	producer := raknet.ScheduledPacketProducer{
		Delay: campaignClockPublishInterval, Produce: e.publish,
	}
	cancel, err := e.packet.Autonomous().ScheduleProducers(
		[]raknet.ScheduledPacketProducer{producer},
	)
	if err != nil {
		return fmt.Errorf("campaignClockSchedule: %w", err)
	}
	if cancel == nil {
		return errors.New("campaign clock cancellation unavailable")
	}
	return nil
}

func (e *campaignClockRun) publish() ([][]byte, error) {
	e.registry.mutex.RLock()
	peerSession, isFound := e.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation &&
		peerSession.transportGeneration == e.transportGeneration &&
		peerSession.campaignClock == e &&
		!peerSession.isRejoinPending && peerSession.stage.IsDungeon() &&
		peerSession.zone != nil
	e.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	now := e.now()
	if !e.isObservationFinished.Load() && peerSession.binding.Mode == game.ModeChain && peerSession.chainResult == nil {
		isDefeated := peerSession.isZoneGameOver()
		if isDefeated || !now.Before(e.nextObservation) {
			e.registry.observeMissionProgress(peerSession, now, false)
			e.isObservationFinished.Store(isDefeated)
			e.nextObservation = now.Add(time.Minute)
		}
	}
	sourceElapsed := now.Sub(e.sourceStartedAt)
	if sourceElapsed < 0 {
		sourceElapsed = 0
	}
	zoneElapsed := peerSession.zone.Elapsed(now)
	objectiveErr := peerSession.zone.UpdateElapsedObjective(zoneElapsed)
	if objectiveErr != nil && e.logger != nil {
		e.logger.Printf(
			"RakNet campaign elapsed objective omitted game=%d user=%d remote=%s: %v",
			peerSession.binding.GameID, peerSession.binding.UserID,
			e.sessionKey, objectiveErr,
		)
	}
	sourceTime := e.sourceTime + uint64(sourceElapsed/time.Millisecond)
	var events [][]byte
	if e.survival != nil && !peerSession.isZoneTerminal() {
		var waveErr error
		events, waveErr = e.publishSurvival(now, sourceTime)
		if waveErr != nil && e.logger != nil {
			e.logger.Printf("Survival game=%d tick failed: %v", peerSession.binding.GameID, waveErr)
		}
	}
	packet, err := marshalCampaignClock(
		peerSession.binding, sourceTime, campaignElapsedMilliseconds(peerSession.zone, now),
	)
	if err != nil {
		return nil, fmt.Errorf("campaignClockPublish: %w", err)
	}
	if e.landedPickups == nil {
		e.landedPickups = make(map[uint32]bool)
	}
	scheduleErr := e.schedule()
	if scheduleErr != nil && e.logger != nil {
		e.logger.Printf(
			"RakNet campaign clock stopped game=%d user=%d remote=%s: %v",
			peerSession.binding.GameID, peerSession.binding.UserID,
			e.sessionKey, scheduleErr,
		)
	}
	packets := [][]byte{packet}
	packets = append(packets, events...)
	for _, pickup := range peerSession.zone.Pickups().SnapshotsAt(zoneElapsed) {
		flight := pickup.Flight
		if flight.StartedAt.IsZero() || flight.IsProjectilePresent || flight.MovementType != 6 || e.landedPickups[pickup.ObjectID] {
			continue
		}
		landingPackets, landingErr := marshalPickupFlight(pickup.ObjectID, flight, false)
		if landingErr != nil {
			return nil, fmt.Errorf("pickupLanding: %w", landingErr)
		}
		packets = append(packets, landingPackets...)
		e.landedPickups[pickup.ObjectID] = true
	}
	for _, pickup := range peerSession.zone.DNA().Snapshots() {
		flight := pickup.Flight
		if flight.StartedAt.IsZero() || flight.IsProjectilePresent || flight.MovementType != 6 || e.landedPickups[pickup.ObjectID] {
			continue
		}
		landingPackets, landingErr := marshalPickupFlight(pickup.ObjectID, flight, false)
		if landingErr != nil {
			return nil, fmt.Errorf("dnaLanding: %w", landingErr)
		}
		packets = append(packets, landingPackets...)
		e.landedPickups[pickup.ObjectID] = true
	}
	return packets, nil
}

func (r gameplaySetupRuntime) campaignClockRun(
	packet raknet.Packet, peerSession gameplayPeerSession,
) *campaignClockRun {
	run := &campaignClockRun{
		nextObservation: r.now().Add(time.Minute),
		landedPickups:   make(map[uint32]bool),
		registry:        r.registry, packet: packet.Autonomous(),
		sessionKey: packet.Address.String(), generation: peerSession.generation,
		transportGeneration: peerSession.transportGeneration,
		sourceTime:          packet.SourceTime, sourceStartedAt: r.now(),
		now: r.now, logger: r.logger,
	}
	if peerSession.binding.IsSurvival {
		run.survival = &survivalClock{npc: r.damage.npc}
	}
	return run
}

func (e *campaignClockRun) start() error {
	e.registry.mutex.Lock()
	peerSession, isFound := e.registry.sessions[e.sessionKey]
	isCurrent := isFound && e.canReplace(peerSession)
	if !isCurrent {
		e.registry.mutex.Unlock()
		return nil
	}
	// Scheduling only queues an asynchronous producer; it never invokes publish
	// inline. Keep ownership locked until the producer is queued and installed.
	err := e.schedule()
	if err != nil {
		e.registry.mutex.Unlock()
		return fmt.Errorf("clockStart: %w", err)
	}
	// Setup and rejoin may commit again without replacing the transport. Only
	// the latest committed clock may publish; parallel streams make the native
	// remote-clock estimator consume near-identical, sometimes backward times.
	// Publish ownership only after scheduling succeeds so a failed replacement
	// leaves the previous stream running.
	if peerSession.binding.IsSurvival {
		peerSession.zone.StartSurvival(e.now(), peerSession.binding.SurvivalRound)
	}
	peerSession.campaignClock = e
	e.registry.sessions[e.sessionKey] = peerSession
	e.registry.mutex.Unlock()
	return nil
}

func (e *campaignClockRun) canReplace(peerSession gameplayPeerSession) bool {
	return peerSession.generation == e.generation &&
		peerSession.transportGeneration == e.transportGeneration &&
		!peerSession.isRejoinPending && peerSession.stage.IsDungeon() &&
		peerSession.zone != nil && (peerSession.campaignClock == nil ||
		!e.sourceStartedAt.Before(peerSession.campaignClock.sourceStartedAt))
}

func (r gameplaySetupRuntime) startCampaignClock(
	packet raknet.Packet, peerSession gameplayPeerSession,
) error {
	run := r.campaignClockRun(packet, peerSession)
	err := packet.AfterResponseCommit(func() {
		scheduleErr := run.start()
		if scheduleErr != nil && r.logger != nil {
			r.logger.Printf(
				"RakNet campaign clock start failed game=%d user=%d remote=%s: %v",
				peerSession.binding.GameID, peerSession.binding.UserID,
				packet.Address, scheduleErr,
			)
		}
	})
	if err != nil {
		return fmt.Errorf("campaignClockCommit: %w", err)
	}
	return nil
}

func (r gameplaySetupRuntime) scheduleCampaignClock(
	packet raknet.Packet, peerSession gameplayPeerSession,
) {
	run := r.campaignClockRun(packet, peerSession)
	err := run.start()
	if err != nil && r.logger != nil {
		r.logger.Printf(
			"RakNet campaign clock resume failed game=%d user=%d remote=%s: %v",
			peerSession.binding.GameID, peerSession.binding.UserID,
			packet.Address, err,
		)
	}
}
