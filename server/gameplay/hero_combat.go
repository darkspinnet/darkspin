package gameplay

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/zone"
)

// poll appends current hero combat state after world creates and updates, even
// when queued combat traffic takes one of pollWorld's early return paths.
func (e gameplayPendingRuntime) poll(ctx context.Context, req raknet.Packet) ([][]byte, error) {
	if !e.registry.beginRequest() {
		return nil, errors.New("gameplay registry closed")
	}
	defer e.registry.endRequest()
	if req.Address == nil {
		return nil, errors.New("pending poll: nil address")
	}
	e.pollArenaStages(req)
	packets, err := e.pollWorld(ctx, req)
	if err != nil {
		// Authentication logout can retire the user before the UDP peer closes.
		// Retire this transport's gameplay state through normal disconnect cleanup
		// rather than retrying its pending commands on every connected poll.
		if errors.Is(err, game.ErrGameplayUserNotFound) {
			e.retireCanceledTransport(req)
			return nil, nil
		}
		return nil, fmt.Errorf("worldPoll: %w", err)
	}
	botPackets, err := e.pollServerBots(ctx, req)
	e.reportStage("serverBotPoll", err)
	packets = append(packets, botPackets...)
	borrowedPackets, err := e.pollBorrowedPassives(req, req)
	e.reportStage("borrowedPoll", err)
	packets = append(packets, borrowedPackets...)
	companionPackets, err := e.pollCampaignCompanions(req)
	e.reportStage("companionPoll", err)
	packets = append(packets, companionPackets...)
	combatPackets, err := e.heroCombatPackets(req)
	e.reportStage("heroCombatPoll", err)
	// Positions of teammates go with every answer. Busy fights leave pollWorld
	// early on most polls, which is when their corrections matter most.
	return e.appendRemoteHeroPositions(req, append(packets, combatPackets...)), nil
}

// pollArenaStages advances Arena passives and hazards. They publish through
// the packet queue. pollWorld answers a filled queue at once, so they must not
// wait behind it, and their packets leave with the same answer.
func (e gameplayPendingRuntime) pollArenaStages(req raknet.Packet) {
	e.registry.mutex.RLock()
	member := e.registry.sessions[req.Address.String()]
	e.registry.mutex.RUnlock()
	if member.binding.Mode != game.ModeArena || member.isRejoinPending {
		return
	}
	e.reportStage("arenaPassivePoll", e.pollArenaPassives(req))
	e.reportStage("arenaSagePoll", e.pollArenaSagePets(req))
	e.reportStage("arenaVentPoll", e.pollArenaFireVents(req))
	e.reportStage("arenaGeyserPoll", e.pollArenaCryosGeysers(req))
}

type heroCombatPresentation struct {
	zone                *zone.Zone
	publishedAt         time.Time
	transportGeneration uint64
	objectID            uint32
}

type heroCombatCommit struct {
	registry            *gameplaySessionRegistry
	sessionKey          string
	generation          uint64
	transportGeneration uint64
	presentation        *heroCombatPresentation
}

func (e heroCombatCommit) commit() {
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	peerSession, isFound := e.registry.sessions[e.sessionKey]
	if !isFound || peerSession.generation != e.generation ||
		peerSession.transportGeneration != e.transportGeneration ||
		peerSession.zone != e.presentation.zone ||
		peerSession.deployedObjectID != e.presentation.objectID {
		return
	}
	peerSession.heroCombatPresentation = e.presentation
	e.registry.sessions[e.sessionKey] = peerSession
}

func (e gameplayPendingRuntime) heroCombatPackets(req raknet.Packet) ([][]byte, error) {
	sessionKey := req.Address.String()
	e.registry.mutex.RLock()
	peerSession, isFound := e.registry.sessions[sessionKey]
	e.registry.mutex.RUnlock()
	if !isFound || !peerSession.stage.IsDungeon() || peerSession.zone == nil ||
		peerSession.binding.Mode == game.ModeArena || peerSession.isRejoinPending ||
		!peerSession.dungeonSetup.IsCommitted() {
		return nil, nil
	}
	now := e.now()
	previous := peerSession.heroCombatPresentation
	// Always refresh on a new transport or deployed hero; unchanged counts,
	// including zero, also repair recreated objects on subsequent polls.
	if previous != nil && previous.zone == peerSession.zone &&
		previous.transportGeneration == peerSession.transportGeneration &&
		previous.objectID == peerSession.deployedObjectID &&
		now.Sub(previous.publishedAt) < 250*time.Millisecond {
		return nil, nil
	}
	presentation := &heroCombatPresentation{
		zone: peerSession.zone, publishedAt: now,
		transportGeneration: peerSession.transportGeneration,
		objectID:            peerSession.deployedObjectID,
	}
	packets := make([][]byte, 0)
	for _, state := range peerSession.zone.HeroCombatStates() {
		if state.ObjectID == presentation.objectID {
			err := e.retimeHeroCombatMovement(sessionKey, peerSession.generation, presentation, state.IsInCombat)
			if err != nil {
				return nil, fmt.Errorf("heroCombatMovement: %w", err)
			}
		}
		packet, err := raknet.MarshalApplication(raknet.HeroCombatStateMessage{
			ObjectID: state.ObjectID, IsInCombat: state.IsInCombat,
			AttackerCount: state.AttackerCount,
		})
		if err != nil {
			return nil, fmt.Errorf("heroCombatMarshal: %w", err)
		}
		packets = append(packets, packet)
	}
	if len(packets) == 0 {
		return nil, nil
	}
	commit := heroCombatCommit{
		registry: e.registry, sessionKey: sessionKey, generation: peerSession.generation,
		transportGeneration: peerSession.transportGeneration, presentation: presentation,
	}
	err := req.AfterResponseCommit(commit.commit)
	if err != nil {
		return nil, fmt.Errorf("heroCombatCommit: %w", err)
	}
	return packets, nil
}

func (e gameplayPendingRuntime) retimeHeroCombatMovement(
	sessionKey string, generation uint64, presentation *heroCombatPresentation, isInCombat bool,
) error {
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	member, isFound := e.registry.sessions[sessionKey]
	if !isFound || member.generation != generation || member.transportGeneration != presentation.transportGeneration ||
		member.zone != presentation.zone || member.deployedObjectID != presentation.objectID ||
		member.playerMotion == nil || member.isHeroSelectionPending || member.heroCharge != nil || member.heroQuantumBlink != nil {
		return nil
	}
	now := e.now()
	if member.isEnemyFearActive(now) || member.isEnemyRootActive(now) || member.isSleepingCloudActive(now) {
		return nil
	}
	movement := member.playerMotion.Snapshot().Movement()
	if !movement.IsMoving {
		return nil
	}
	nonCombatSpeed, combatSpeed := member.heroMovementSpeeds()
	if nonCombatSpeed == combatSpeed {
		return nil
	}
	baseSpeed := nonCombatSpeed
	if isInCombat {
		baseSpeed = combatSpeed
	}
	increase := max(float32(-0.9), e.registry.passiveMovementIncrease(member)+member.enemyMovementSpeedBuff())
	speed := baseSpeed * (1 + increase)
	if speed == movement.Speed {
		return nil
	}
	err := member.playerMotion.SetSpeed(now, speed)
	if err != nil {
		return fmt.Errorf("combatRetiming: %w", err)
	}
	return nil
}
