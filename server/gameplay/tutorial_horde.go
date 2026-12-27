package gameplay

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
	zoneprojection "github.com/darkspinnet/darkspin/server/zone/projection"
)

const (
	tutorialHordeNextWaveDelay = 1500 * time.Millisecond
	tutorialHordeResultDelay   = 2 * time.Second
	tutorialHordeMarkerSetName = "tutorial-horde"
)

const (
	tutorialHordeIncomingClientEventID = uint32(0x1d42121d)
	tutorialHordeDefeatedClientEventID = uint32(0x8047eaf4)
)

type tutorialHordeSession struct {
	finale          game.TutorialFinale
	occupiedSince   time.Time
	waves           [][]zonenpc.SpawnPlan
	activeObjectIDs map[uint32]struct{}
	nextWave        int
	isTriggered     bool
	isWaveScheduled bool
	isComplete      bool
}

func planTutorialHorde(
	director game.CampaignDirector, firstObjectID uint32, programs Programs,
) (*tutorialHordeSession, uint32, error) {
	finale, err := director.TutorialFinale()
	if err != nil {
		return nil, firstObjectID, fmt.Errorf("tutorialFinale: %w", err)
	}
	// Keep the established squad order within the authored first-time pool.
	nouns := [4][4]string{
		{"TutorialBasicDiseased.Noun", "TutorialBasicRanged.Noun", "TutorialBasicPoison.Noun", "TutorialBasicRanged.Noun"},
		{"TutorialBasicPoison.Noun", "TutorialSloth.Noun", "TutorialBasicDiseased.Noun", "TutorialBasicRanged.Noun"},
		{"TutorialBasicRanged.Noun", "TutorialBasicPoison.Noun", "TutorialSloth.Noun", "TutorialBasicDiseased.Noun"},
		{"TutorialSloth.Noun", "TutorialSpecialOne.Noun", "TutorialBasicRanged.Noun", "TutorialBasicPoison.Noun"},
	}
	positions := [4]game.Vec3{
		finale.SpawnPoints[0],
		finale.SpawnPoints[1],
		{X: -334.68289, Y: -217.83920, Z: 10.08800},
		// The client projects the old western point (-365.40617, -228.88910)
		// 4.15 units inward on creation. Start at that accepted position so
		// server pursuit and the client entrance share the same origin.
		{X: -361.32803, Y: -229.66585, Z: 10.08800},
	}
	if finale.WaveCount != len(nouns) {
		return nil, firstObjectID, fmt.Errorf("tutorial finale has %d waves; composition unavailable", finale.WaveCount)
	}
	waves := make([][]zonenpc.SpawnPlan, 0, finale.WaveCount)
	nextObjectID := firstObjectID
	for waveIndex, waveNouns := range nouns {
		plans := make([]zonenpc.SpawnPlan, 0, len(waveNouns))
		for actorIndex, nounName := range waveNouns {
			nounKey := strings.ToLower(nounName)
			profile, isFound := finale.ProfilesByNoun[nounKey]
			if !isFound || !profile.IsKnown || profile.HitPoint <= 0 {
				return nil, firstObjectID, fmt.Errorf(
					"profile[%s]: missing", nounName,
				)
			}
			plan := zonenpc.SpawnPlan{
				ObjectID: nextObjectID, NounName: nounName,
				Position:      positions[actorIndex],
				LocusID:       uint32(waveIndex*len(waveNouns) + actorIndex + 1),
				MarkerSetName: tutorialHordeMarkerSetName,
				Kind:          sim.DirectorLocusHorde,
				Introduction:  zonenpc.SpawnIntroductionFloorWarp,
				NPCProfile:    profile,
			}
			if waveIndex == 1 && actorIndex == 1 {
				plan.Experience = 60
			}
			if waveIndex == 2 && actorIndex == 1 {
				plan.Experience = 54
			}
			plans = append(plans, plan)
			nextObjectID++
		}
		err := attachTutorialActorActionProfiles(plans, programs)
		if err != nil {
			return nil, firstObjectID, fmt.Errorf(
				"action[%d]: %w", waveIndex+1, err,
			)
		}
		waves = append(waves, plans)
	}
	return &tutorialHordeSession{
		finale: finale, waves: waves, activeObjectIDs: make(map[uint32]struct{}),
	}, nextObjectID, nil
}

