package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

type sinkholeField struct {
	expiresAt time.Time
	radius    float32
}

func marshalGravityField(objectID uint32, field zonenpc.GravityField) ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.GravityForceUpdateMessage{
		ObjectID: objectID, Radius: &field.Radius, Force: &field.Force, ForceForMover: &field.ForceForMover,
	})
	if err != nil {
		return nil, fmt.Errorf("gravityFieldEncode: %w", err)
	}
	return packet, nil
}

type sinkholeWind struct {
	objectID   uint32
	sourceID   uint32
	slot       uint8
	isAttached bool
}

// Build 103 applies movement from the well's GravityForce component.
// Contact tracking owns the separate wind effect on each affected hero.
func (e gameplayPendingRuntime) updateSinkholeContactLocked(
	member *gameplayPeerSession, now time.Time,
) ([][]byte, error) {
	isFieldTracked := false
	for _, peer := range e.registry.sessions {
		if peer.zone == member.zone && len(peer.campaignNPCSinkholeFields) > 0 {
			isFieldTracked = true
			break
		}
	}
	if !isFieldTracked && !member.sinkholeWind.isAttached {
		return nil, nil
	}
	position := game.Vec3(member.playerPosition)
	if member.playerMotion != nil {
		sampled, err := member.playerMotion.SamplePosition(now)
		if err != nil {
			return nil, fmt.Errorf("sinkholePosition: %w", err)
		}
		position = game.Vec3(sampled)
	}
	sourceID := uint32(0)
	isEligible := member.deployedObjectID != 0 && member.deployedHitPoint() > 0 &&
		!member.isHeroSelectionPending && !e.damage.npc.isTargetStatusImmuneLocked(member, member.deployedObjectID)
	for _, peer := range e.registry.sessions {
		if !isEligible || peer.zone != member.zone {
			continue
		}
		for objectID, field := range peer.campaignNPCSinkholeFields {
			source, isFound := member.zone.NPCs().NPC(objectID)
			if !now.Before(field.expiresAt) || !isFound || source.IsDefeated {
				continue
			}
			delta := source.Plan.Position.Sub(position)
			if delta.Length() > field.radius {
				continue
			}
			if sourceID == 0 || objectID < sourceID {
				sourceID = objectID
			}
		}
	}
	packets, err := member.updateSinkholeWind(sourceID, e.effectPool)
	if err != nil {
		return nil, fmt.Errorf("sinkholeWind: %w", err)
	}
	return packets, nil
}

func (e *gameplayPeerSession) updateSinkholeWind(sourceID uint32, effectPool *attachedEffectPool) ([][]byte, error) {
	packets := make([][]byte, 0, 2)
	wind := e.sinkholeWind
	if wind.isAttached && (sourceID != wind.sourceID || wind.objectID != e.deployedObjectID) {
		packet, err := npcraknet.ForcedMovementEffect(wind.objectID, wind.slot, "", true)
		if err != nil {
			return nil, fmt.Errorf("windRemove: %w", err)
		}
		if effectPool != nil {
			isReleased := effectPool.Release(wind.objectID, wind.slot)
			if !isReleased {
				// Cleanup must still reach the client after slot reclamation.
			}
		}
		e.sinkholeWind = sinkholeWind{}
		packets = append(packets, packet)
	}
	if sourceID == 0 || e.sinkholeWind.isAttached || effectPool == nil {
		return packets, nil
	}
	slot, isAllocated := effectPool.Allocate(e.deployedObjectID)
	if !isAllocated {
		return packets, nil
	}
	e.sinkholeWind = sinkholeWind{objectID: e.deployedObjectID, sourceID: sourceID, slot: slot, isAttached: true}
	packet, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
		ObjectID: e.deployedObjectID, SecondaryObjectID: sourceID,
		Slot: slot + 1, Asset: util.HashID("gravity_orb_wind.ServerEventDef"), IsForceAttached: true,
	})
	if err != nil {
		return nil, fmt.Errorf("windAttach: %w", err)
	}
	return append(packets, packet), nil
}

// The action may belong to a different connection than the killing player.
// Retire every owner in the shared zone, including the affected heroes.
func (e campaignDamageRuntime) stopSinkholeFields(sessionKey string, generation uint64, objectID uint32) ([][]byte, error) {
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	source, isFound := e.registry.sessions[sessionKey]
	if !isFound || source.generation != generation || source.zone == nil {
		return nil, nil
	}
	packets := make([][]byte, 0)
	isFieldActive := false
	for key, member := range e.registry.sessions {
		if member.zone != source.zone {
			continue
		}
		if _, isTracked := member.campaignNPCSinkholeFields[objectID]; isTracked {
			isFieldActive = true
			delete(member.campaignNPCSinkholeFields, objectID)
		}
		packet, err := member.stopCampaignSinkholeEffect(objectID, e.effectPool)
		if err != nil {
			return nil, fmt.Errorf("sinkholeSourceRemove: %w", err)
		}
		if len(packet) > 0 {
			packets = append(packets, packet)
		}
		e.registry.sessions[key] = member
	}
	if isFieldActive {
		source.zone.NPCs().SetGravityField(objectID, zonenpc.GravityField{})
		packet, err := marshalGravityField(objectID, zonenpc.GravityField{})
		if err != nil {
			return nil, fmt.Errorf("sinkholeDeactivate: %w", err)
		}
		packets = append(packets, packet)
	}
	pending := gameplayPendingRuntime{registry: e.registry, effectPool: e.effectPool, damage: e}
	for key, member := range e.registry.sessions {
		if member.zone != source.zone {
			continue
		}
		cleanupPackets, err := pending.updateSinkholeContactLocked(&member, e.npc.now())
		if err != nil {
			return nil, fmt.Errorf("sinkholeTargetRemove: %w", err)
		}
		packets = append(packets, cleanupPackets...)
		e.registry.sessions[key] = member
	}
	return packets, nil
}
