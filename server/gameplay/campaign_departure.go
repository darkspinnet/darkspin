package gameplay

import (
	"math/bits"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
)

// Build 103 checks every known player for loaded status at 0x52b91b.
// Arena and pre-zone campaign departures have no HeroLeave event.
func isSameDepartureRoster(first, second game.GameplayBinding) bool {
	if second.Mode == game.ModeArena {
		return first.Mode == game.ModeArena && first.GameID == second.GameID
	}
	return isSameCampaignStage(first, second)
}

func (e *gameplaySessionRegistry) departLoadingPlayerLocked(departed gameplayPeerSession) {
	binding := departed.binding
	if (binding.Mode != game.ModeChain && binding.Mode != game.ModeArena) || departed.zone != nil || binding.Slot >= 32 {
		return
	}
	for _, member := range e.sessions {
		if isSameDepartureRoster(member.binding, binding) && member.binding.Slot == binding.Slot {
			return
		}
	}
	packet, err := raknet.MarshalApplication(raknet.PlayerSlotMessage{
		ID: raknet.PlayerDeparted, Slot: uint8(binding.Slot),
	})
	if err != nil {
		if e.logger != nil {
			e.logger.Printf("Player departure game=%d slot=%d: %v", binding.GameID, binding.Slot, err)
		}
		return
	}
	bit := uint32(1) << binding.Slot
	for key, member := range e.sessions {
		if !isSameDepartureRoster(member.binding, binding) {
			continue
		}
		if member.knownPlayerMask&bit != 0 {
			member.queuePackets([][]byte{packet})
			member.knownPlayerMask &^= bit
		}
		if member.binding.PlayerMask&bit != 0 {
			member.binding.PlayerMask &^= bit
			member.binding.ParticipantCount = uint16(bits.OnesCount32(member.binding.PlayerMask))
		}
		e.sessions[key] = member
	}
}

// The next mission reuses this transport's native CPlayer. Retire the old
// world's heroes and producers, but do not publish PlayerDeparted for it.
func stopContinuedGameplayPeerSession(
	peerSession gameplayPeerSession, modifierInstancePool *modifierPool,
	effectPool *attachedEffectPool,
) {
	leaveGameplayPeerMembershipForTransition(peerSession, true)
	stopGameplayPeerRuntime(&peerSession, modifierInstancePool, effectPool)
	peerSession.settleChannelRemovals()
}