func (e *tutorialHordeSession) reserveStart(position game.Vec3, now time.Time, isEligible bool, footprint *game.NavigationFootprint) bool {
	if e.isTriggered || e.isComplete {
		return false
	}
	if !isEligible || !e.finale.Contains(position, footprint) {
		e.occupiedSince = time.Time{}
		return false
	}
	if e.occupiedSince.IsZero() {
		e.occupiedSince = now
	}
	if now.Sub(e.occupiedSince) < e.finale.Dwell {
		return false
	}
	e.isTriggered = true
	e.isWaveScheduled = true
	e.nextWave = 1
	return true
}

func (e *tutorialHordeSession) rollbackStart() {
	if e == nil || len(e.activeObjectIDs) != 0 || e.nextWave != 1 {
		return
	}
	e.isTriggered = false
	e.isWaveScheduled = false
	e.nextWave = 0
}

func (e *tutorialHordeSession) observeMovement(position game.Vec3, footprint *game.NavigationFootprint) {
	if !e.isTriggered && !e.occupiedSince.IsZero() && !e.finale.Contains(position, footprint) {
		e.occupiedSince = time.Time{}
	}
}

func (e *tutorialHordeSession) scheduledWave() ([]zonenpc.SpawnPlan, int, bool) {
	if e == nil || !e.isWaveScheduled || e.isComplete || e.nextWave < 1 ||
		e.nextWave > len(e.waves) || len(e.activeObjectIDs) != 0 {
		return nil, 0, false
	}
	return e.waves[e.nextWave-1], e.nextWave, true
}

func (e *tutorialHordeSession) activate(plans []zonenpc.SpawnPlan) {
	e.activeObjectIDs = make(map[uint32]struct{}, len(plans))
	for _, plan := range plans {
		e.activeObjectIDs[plan.ObjectID] = struct{}{}
	}
	e.isWaveScheduled = false
}

func (e *tutorialHordeSession) observeDefeat(objectID uint32) (bool, bool) {
	if e == nil || objectID == 0 || e.isComplete {
		return false, false
	}
	if _, isFound := e.activeObjectIDs[objectID]; !isFound {
		return false, false
	}
	delete(e.activeObjectIDs, objectID)
	if len(e.activeObjectIDs) != 0 {
		return false, false
	}
	if e.nextWave >= len(e.waves) {
		e.isComplete = true
		return false, true
	}
	e.nextWave++
	e.isWaveScheduled = true
	return true, false
}

func (e gameplayPendingRuntime) startTutorialFinale(packet raknet.Packet, peerSession gameplayPeerSession) error {
	sessionKey := packet.Address.String()
	alert, err := peerSession.tutorialHorde.marshalAlert(tutorialHordeIncomingClientEventID, peerSession.deployedObjectID)
	if err != nil {
		e.rollbackTutorialFinale(sessionKey, peerSession.generation)
		return fmt.Errorf("tutorialFinaleAlert: %w", err)
	}
	step := tutorialHordeWaveStep{
		registry: e.registry, npc: e.action.movement.campaign.npc, logger: e.logger,
		packet: packet, sessionKey: sessionKey, generation: peerSession.generation, timestamp: packet.SourceTime,
		openingAlert: alert,
	}
	packets, err := step.produce()
	if err != nil {
		e.rollbackTutorialFinale(sessionKey, peerSession.generation)
		return fmt.Errorf("tutorialFinaleWave: %w", err)
	}
	if len(packets) > 0 {
		e.registry.mutex.Lock()
		current, isFound := e.registry.sessions[sessionKey]
		if isFound && current.generation == peerSession.generation {
			current.queueCampaignPackets(packets)
			e.registry.sessions[sessionKey] = current
		}
		e.registry.mutex.Unlock()
	}
	return nil
}

