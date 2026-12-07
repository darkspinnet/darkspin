package gameplay

import (
	"fmt"
	"time"

	zoneeffect "github.com/darkspinnet/darkspin/server/zone/effect"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
)

type campaignNPCDispelResult struct {
	packets  [][]byte
	isPurged bool
}

func (e *gameplaySessionRegistry) hasCampaignNPCDebuffLocked(member gameplayPeerSession, objectID uint32, at time.Time) bool {
	if member.zone.NPCs().HasDebuff(objectID, at) || e.hasCloudPoisonLocked(member.zone.NPCs(), objectID) ||
		e.hasFixtureBurnLocked(member.zone.NPCs(), objectID) {
		return true
	}
	for _, modifier := range member.zone.Effect().Snapshot() {
		if modifier.TargetObjectID == objectID && modifier.Kind == zoneeffect.ModifierKindDebuff &&
			(modifier.IsIndefinite || at.Before(modifier.ExpiresAt)) {
			return true
		}
	}
	return false
}

// Retire live producers with their debuffs. Clearing only the actor's scalar
// contributions would let a retained burn or control callback run again.
func (e *gameplaySessionRegistry) purgeCampaignNPCDebuffsLocked(member gameplayPeerSession, objectID uint32, pool *modifierPool) (campaignNPCDispelResult, error) {
	result := campaignNPCDispelResult{}
	world := member.zone
	npc := world.NPCs()
	isFirePurged, err := e.retireFireVulnerabilityLocked(world, objectID)
	if err != nil {
		return result, fmt.Errorf("cleanseFire: %w", err)
	}
	isAuraPurged, err := e.retireTargetAuraModifiersLocked(world, objectID)
	if err != nil {
		return result, fmt.Errorf("cleanseAura: %w", err)
	}
	result.isPurged = isFirePurged || isAuraPurged
	fixturePackets, err := e.retireFixtureBurnsLocked(npc, objectID, pool)
	result.packets = append(result.packets, fixturePackets...)
	if err != nil {
		return result, fmt.Errorf("cleanseFixture: %w", err)
	}
	cloudPackets, err := e.retireCloudPoisonLocked(npc, objectID, pool)
	result.packets = append(result.packets, cloudPackets...)
	if err != nil {
		return result, fmt.Errorf("cleanseCloud: %w", err)
	}
	result.packets = append(result.packets, e.retireTargetInfectionRootsLocked(npc, objectID)...)
	beastPacket, err := e.retireBeastVulnerabilityLocked(npc, world.Effect(), objectID, pool)
	if err != nil {
		return result, fmt.Errorf("cleanseBeast: %w", err)
	}
	if beastPacket != nil {
		result.packets = append(result.packets, beastPacket)
	}
	basicPackets, err := e.retireTargetBasicModifiersLocked(member, objectID, pool, true)
	result.packets = append(result.packets, basicPackets...)
	if err != nil {
		return result, fmt.Errorf("cleanseBasic: %w", err)
	}
	for _, modifier := range world.Effect().Snapshot() {
		if modifier.TargetObjectID != objectID || modifier.Kind != zoneeffect.ModifierKindDebuff {
			continue
		}
		packet, err := e.retireTrackedNPCDebuffLocked(member, modifier, pool)
		if err != nil {
			return result, fmt.Errorf("cleanseTracked: %w", err)
		}
		if packet != nil {
			result.packets = append(result.packets, packet)
		}
	}
	isStatusPurged := npc.PurgeDebuffs(objectID)
	e.reconcileNPCChronoLocked(world, objectID)
	result.isPurged = result.isPurged || isStatusPurged || len(result.packets) > 0
	return result, nil
}

func (e *gameplaySessionRegistry) retireTrackedNPCDebuffLocked(member gameplayPeerSession, modifier zoneeffect.Modifier, pool *modifierPool) ([]byte, error) {
	for key, observer := range e.sessions {
		if observer.zone != member.zone || observer.campaignNPCModifiers[modifier.InstanceID] == nil {
			continue
		}
		packet, err := retireOwnedNPCDebuffLocked(&observer, modifier, pool)
		e.sessions[key] = observer
		if err != nil {
			return nil, fmt.Errorf("cleanseActiveOwner: %w", err)
		}
		return packet, nil
	}
	for _, retained := range e.retainedSessions {
		if retained.peerSession.zone != member.zone || retained.peerSession.campaignNPCModifiers[modifier.InstanceID] == nil {
			continue
		}
		packet, err := retireOwnedNPCDebuffLocked(&retained.peerSession, modifier, pool)
		if err != nil {
			return nil, fmt.Errorf("cleanseRetainedOwner: %w", err)
		}
		return packet, nil
	}
	return nil, nil
}

func retireOwnedNPCDebuffLocked(owner *gameplayPeerSession, modifier zoneeffect.Modifier, pool *modifierPool) ([]byte, error) {
	run := owner.campaignNPCModifiers[modifier.InstanceID]
	packet, err := effectraknet.ModifierDelete(modifier.TargetObjectID, modifier.InstanceID)
	if err != nil {
		return nil, fmt.Errorf("cleanseDelete: %w", err)
	}
	isCreated, isDeferred, err := retireFixtureRunLocked(run, pool)
	if err != nil {
		return nil, fmt.Errorf("cleanseRelease: %w", err)
	}
	if isDeferred {
		return nil, nil
	}
	if run.cancel != nil {
		run.cancel()
		run.cancel = nil
	}
	owner.untrackCampaignNPCModifier(run)
	owner.zone.Effect().Remove(modifier.InstanceID)
	if !isCreated {
		return nil, nil
	}
	return packet, nil
}
