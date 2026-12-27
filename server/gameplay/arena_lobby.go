package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
)

// Build 103's ArenaLobby.PlayerReady reads status bit 0x80 at 0x403173.
const arenaLobbyReadyStatus = 0x80

func (e gameplayArenaRuntime) acceptSquad(
	sessionKey string, peerSession gameplayPeerSession, req raknet.ArenaPlayerCommand,
) ([][]byte, error) {
	if !req.IsAccepted || req.DeckID <= 0 || !peerSession.isArenaLobbyEntered ||
		peerSession.isArenaPreparationSent {
		e.recordSquadDecision(sessionKey, peerSession, req, "ignored", "acceptance, deck or lobby gate unavailable")
		return nil, nil
	}
	binding, err := e.gameplayJoin.SelectArenaSquad(peerSession.binding, uint32(req.DeckID))
	if err != nil {
		e.recordSquadDecision(sessionKey, peerSession, req, "rejected", err.Error())
		if e.logger != nil {
			e.logger.Printf("RakNet Arena squad rejected user=%d deck=%d: %v",
				peerSession.binding.UserID, req.DeckID, err)
		}
		return nil, nil
	}
	// The selected roster replaces the join binding, including its derived
	// combat profiles. Restore the native rating conversions before admission.
	err = binding.ConfigureDefenseDamage(e.ratingConversions)
	if err != nil {
		return nil, fmt.Errorf("arenaSquadStats: %w", err)
	}
	e.registry.mutex.Lock()
	current, isFound := e.registry.sessions[sessionKey]
	if !isFound || current.generation != peerSession.generation ||
		current.isArenaPreparationSent || !current.isArenaLobbyEntered {
		e.registry.mutex.Unlock()
		e.recordSquadDecision(sessionKey, peerSession, req, "ignored", "lobby changed during squad selection")
		return nil, nil
	}
	var lobbyPackets [][]byte
	if !current.isArenaSquadAccepted {
		readyPacket, marshalErr := raknet.MarshalApplication(raknet.LabsPlayerStatusMessage{
			Slot: uint8(binding.Slot), Status: arenaLobbyReadyStatus,
		})
		if marshalErr != nil {
			e.registry.mutex.Unlock()
			return nil, fmt.Errorf("arenaReady: %w", marshalErr)
		}
		lobbyPackets = append(lobbyPackets, readyPacket)
	}
	if current.binding.DeckScore != binding.DeckScore {
		scorePacket, marshalErr := raknet.MarshalApplication(raknet.LabsPlayerDeckScoreMessage{
			PlayerSlot: uint8(binding.Slot), DeckScore: binding.DeckScore,
		})
		if marshalErr != nil {
			e.registry.mutex.Unlock()
			return nil, fmt.Errorf("arenaDeckScore: %w", marshalErr)
		}
		lobbyPackets = append(lobbyPackets, scorePacket)
	}
	if len(lobbyPackets) != 0 {
		for candidateKey, candidate := range e.registry.sessions {
			if candidateKey == sessionKey || candidate.binding.GameID != binding.GameID ||
				candidate.binding.Mode != binding.Mode || !candidate.isArenaLobbyEntered {
				continue
			}
			candidate.queuePackets(lobbyPackets)
			e.registry.sessions[candidateKey] = candidate
		}
	}
	current.binding = binding
	// Each accepted round may bring a different equipped squad. Loading must
	// publish its complete character records once before sparse progress.
	current.isCampaignPlayerInitialized = false
	current.isArenaSquadAccepted = true
	e.registry.sessions[sessionKey] = current
	e.registry.mutex.Unlock()
	e.recordSquadDecision(sessionKey, current, req, "accepted", "owned unlocked PVP squad selected")
	if e.logger != nil {
		e.logger.Printf("RakNet Arena squad accepted game=%d user=%d deck=%d",
			binding.GameID, binding.UserID, binding.SquadID)
	}
	packets, err := e.prepareSelectedDecks(sessionKey, binding.GameID, false)
	if err != nil {
		return nil, fmt.Errorf("arenaPrepare: %w", err)
	}
	return append(lobbyPackets, packets...), nil
}

// Retain the admission reason in sync snapshots even if the ordinary log tail
// has already rolled past the failed Continue attempt.
func (e gameplayArenaRuntime) recordSquadDecision(
	sessionKey string, member gameplayPeerSession, req raknet.ArenaPlayerCommand,
	outcome string, reason string,
) {
	e.registry.recordDiagnosticDecision(gameplayDiagnosticDecision{
		occurredAt: time.Now(), kind: "arena_squad_admission", remote: sessionKey,
		transportGeneration: member.transportGeneration, zoneGeneration: member.generation,
		outcome: outcome, reason: fmt.Sprintf("deck=%d: %s", req.DeckID, reason),
	})
}