func (e gameplayPendingRuntime) rollbackTutorialFinale(sessionKey string, generation uint64) {
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	peerSession, isFound := e.registry.sessions[sessionKey]
	if isFound && peerSession.generation == generation && peerSession.tutorialHorde != nil {
		peerSession.tutorialHorde.rollbackStart()
	}
}

type tutorialHordeWaveStep struct {
	registry     *gameplaySessionRegistry
	npc          campaignNPCActionRuntime
	logger       *log.Logger
	packet       raknet.Packet
	sessionKey   string
	generation   uint64
	timestamp    uint64
	delay        time.Duration
	openingAlert []byte
}

func (s tutorialHordeWaveStep) produce() ([][]byte, error) {
	s.registry.mutex.Lock()
	peerSession, isFound := s.registry.sessions[s.sessionKey]
	isCurrent := isFound && peerSession.generation == s.generation &&
		peerSession.binding.Mode == game.ModeTutorial &&
		!peerSession.isZoneTerminal() && peerSession.tutorialHorde != nil
	if !isCurrent {
		s.registry.mutex.Unlock()
		return nil, nil
	}
	plans, wave, isReady := peerSession.tutorialHorde.scheduledWave()
	if !isReady {
		s.registry.mutex.Unlock()
		return nil, nil
	}
	plans, err := peerSession.zone.NPCs().Admit(plans, peerSession.deployedObjectID)
	if err != nil {
		s.registry.mutex.Unlock()
		return nil, fmt.Errorf("tutorialHordeAdd: %w", err)
	}
	packets, err := npcraknet.TargetedSpawns(plans, peerSession.deployedObjectID)
	if err != nil {
		rollbackErr := peerSession.zone.NPCs().RollbackAdd(plans)
		s.registry.mutex.Unlock()
		return nil, fmt.Errorf("tutorialHordeMarshal: %w", errors.Join(err, rollbackErr))
	}
	peerSession.tutorialHorde.activate(plans)
	if len(s.openingAlert) > 0 {
		peerSession.queueCampaignPackets(append([][]byte{s.openingAlert}, packets...))
		packets = nil
	}
	s.registry.sessions[s.sessionKey] = peerSession
	s.registry.mutex.Unlock()
	err = peerSession.zone.PublishNPCSpawn(
		zoneprojection.NPCSpawn{
			Plans: plans, TargetObjectID: peerSession.deployedObjectID,
		},
		peerSession.binding.UserID, peerSession.generation,
	)
	if err != nil {
		return nil, fmt.Errorf("tutorialHordePublish: %w", err)
	}
	actionPackets, err := s.npc.scheduleFirstActions(
		s.packet, s.sessionKey, s.generation, plans,
		s.timestamp+uint64(s.delay/time.Millisecond),
	)
	if err != nil {
		return nil, fmt.Errorf("tutorialHordeAction: %w", err)
	}
	if s.logger != nil {
		s.logger.Printf(
			"RakNet tutorial horde wave=%d spawned enemies=%d",
			wave, len(plans),
		)
	}
	return append(packets, actionPackets...), nil
}

func scheduleTutorialHordeWave(
	packet raknet.Packet, step tutorialHordeWaveStep,
) error {
	producer := raknet.ScheduledPacketProducer{
		Delay: step.delay, Produce: step.produce,
	}
	producers := step.registry.producerGuard.scheduledProducers(
		step.sessionKey, []raknet.ScheduledPacketProducer{producer},
	)
	cancel, err := packet.Autonomous().ScheduleProducers(producers)
	if err != nil {
		return fmt.Errorf("tutorialHordeSchedule: %w", err)
	}
	if cancel == nil {
		return errors.New("tutorial horde cancellation unavailable")
	}
	return nil
}

