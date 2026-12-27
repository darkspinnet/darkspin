package gameplay

import (
	"fmt"
	"log"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
)

// Build 103 chunk 818 snapshots the cooldown when each wait starts.
// Damage can end the active window early and start the next cooldown.
func (e gameplayPendingRuntime) advanceArenaStealthLocked(key string, member gameplayPeerSession) error {
	now := e.now()
	if member.trapperStealthReadyAt.IsZero() {
		member.trapperStealthReadyAt = now.Add(member.trapperStealthCooldownAt(now))
		e.registry.sessions[key] = member
		return nil
	}
	if now.Before(member.trapperStealthReadyAt) {
		return nil
	}
	isEntering := !member.isTrapperStealthed
	packets, err := trapperStealthPackets(member.deployedObjectID, isEntering, !member.isShadowCloaked())
	if err != nil {
		return fmt.Errorf("arenaStealth: %w", err)
	}
	member.isTrapperStealthed = isEntering
	delay := trapperStealthDuration
	if !isEntering {
		delay = member.trapperStealthCooldownAt(now)
	}
	member.trapperStealthReadyAt = now.Add(delay)
	e.registry.sessions[key] = member
	e.registry.queueArenaForcePulsePacketsLocked(member.binding.GameID, packets)
	return nil
}

func (e *gameplayPeerSession) retireArenaKillPassive(creatureIndex uint32, objectID uint32) [][]byte {
	e.resetPassiveKill(creatureIndex)
	if e.deployedObjectID == objectID {
		e.resetFireRavagerBasic(creatureIndex)
		e.trapperStealthReadyAt = time.Time{}
	}
	if e.soulRavagerOwnerObjectID != objectID {
		return nil
	}
	packets, err := e.clearSoulRavagerPresentation()
	if err != nil {
		log.Printf("Arena defeated soul presentation source=%d: %v", objectID, err)
	}
	return packets
}

// Build 103 chunk 312 refreshes Arboreal Might on nearby opposing deaths.
func (e *gameplaySessionRegistry) refreshArenaArborealMightLocked(gameID uint32, team uint16,
	position game.Vec3, at time.Time, timestamp uint64,
) [][]byte {
	var packets [][]byte
	for key, member := range e.sessions {
		if member.binding.Mode != game.ModeArena || member.binding.GameID != gameID ||
			member.binding.Team == team || !member.isArenaCombatActive || member.deployedHitPoint() <= 0 {
			continue
		}
		run := member.arborealMightModifier()
		if run == nil || !at.Before(run.expiresAt) {
			continue
		}
		err := member.advancePlayerPosition(at, raknet.Vector3{})
		if err != nil {
			if e.logger != nil {
				e.logger.Printf("Arena Arboreal Might position failed object=%d: %v", run.objectID, err)
			}
			continue
		}
		e.sessions[key] = member
		if game.Vec3(member.playerPosition).Sub(position).Length() >= 20 {
			continue
		}
		packet, err := raknet.MarshalApplication(raknet.ModifierUpdatedMessage{
			TargetID: run.objectID, InstanceID: run.instanceID,
			StartMilliseconds: int64(timestamp), StackCount: run.stackCount,
		})
		if err != nil {
			if e.logger != nil {
				e.logger.Printf("Arena Arboreal Might refresh failed object=%d: %v", run.objectID, err)
			}
			continue
		}
		run.expiresAt = at.Add(run.duration)
		packets = append(packets, packet)
	}
	return packets
}

// Call after the damage owner has saved its session copy. Delayed attacks
// retain their combat credit, but cannot grant a new hero the old hero's souls.
func (e *gameplaySessionRegistry) applyArenaKillPassiveLocked(source gameplayPeerSession, sourceObjectID uint32) {
	match := e.arenaMatches[source.binding.GameID]
	if source.binding.Mode != game.ModeArena || match == nil || !match.isCombatActive {
		return
	}
	for key, member := range e.sessions {
		if member.binding.GameID != source.binding.GameID || member.binding.UserID != source.binding.UserID ||
			member.binding.Mode != game.ModeArena || member.generation != source.generation ||
			member.transportGeneration != source.transportGeneration || member.squad != source.squad ||
			member.deployedObjectID != sourceObjectID || member.deployedHitPoint() <= 0 {
			continue
		}
		charmPackets, charmErr := e.applyHeroCharmLocked(&member)
		if charmErr != nil && e.logger != nil {
			e.logger.Printf("Arena charm reward source=%d: %v", sourceObjectID, charmErr)
		}
		e.sessions[key] = member
		e.queueFieldMedicRealmPacketsLocked(nil, source.binding.GameID, charmPackets)
		member = e.sessions[key]
		stack, isChanged := member.applyPassiveKill()
		if !isChanged {
			return
		}
		packets, err := member.syncSoulRavagerPresentation(e)
		e.sessions[key] = member
		if err != nil && e.logger != nil {
			e.logger.Printf("Arena kill passive presentation source=%d: %v", sourceObjectID, err)
		}
		for recipientKey, recipient := range e.sessions {
			if recipient.binding.Mode != game.ModeArena || recipient.binding.GameID != source.binding.GameID {
				continue
			}
			recipient.queuePackets(packets)
			e.sessions[recipientKey] = recipient
		}
		if e.logger != nil {
			e.logger.Printf("Arena kill passive source=%d stack=%d", sourceObjectID, stack)
		}
		return
	}
}
