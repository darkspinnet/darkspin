package gameplay

import (
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
)

type remoteHeroPosition struct {
	position         game.Vec3
	generation       uint64
	sentAt           time.Time
	isBotStopPending bool
}

// isHeroSlidingLocked reports a charge or Quantum Blink that has not arrived.
// These abilities move the hero at their impact step. Until then the server
// still holds the start point, which would turn the hero that the other players
// already see charging back around. Arena charges belong to their match.
func (e *gameplaySessionRegistry) isHeroSlidingLocked(member gameplayPeerSession) bool {
	if member.heroQuantumBlink != nil || (member.heroCharge != nil && !member.heroCharge.isHeroLanded) {
		return true
	}
	match := e.arenaMatches[member.binding.GameID]
	if member.binding.Mode != game.ModeArena || match == nil || match.abilityWorld == nil {
		return false
	}
	charge := match.abilityWorld.charges[member.deployedObjectID]
	return charge != nil && !charge.isImpacted
}

func (r gameplayPendingRuntime) appendRemoteHeroPositions(packet raknet.Packet, packets [][]byte) [][]byte {
	r.registry.mutex.Lock()
	defer r.registry.mutex.Unlock()
	key := packet.Address.String()
	observer, isFound := r.registry.sessions[key]
	if !isFound || (observer.binding.Mode != game.ModeArena && (observer.binding.Mode != game.ModeChain || observer.zone == nil)) ||
		observer.binding.Mode == game.ModeArena && !observer.isArenaCombatActive ||
		observer.transportGeneration != packet.TransportGeneration || observer.isRejoinPending ||
		observer.isZoneTerminal() || !observer.dungeonSetup.IsCommitted() {
		return packets
	}
	now := r.now()
	for _, member := range r.registry.sessions {
		if member.binding.Mode != observer.binding.Mode || member.binding.GameID != observer.binding.GameID ||
			member.zone != observer.zone || member.binding.UserID == observer.binding.UserID ||
			member.deployedObjectID == 0 || member.deployedHitPoint() <= 0 || member.playerMotion == nil ||
			!member.dungeonSetup.IsCommitted() || member.isRejoinPending || member.isZoneTerminal() ||
			member.isHeroSelectionPending || member.isKnockbackActive(now) ||
			r.registry.isHeroSlidingLocked(member) {
			continue
		}
		movement, err := member.playerMotion.SampleMovement(now)
		if err != nil {
			if r.logger != nil {
				r.logger.Printf("RakNet remote hero movement sample omitted object=%d: %v", member.deployedObjectID, err)
			}
			continue
		}
		position := movement.Position
		last, isSampled := observer.remoteHeroPositions[member.deployedObjectID]
		delta := game.Vec3(position).Sub(last.position)
		distanceSquared := delta.X*delta.X + delta.Y*delta.Y + delta.Z*delta.Z
		isSameHero := isSampled && last.generation == member.generation
		isCampaignBot := member.binding.IsServerBot && member.binding.Mode == game.ModeChain
		// Build 103 can accept the stop goal without moving the model to it.
		// Reconcile once after the bot settles, never during a cast or forced move.
		if isCampaignBot && isSameHero && last.isBotStopPending && distanceSquared == 0 &&
			!movement.IsMoving && !member.playerAI.isMoving && now.Sub(last.sentAt) >= time.Second &&
			member.isAbilityReleaseReady(now) && member.heroInputLockRemaining(now) == 0 &&
			!member.attackPose.isActiveAt(now) && member.heroHealingTicks == nil && !member.isOperativeCaged(now) {
			corrections, correctionErr := marshalPlayerMovementCorrection(
				member.deployedObjectID, toRakNetPosition(position), member.deployedOrientation(),
			)
			if correctionErr != nil {
				if r.logger != nil {
					r.logger.Printf("Bot stop correction omitted object=%d: %v", member.deployedObjectID, correctionErr)
				}
				continue
			}
			last.isBotStopPending = false
			observer.remoteHeroPositions[member.deployedObjectID] = last
			packets = append(packets, corrections...)
			continue
		}
		if isSameHero &&
			(distanceSquared == 0 || (distanceSquared <= 1 && now.Sub(last.sentAt) < time.Second)) {
			continue
		}
		move, err := raknet.MarshalApplication(raknet.LocomotionUnreliableMessage{
			ObjectID: member.deployedObjectID, GoalPosition: toRakNetPosition(position),
		})
		if err != nil {
			if r.logger != nil {
				r.logger.Printf("RakNet remote hero movement packet omitted object=%d: %v", member.deployedObjectID, err)
			}
			continue
		}
		if observer.remoteHeroPositions == nil {
			observer.remoteHeroPositions = make(map[uint32]remoteHeroPosition)
		}
		observer.remoteHeroPositions[member.deployedObjectID] = remoteHeroPosition{
			position: game.Vec3(position), generation: member.generation, sentAt: now,
			isBotStopPending: isCampaignBot && (movement.IsMoving || member.playerAI.isMoving || isSameHero && last.isBotStopPending),
		}
		packets = append(packets, move)
	}
	r.registry.sessions[key] = observer
	return packets
}
