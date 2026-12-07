package gameplay

import (
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/zone"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
)

func scheduleFieldMedicExpiry(runtime campaignAbilityCommandRuntime, expiresAt time.Time, execute func()) (raknet.CancelSchedule, error) {
	if runtime.registry == nil || runtime.registry.timer == nil {
		return nil, errors.New("field medic expiry timer unavailable")
	}
	cancel, err := runtime.registry.timer.Schedule(max(time.Duration(0), expiresAt.Sub(runtime.now())), execute)
	if err != nil {
		return nil, fmt.Errorf("expiryTimer: %w", err)
	}
	if cancel == nil {
		return nil, errors.New("field medic expiry cancellation unavailable")
	}
	return cancel, nil
}

func (e *fieldMedicHeroBuffRun) retire(peerSession *gameplayPeerSession, pool *modifierPool) ([][]byte, error) {
	if e == nil || peerSession == nil {
		return nil, nil
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	if e.isRetired {
		return nil, nil
	}
	deletePacket, err := effectraknet.ModifierDelete(e.targetObjectID, e.instanceID)
	if err != nil {
		return nil, fmt.Errorf("heroDelete: %w", err)
	}
	isCapacityBuff := e.maximumHitPoint > 0
	var oldMaximum float32
	if isCapacityBuff && !e.isCompanion {
		oldMaximum = peerSession.characterHitPointMaximum(e.creatureIndex)
	}
	err = e.remove(peerSession)
	if err != nil {
		return nil, fmt.Errorf("heroRemove: %w", err)
	}
	if e.cancel != nil {
		e.cancel()
		e.cancel = nil
	}
	e.isRetired = true
	var retirementErr error
	if !e.isCompanion && peerSession.squad != nil {
		maximumHitPoint := peerSession.characterHitPointMaximum(e.creatureIndex)
		character, isFound := peerSession.squad.Character(e.creatureIndex)
		nextHitPoint := rescaledResource(character.HitPoints, oldMaximum, maximumHitPoint)
		if isFound && character.HitPoints != nextHitPoint {
			isGameOver, clampErr := peerSession.setCampaignCharacterHitPoints(e.creatureIndex, nextHitPoint)
			if clampErr != nil {
				retirementErr = errors.Join(retirementErr, fmt.Errorf("heroClamp: %w", clampErr))
			} else if isGameOver && character.HitPoints > 0 {
				retirementErr = errors.Join(retirementErr, errors.New("health capacity change exhausted squad"))
			}
		}
		syncErr := peerSession.syncZoneHero()
		if syncErr != nil {
			retirementErr = errors.Join(retirementErr, fmt.Errorf("heroSync: %w", syncErr))
		}
		if isCapacityBuff {
			checkpointErr := peerSession.syncZoneSquadCheckpoint()
			if checkpointErr != nil {
				retirementErr = errors.Join(retirementErr, fmt.Errorf("heroCheckpoint: %w", checkpointErr))
			}
		}
	}
	if inventory := e.inventory(); inventory != nil {
		inventory.Remove(e.instanceID)
	}
	packets := [][]byte{deletePacket}
	resourcePackets, resourceErr := fieldMedicTargetResourcePackets(*peerSession, e)
	if resourceErr != nil {
		retirementErr = errors.Join(retirementErr, fmt.Errorf("heroResource: %w", resourceErr))
	} else {
		packets = append(packets, resourcePackets...)
	}
	if retirementErr != nil {
		return packets, fmt.Errorf("heroRetirement: %w", retirementErr)
	}
	return packets, nil
}

// Call before session removal, recipient teardown, or retained pet capture.
// Both natural expiry and early retirement queue into the original zone while
// the registry lock serializes recipient stats and surviving peers' delivery.
func (e *gameplaySessionRegistry) retireFieldMedicBuffsLocked(peerSession *gameplayPeerSession, pool *modifierPool) {
	heroPackets, heroErr := peerSession.stopFieldMedicHeroBuffs(pool)
	companionPackets, companionErr := peerSession.stopFieldMedicCompanionBuffs(pool)
	packets := append(heroPackets, companionPackets...)
	peerSession.queueCampaignPackets(packets)
	e.queueAbilityFieldMedicPacketsLocked(*peerSession, packets, peerSession.binding.UserID)
	peerSession.releaseFieldMedicBuffs(pool)
	for _, retirementErr := range []error{heroErr, companionErr} {
		if retirementErr != nil && e.logger != nil {
			e.logger.Printf("RakNet Field Medic retirement failed user=%d: %v", peerSession.binding.UserID, retirementErr)
		}
	}
}

func (e *fieldMedicHeroBuffRun) release(pool *modifierPool) error {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	if !e.isRetired || e.isReleased || pool == nil {
		return nil
	}
	err := pool.Release(e.instanceID)
	if err != nil {
		return fmt.Errorf("heroRelease: %w", err)
	}
	e.isReleased = true
	return nil
}

func (e *fieldMedicHeroBuffRun) retireMissingRecipient() ([][]byte, error) {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	if e.isRetired {
		return nil, nil
	}
	packet, err := effectraknet.ModifierDelete(e.targetObjectID, e.instanceID)
	if err != nil {
		return nil, fmt.Errorf("missingDelete: %w", err)
	}
	if e.cancel != nil {
		e.cancel()
		e.cancel = nil
	}
	// Recipient removal retires its stat storage. Never subtract an old run
	// from a replacement member that happens to reuse the same hero object ID.
	if inventory := e.inventory(); inventory != nil {
		inventory.Remove(e.instanceID)
	}
	e.isRetired = true
	return [][]byte{packet}, nil
}

func (e *fieldMedicHeroBuffRun) retryRetirement(runtime campaignAbilityCommandRuntime, execute func()) {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	if e.isRetired {
		return
	}
	cancel, err := scheduleFieldMedicExpiry(runtime, runtime.now().Add(time.Second), execute)
	if err != nil {
		if runtime.logger != nil {
			runtime.logger.Printf("RakNet Field Medic hero retirement retry failed instance=%d: %v", e.instanceID, err)
		}
		return
	}
	e.cancel = cancel
}

func (e *fieldMedicCompanionBuffRun) retire() ([][]byte, error) {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	if e.isRetired {
		return nil, nil
	}
	packet, err := effectraknet.ModifierDelete(e.targetObjectID, e.instanceID)
	if err != nil {
		return nil, fmt.Errorf("companionDelete: %w", err)
	}
	if e.cancel != nil {
		e.cancel()
		e.cancel = nil
	}
	if e.zone != nil {
		actor, isFound := e.zone.Companion().Snapshot(e.targetObjectID)
		if isFound && actor.UserID == e.userID && actor.PeerGeneration == e.generation &&
			actor.OwnerObjectID == e.ownerObjectID {
			e.zone.Companion().ClearBuffModifier(e.targetObjectID, e.instanceID)
		}
		e.zone.Effect().Remove(e.instanceID)
	}
	e.isRetired = true
	return [][]byte{packet}, nil
}

func (e *fieldMedicCompanionBuffRun) release(pool *modifierPool) error {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	if !e.isRetired || e.isReleased || pool == nil {
		return nil
	}
	err := pool.Release(e.instanceID)
	if err != nil {
		return fmt.Errorf("companionRelease: %w", err)
	}
	e.isReleased = true
	return nil
}

func (e *fieldMedicCompanionBuffRun) retryRetirement(runtime campaignAbilityCommandRuntime, execute func()) {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	if e.isRetired {
		return
	}
	cancel, err := scheduleFieldMedicExpiry(runtime, runtime.now().Add(time.Second), execute)
	if err != nil {
		if runtime.logger != nil {
			runtime.logger.Printf("RakNet Field Medic pet retirement retry failed instance=%d: %v", e.instanceID, err)
		}
		return
	}
	e.cancel = cancel
}

func (e *gameplaySessionRegistry) queueFieldMedicPacketsLocked(originalZone *zone.Zone, packets [][]byte, excludedUserIDs ...uint64) {
	if originalZone == nil || len(packets) == 0 {
		return
	}
	for sessionKey, candidate := range e.sessions {
		if candidate.zone != originalZone || candidate.isZoneTerminal() {
			continue
		}
		if len(excludedUserIDs) == 1 && candidate.binding.UserID == excludedUserIDs[0] {
			continue
		}
		candidate.queueCampaignPackets(packets)
		e.sessions[sessionKey] = candidate
	}
}

func (e *gameplaySessionRegistry) queueAbilityFieldMedicPacketsLocked(source gameplayPeerSession, packets [][]byte, excludedUserIDs ...uint64) {
	e.queueFieldMedicRealmPacketsLocked(source.zone, arenaAbilityGameID(source), packets, excludedUserIDs...)
}

func (e *gameplaySessionRegistry) queueFieldMedicRealmPacketsLocked(world *zone.Zone, arenaGameID uint32, packets [][]byte, excludedUserIDs ...uint64) {
	if arenaGameID == 0 {
		e.queueFieldMedicPacketsLocked(world, packets, excludedUserIDs...)
		return
	}
	if len(packets) == 0 {
		return
	}
	for key, member := range e.sessions {
		if member.binding.Mode != game.ModeArena || member.binding.GameID != arenaGameID ||
			(len(excludedUserIDs) == 1 && member.binding.UserID == excludedUserIDs[0]) {
			continue
		}
		member.queuePackets(packets)
		e.sessions[key] = member
	}
}

func rollbackFieldMedicHeroBuff(peerSession *gameplayPeerSession, run *fieldMedicHeroBuffRun, pool *modifierPool) error {
	run.mutex.Lock()
	defer run.mutex.Unlock()
	if run.cancel != nil {
		run.cancel()
		run.cancel = nil
	}
	removeErr := run.remove(peerSession)
	inventory := run.inventory()
	if inventory != nil {
		inventory.Remove(run.instanceID)
	}
	delete(peerSession.fieldMedicHeroBuffs, run.instanceID)
	var syncErr error
	if !run.isCompanion {
		syncErr = peerSession.syncZoneHero()
	}
	releaseErr := pool.Release(run.instanceID)
	run.isRetired = true
	run.isReleased = releaseErr == nil
	rollbackErr := errors.Join(removeErr, syncErr, releaseErr)
	if rollbackErr != nil {
		return fmt.Errorf("heroRollback: %w", rollbackErr)
	}
	return nil
}

func (e *gameplayPeerSession) releaseFieldMedicBuffs(pool *modifierPool) {
	for instanceID, run := range e.fieldMedicHeroBuffs {
		releaseErr := run.release(pool)
		if releaseErr != nil {
			log.Printf("RakNet Field Medic hero release failed instance=%d: %v", instanceID, releaseErr)
		}
		if run.isRetired {
			delete(e.fieldMedicHeroBuffs, instanceID)
		}
	}
	for instanceID, run := range e.fieldMedicCompanionBuffs {
		releaseErr := run.release(pool)
		if releaseErr != nil {
			log.Printf("RakNet Field Medic companion release failed instance=%d: %v", instanceID, releaseErr)
		}
		if run.isRetired {
			delete(e.fieldMedicCompanionBuffs, instanceID)
		}
	}
}
