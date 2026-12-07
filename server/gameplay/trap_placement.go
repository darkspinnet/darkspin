package gameplay

import (
	"fmt"
	"time"
)

func (e heroTrapSchedule) spawnManual() ([][]byte, error) {
	registry := e.runtime.registry
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	member, isFound := registry.sessions[e.sessionKey]
	if !e.isCurrent(member, isFound) || e.run.isPlaced {
		return nil, nil
	}
	at := e.runtime.now()
	if member.deployedObjectID != e.sourceObjectID || member.deployedCreatureIndex != e.creatureIndex ||
		member.deployedHitPoint() <= 0 || member.isHeroSelectionPending || member.isZoneTerminal() ||
		member.zone == nil || !member.zone.IsActive() || member.zone.Companion() == nil ||
		!member.abilityReleaseSession().IsCurrent(e.releaseReservation) || member.isEnemyStunActive(at) ||
		member.isEnemySleepActive(at) || member.isEnemyFearActive(at) {
		return e.interruptPlacementLocked(member, at, nil)
	}
	spawnPackets, err := e.spawnPresentation(e.placementActor)
	if err != nil {
		return e.interruptPlacementLocked(member, at, err)
	}
	if e.placementActor != nil {
		err = member.zone.Companion().Put(*e.placementActor)
		if err != nil {
			return e.interruptPlacementLocked(member, at, err)
		}
	}
	paymentPackets, err := e.payment.pay(&member, at)
	if err != nil {
		if e.placementActor != nil {
			member.zone.Companion().Remove(e.objectID)
		}
		return e.interruptPlacementLocked(member, at, err)
	}
	e.run.isPlaced = true
	// Put payment and creation in the same reliable presentation queue, with
	// the cooldown update visible only to the caster.
	packets := append(paymentPackets, spawnPackets...)
	member.queueCampaignPackets(packets)
	registry.sessions[e.sessionKey] = member
	presentations := gameplayPeerPresentationPackets(packets)
	for key, candidate := range registry.sessions {
		if key == e.sessionKey || candidate.zone != member.zone || candidate.isRejoinPending ||
			!candidate.isCampaignPresentationAvailable() {
			continue
		}
		candidate.queueCampaignPackets(presentations)
		registry.sessions[key] = candidate
	}
	return nil, nil
}

func (e heroTrapSchedule) interruptPlacementLocked(member gameplayPeerSession, at time.Time, cause error) ([][]byte, error) {
	e.run.Stop()
	delete(member.heroTraps, e.objectID)
	registry := e.runtime.registry
	if cause != nil && registry.logger != nil {
		registry.logger.Printf("Campaign %s placement failed object=%d: %v", e.definition.Name, e.objectID, cause)
	}
	if member.deployedObjectID != e.sourceObjectID || member.deployedHitPoint() <= 0 ||
		!member.abilityReleaseSession().IsCurrent(e.releaseReservation) {
		registry.sessions[e.sessionKey] = member
		return nil, nil
	}
	member.abilityReleaseSession().Rollback(e.releaseReservation)
	registry.sessions[e.sessionKey] = member
	timestamp := advanceHeroArrivalTimestamp(e.packet.SourceTime, e.payment.activation, at)
	packets, err := targetedAreaInterruptedPackets(e.sourceObjectID, timestamp, e.releasePacket)
	if err != nil {
		return nil, fmt.Errorf("trapInterrupted: %w", err)
	}
	return packets, nil
}
