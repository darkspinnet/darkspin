package gameplay

import (
	"context"
	"errors"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
)

const arenaRoundOverlayDuration = 5 * time.Second
const arenaVictoryOverlayDuration = 10 * time.Second

type arenaRoundEndJob struct {
	registry     *gameplaySessionRegistry
	modifierPool *modifierPool
	effectPool   *attachedEffectPool
	match        *arenaMatchState
	gameID       uint32
	roundIndex   int
	winnerTeam   uint32
	endDelay     time.Duration
}

func (e campaignAbilityCommandRuntime) commitArenaVictory(
	gameID uint32, winnerTeam uint32,
	targetSessionKey string, targetGeneration uint64,
) {
	e.registry.mutex.Lock()
	target, isFound := e.registry.sessions[targetSessionKey]
	match := e.registry.arenaMatches[gameID]
	if !isFound || target.generation != targetGeneration || target.binding.GameID != gameID ||
		target.binding.Mode != game.ModeArena || !target.isZoneGameOver() ||
		match == nil || !match.isCombatActive {
		e.registry.mutex.Unlock()
		return
	}
	for _, member := range e.registry.sessions {
		if member.binding.GameID == gameID && member.binding.Team == target.binding.Team &&
			member.binding.Mode == game.ModeArena && !member.isZoneGameOver() {
			e.registry.mutex.Unlock()
			return
		}
	}
	celebration := e.arenaVictoryDanceLocked(match, target, winnerTeam)
	job := e.registry.finishArenaRoundLocked(gameID, winnerTeam, e.modifierPool)
	if celebration != nil && match.result.isCompleted {
		celebration.scheduleLocked()
	}
	e.registry.mutex.Unlock()
	job.schedule()
}

func (e *gameplaySessionRegistry) finishArenaRoundLocked(gameID uint32, winnerTeam uint32, pool *modifierPool) arenaRoundEndJob {
	match := e.arenaMatches[gameID]
	e.completeArenaResultLocked(gameID, winnerTeam)
	e.retireArenaForcePulsesLocked(gameID)
	e.retireArenaClaymoresLocked(gameID)
	e.retireArenaChargesLocked(gameID)
	e.retireArenaRidesLocked(gameID)
	e.retireArenaQuantumBlinksLocked(gameID)
	if world := match.abilityWorld; world != nil {
		for sourceID := range world.droneGroups {
			e.retireArenaDronesLocked(match, gameID, sourceID)
		}
		for sourceID := range world.sentinelMarks {
			world.retireMarksLocked(sourceID)
		}
		for sourceID := range world.fireCharges {
			e.retireArenaFireChargeLocked(match, gameID, sourceID)
		}
	}
	for key, member := range e.sessions {
		if member.binding.GameID != gameID || member.binding.Mode != game.ModeArena {
			continue
		}
		if member.heroDeployShield != nil {
			member.heroDeployShield.retireLocked(nil)
			member = e.sessions[key]
			member.heroDeployShield = nil
		}
		member.retireArenaHitStatuses()
		member.clearScenarioHeroAbilityRank()
		flakPacket, flakErr := stopMissileFlak(&member, pool)
		if flakErr != nil && e.logger != nil {
			e.logger.Printf("Arena round Flak cleanup failed: %v", flakErr)
		}
		if len(flakPacket) != 0 {
			member.queuePackets([][]byte{flakPacket})
		}
		stealthPackets, stealthErr := member.stopTrapperStealth()
		if stealthErr != nil && e.logger != nil {
			e.logger.Printf("Arena round stealth cleanup failed: %v", stealthErr)
		}
		member.resetFireRavagerBasic(member.deployedCreatureIndex)
		member.isArenaCombatActive = false
		member.isArenaSquadAccepted = false
		member.arenaWinningTeam = winnerTeam
		e.clearActionLeasesLocked(key, member.transportGeneration)
		e.sessions[key] = member
		if len(stealthPackets) != 0 {
			e.queueArenaForcePulsePacketsLocked(gameID, stealthPackets)
		}
	}
	endDelay := arenaRoundOverlayDuration
	if match.result.isCompleted {
		endDelay = arenaVictoryOverlayDuration
	}
	return arenaRoundEndJob{
		registry: e, modifierPool: pool, effectPool: match.effectPool, match: match,
		gameID: gameID, roundIndex: match.result.roundIndex, winnerTeam: winnerTeam, endDelay: endDelay,
	}
}