func (e *tutorialHordeSession) marshalAlert(clientEventID uint32, activeObjectID uint32) ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.ServerEventMessage{
		ObjectID:      activeObjectID,
		Position:      raknet.Vector3(e.finale.Position),
		ClientEventID: clientEventID,
	})
	if err != nil {
		return nil, fmt.Errorf("tutorialHordeAlert: %w", err)
	}
	return packet, nil
}

type tutorialHordeCompletionStep struct {
	runtime    campaignDamageRuntime
	sessionKey string
	generation uint64
}

func (s tutorialHordeCompletionStep) produce() ([][]byte, error) {
	s.runtime.registry.mutex.Lock()
	peerSession, isFound := s.runtime.registry.sessions[s.sessionKey]
	isCurrent := isFound && peerSession.generation == s.generation &&
		peerSession.binding.Mode == game.ModeTutorial &&
		peerSession.tutorialHorde != nil && peerSession.tutorialHorde.isComplete &&
		!peerSession.isZoneTerminal()
	if !isCurrent {
		s.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	completionPacket, bossObjectID, err :=
		peerSession.applyDeveloperTutorialVictoryCommand()
	if err == nil {
		s.runtime.registry.sessions[s.sessionKey] = peerSession
	}
	s.runtime.registry.mutex.Unlock()
	if err != nil {
		return nil, fmt.Errorf("tutorialHordeComplete: %w", err)
	}
	if s.runtime.logger != nil {
		s.runtime.logger.Printf(
			"RakNet tutorial horde completed boss=%d for %s; awaiting Return to Ship",
			bossObjectID, s.sessionKey,
		)
	}
	return [][]byte{completionPacket}, nil
}

func (r campaignDamageRuntime) scheduleTutorialHordeCompletion(
	packet raknet.Packet, sessionKey string, generation uint64,
) ([][]byte, error) {
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		peerSession.tutorialHorde != nil && peerSession.tutorialHorde.isComplete
	r.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	if r.gameplayJoin == nil {
		return nil, errors.New("tutorial horde progression unavailable")
	}
	err := r.gameplayJoin.MarkTutorialComplete(
		context.Background(), int64(peerSession.binding.UserID),
		peerSession.binding.GameID,
	)
	if err != nil {
		return nil, fmt.Errorf("tutorialHordeMark: %w", err)
	}
	alertPacket, err := peerSession.tutorialHorde.marshalAlert(
		tutorialHordeDefeatedClientEventID, peerSession.deployedObjectID,
	)
	if err != nil {
		rollbackErr := r.gameplayJoin.RollbackTutorialComplete(
			context.Background(), int64(peerSession.binding.UserID),
			peerSession.binding.GameID,
		)
		return nil, fmt.Errorf(
			"tutorialHordeAlert: %w", errors.Join(err, rollbackErr),
		)
	}
	step := tutorialHordeCompletionStep{
		runtime: r, sessionKey: sessionKey, generation: generation,
	}
	producer := raknet.ScheduledPacketProducer{
		Delay: tutorialHordeResultDelay, Produce: step.produce,
	}
	producers := r.registry.producerGuard.scheduledProducers(
		sessionKey, []raknet.ScheduledPacketProducer{producer},
	)
	cancel, scheduleErr := packet.Autonomous().ScheduleProducers(producers)
	if scheduleErr == nil && cancel == nil {
		scheduleErr = errors.New("tutorial horde completion cancellation unavailable")
	}
	if scheduleErr == nil {
		return [][]byte{alertPacket}, nil
	}
	completionPackets, completionErr := step.produce()
	if completionErr != nil {
		rollbackErr := r.gameplayJoin.RollbackTutorialComplete(
			context.Background(), int64(peerSession.binding.UserID),
			peerSession.binding.GameID,
		)
		return nil, fmt.Errorf(
			"tutorialHordeFallback: %w",
			errors.Join(scheduleErr, completionErr, rollbackErr),
		)
	}
	return append([][]byte{alertPacket}, completionPackets...), nil
}
