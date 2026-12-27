package gameplay

import (
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
	zonehero "github.com/darkspinnet/darkspin/server/zone/hero"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

func (e *gameplayPeerSession) planHeroHardControl(sourceID, targetID uint32, at time.Time, duration time.Duration) (zonenpc.PlayerControlAdmission, bool) {
	firstHeroID := zonehero.ObjectID(e.binding.Slot, 0)
	if e.binding.IsServerBot || sourceID < firstHeroID || sourceID-firstHeroID >= uint32(len(e.binding.Creatures)) {
		return zonenpc.PlayerControlAdmission{Duration: duration}, true
	}
	return e.zone.NPCs().PlanPlayerControl(targetID, zonenpc.HardControlCategory, at, duration)
}

type controlImmunityTarget struct {
	gameID      uint32
	encounterID uint64
	objectID    uint32
}

type controlImmunityFeedback struct {
	targets  map[controlImmunityTarget]struct{}
	expiryAt time.Time
}

const maxControlImmunityNotices = 512

// queueControlImmunityLocked sends the native zero-damage Immune event only
// for verified immunity. Limit repeating auras to one notice per target per
// window. The registry lock protects the window and each peer's packet queue.
func (e *gameplaySessionRegistry) queueControlImmunityLocked(member *gameplayPeerSession, sourceObjectID, targetObjectID uint32) {
	if sourceObjectID == 0 || targetObjectID == 0 {
		return
	}
	isArena := member.binding.Mode == game.ModeArena
	target := controlImmunityTarget{gameID: member.binding.GameID, objectID: targetObjectID}
	if !isArena {
		if member.zone == nil {
			return
		}
		target.encounterID = member.zone.CompletionID()
	}
	now := time.Now()
	feedback := &e.controlImmunityFeedback
	if !now.Before(feedback.expiryAt) {
		feedback.expiryAt = now.Add(time.Second)
		feedback.targets = make(map[controlImmunityTarget]struct{})
	}
	if _, isQueued := feedback.targets[target]; isQueued || len(feedback.targets) >= maxControlImmunityNotices {
		return
	}
	packet, err := npcraknet.Immune(sourceObjectID, targetObjectID)
	if err != nil {
		if e.logger != nil {
			e.logger.Printf("RakNet control immunity feedback source=%d target=%d: %v", sourceObjectID, targetObjectID, err)
		}
		return
	}
	feedback.targets[target] = struct{}{}
	for key, peer := range e.sessions {
		if peer.binding.IsServerBot || peer.isRejoinPending || peer.binding.GameID != target.gameID ||
			peer.binding.Mode != member.binding.Mode || !isArena && peer.zone != member.zone {
			continue
		}
		if isArena && !peer.isArenaCombatActive {
			continue
		}
		if peer.generation == member.generation && peer.binding.UserID == member.binding.UserID {
			member.queueCampaignPackets([][]byte{packet})
			// The caller owns changes to its working session. Persist only the
			// queue here in case admission returns before the caller saves it.
			peer.pendingPacketBatches = member.pendingPacketBatches
			peer.nextPendingPacketID = member.nextPendingPacketID
			peer.isPendingPacketOverflow = member.isPendingPacketOverflow
		} else {
			peer.queueCampaignPackets([][]byte{packet})
		}
		e.sessions[key] = peer
	}
}

func isCrowdControlStatus(kind sim.AbilityStatusKind) bool {
	switch kind {
	case sim.AbilityStatusKindStun, sim.AbilityStatusKindSilence, sim.AbilityStatusKindBanish,
		sim.AbilityStatusKindRoot, sim.AbilityStatusKindSlow, sim.AbilityStatusKindSleep,
		sim.AbilityStatusKindFear, sim.AbilityStatusKindTaunt:
		return true
	default:
		return false
	}
}