func (e arenaRoundEndJob) schedule() {
	logger := e.registry.logger
	// Persistence is independent of both the presentation timer and Continue.
	err := e.registry.saveArenaStats(context.Background(), e.gameID)
	if err != nil && logger != nil {
		logger.Printf("Arena completed-match statistics will retry game=%d: %v", e.gameID, err)
	}
	cancel, err := e.registry.timer.Schedule(e.endDelay, e.execute)
	if err == nil && cancel == nil {
		err = errors.New("arena round timer returned no cancellation")
	}
	if err != nil {
		if logger != nil {
			logger.Printf("Arena round transition schedule failed game=%d: %v", e.gameID, err)
		}
		return
	}
	e.registry.mutex.Lock()
	if !e.registry.isClosed && e.registry.arenaMatches[e.gameID] == e.match && e.match.result.roundIndex == e.roundIndex {
		e.match.cancel = cancel
	} else {
		cancel()
	}
	e.registry.mutex.Unlock()
	if logger != nil {
		logger.Printf("Arena round completed game=%d round=%d winner_team=%d overlay=%s", e.gameID, e.roundIndex+1, e.winnerTeam, e.endDelay)
	}
}

func (e arenaRoundEndJob) execute() {
	err := e.registry.saveArenaStats(context.Background(), e.gameID)
	if err != nil {
		e.retryStatistics(err)
		return
	}
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	match := e.registry.arenaMatches[e.gameID]
	if e.registry.isClosed || match != e.match || match.result.isFinalBranchSent || !match.result.isRoundComplete || match.result.roundIndex != e.roundIndex {
		return
	}
	branchPacket, err := raknet.MarshalApplication(raknet.ArenaGameBranchMessage{IsAlternate: match.result.isCompleted})
	if err != nil {
		if e.registry.logger != nil {
			e.registry.logger.Printf("Arena round branch failed: %v", err)
		}
		return
	}
	for key, member := range e.registry.sessions {
		if member.binding.GameID != e.gameID || member.binding.Mode != game.ModeArena {
			continue
		}
		member.isArenaResultReady = match.result.isCompleted
		e.registry.retireFieldMedicBuffsLocked(&member, e.modifierPool)
		e.registry.retireCampaignTreeOfLifeLocked(&member)
		interrupted := member.resetFailedActionAdmission(e.modifierPool, e.effectPool)
		if interrupted != nil {
			interrupted.Stop()
		}
		e.registry.sessions[key] = member
	}
	// Retired channel attachments must precede the scene branch in every
	// recipient FIFO, while their old hero objects still belong to this round.
	e.registry.commitChannelRemovalsLocked()
	for key, member := range e.registry.sessions {
		if member.binding.GameID != e.gameID || member.binding.Mode != game.ModeArena {
			continue
		}
		if !match.result.isCompleted {
			for creatureIndex := range member.binding.Creatures {
				member.resetPassiveKill(uint32(creatureIndex))
			}
			member.arenaWinningTeam = 0
			member.isArenaLobbyEntered = false
			member.isArenaLobbyTransitionSent = true
			member.isArenaSquadAccepted = false
			member.isArenaPreparationSent = false
			member.isArenaPreparationAcknowledged = false
			member.dungeonSetup.Reset()
			member.stage.AwaitResume()
			member.squad = nil
			member.abilityCooldownSession().ResetAll()
			member.abilityReleaseSession().Reset()
		}
		member.queuePackets([][]byte{branchPacket})
		e.registry.sessions[key] = member
	}
	match.result.isFinalBranchSent = match.result.isCompleted
	match.cancel = nil
	if e.registry.logger != nil {
		e.registry.logger.Printf("Arena round transition game=%d round=%d score=%d-%d final=%t", e.gameID, e.roundIndex+1, match.result.body.CountA, match.result.body.CountB, match.result.isCompleted)
	}
}

func (e arenaRoundEndJob) retryStatistics(cause error) {
	if e.registry.logger != nil {
		e.registry.logger.Printf("Arena final results waiting for statistics save game=%d: %v", e.gameID, cause)
	}
	cancel, err := e.registry.timer.Schedule(2*time.Second, e.execute)
	if err == nil && cancel == nil {
		err = errors.New("Arena statistics retry cancellation unavailable")
	}
	if err != nil {
		if e.registry.logger != nil {
			e.registry.logger.Printf("Arena statistics retry schedule failed game=%d: %v", e.gameID, err)
		}
		return
	}
	e.registry.mutex.Lock()
	match := e.registry.arenaMatches[e.gameID]
	if !e.registry.isClosed && match == e.match && match.result.roundIndex == e.roundIndex {
		match.cancel = cancel
	} else {
		cancel()
	}
	e.registry.mutex.Unlock()
}
