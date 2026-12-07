package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	zoneeffect "github.com/darkspinnet/darkspin/server/zone/effect"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
)

type nomadDragContact struct {
	fields map[uint32]struct{}
	slow   graviticSlow
	poll   uint64
}

// Each installed RunSphere remembers its own entries, but requests a Unique
// modifier. A new sphere replaces the old modifier; a departing sphere
// removes the current handle even when another sphere still contains it.
func (e *gameplayPeerSession) graviticActorContact(fields []graviticField, objectID uint32, position game.Vec3) graviticSlow {
	previous := e.nomadDragContacts[objectID]
	var fieldsInside map[uint32]struct{}
	var entering, stabilizer graviticSlow
	for _, field := range fields {
		if field.position.Sub(position).Length() >= field.radius {
			continue
		}
		if !field.slow.isNomadDrag {
			if field.slow.movement < stabilizer.movement {
				stabilizer = field.slow
			}
			continue
		}
		if fieldsInside == nil {
			fieldsInside = make(map[uint32]struct{})
		}
		fieldsInside[field.slow.fieldID] = struct{}{}
		if _, isRetained := previous.fields[field.slow.fieldID]; !isRetained && field.slow.fieldID > entering.fieldID {
			entering = field.slow
		}
	}
	if len(fieldsInside) == 0 {
		delete(e.nomadDragContacts, objectID)
		return stabilizer
	}
	retained := previous.slow
	for fieldID := range previous.fields {
		if _, isInside := fieldsInside[fieldID]; !isInside {
			retained = graviticSlow{}
			break
		}
	}
	if entering.fieldID != 0 {
		retained = entering
	}
	if e.nomadDragContacts == nil {
		e.nomadDragContacts = make(map[uint32]nomadDragContact)
	}
	e.nomadDragContacts[objectID] = nomadDragContact{fields: fieldsInside, slow: retained, poll: e.nomadDragPoll}
	if retained.isNomadDrag {
		return retained
	}
	return stabilizer
}

func (e *gameplayPeerSession) pruneNomadDragContacts() {
	for objectID, contact := range e.nomadDragContacts {
		if contact.poll != e.nomadDragPoll {
			delete(e.nomadDragContacts, objectID)
		}
	}
}

func (e gameplayPendingRuntime) updateNomadDragCompanionsLocked(member *gameplayPeerSession,
	fields []graviticField, now time.Time,
) ([][]byte, error) {
	guid := util.HashID("NomadDragSphere")
	desired := make(map[uint32]graviticSlow)
	for _, actor := range member.zone.Companion().Snapshots() {
		if !isPartyCompanionOwner(actor, *member) || !actor.IsCombatant || actor.IsIntangible || actor.HitPoint <= 0 {
			continue
		}
		slow := member.graviticActorContact(fields, actor.ObjectID, actor.PositionAt(now))
		if slow.isNomadDrag {
			desired[actor.ObjectID] = slow
		}
	}
	var packets [][]byte
	for _, run := range member.campaignNPCModifiers {
		if run.record.GUID != guid {
			continue
		}
		objectID := run.record.TargetObjectID
		if desired[objectID].fieldID == run.record.SourceObjectID {
			delete(desired, objectID)
			continue
		}
		deleted, err := e.removeNomadDragCompanionLocked(member, run, now)
		if err != nil {
			return packets, fmt.Errorf("dragCompanionRemove: %w", err)
		}
		packets = append(packets, deleted...)
	}
	for objectID, slow := range desired {
		created, err := e.addNomadDragCompanionLocked(member, objectID, slow, guid, now)
		if err != nil {
			return packets, fmt.Errorf("dragCompanionAdd: %w", err)
		}
		packets = append(packets, created...)
	}
	return packets, nil
}

func (e gameplayPendingRuntime) addNomadDragCompanionLocked(member *gameplayPeerSession, objectID uint32,
	slow graviticSlow, guid uint32, now time.Time,
) ([][]byte, error) {
	actor, isFound := member.zone.Companion().RefreshMovement(objectID, now)
	if !isFound || actor.HitPoint <= 0 {
		return nil, nil
	}
	run, err := newCampaignNPCModifierRun(e.modifierPool)
	if err != nil {
		return nil, fmt.Errorf("dragCompanionAllocate: %w", err)
	}
	run.record = zoneeffect.Modifier{
		InstanceID: run.instanceID, GUID: guid, SourceObjectID: slow.fieldID,
		TargetObjectID: objectID, Rank: slow.rank, Kind: zoneeffect.ModifierKindDebuff,
		IsIndefinite: true, StackCount: 1, MovementSpeedBuff: slow.movement, AttackSpeed: slow.attack,
	}
	packet, err := effectraknet.ModifierCreate(effectraknet.ModifierCreateRequest{
		SourceObjectID: slow.fieldID, TargetObjectID: objectID, ModifierID: guid,
		InstanceID: run.instanceID, Rank: run.record.Rank, Timestamp: 1, IsIndefinite: true,
	})
	if err == nil {
		err = member.trackCampaignNPCModifier(run)
	}
	if err == nil {
		err = member.zone.Effect().Put(run.record)
	}
	if err != nil {
		member.untrackCampaignNPCModifier(run)
		isCreated, releaseErr := run.release(e.modifierPool)
		if isCreated {
			return nil, errors.New("inactive Nomad Drag modifier was already published")
		}
		return nil, fmt.Errorf("dragCompanionCreate: %w", errors.Join(err, releaseErr))
	}
	run.create()
	return nomadDragCompanionAttributes(member, objectID, now, packet)
}

func (e gameplayPendingRuntime) removeNomadDragCompanionLocked(member *gameplayPeerSession,
	run *campaignNPCModifierRun, now time.Time,
) ([][]byte, error) {
	objectID := run.record.TargetObjectID
	packet, err := effectraknet.ModifierDelete(objectID, run.instanceID)
	if err != nil {
		return nil, fmt.Errorf("dragCompanionDelete: %w", err)
	}
	actor, isFound := member.zone.Companion().RefreshMovement(objectID, now)
	isCreated, err := run.release(e.modifierPool)
	if err != nil {
		return nil, fmt.Errorf("dragCompanionRelease: %w", err)
	}
	member.zone.Effect().Remove(run.instanceID)
	member.untrackCampaignNPCModifier(run)
	if !isCreated || !isFound {
		return nil, nil
	}
	if actor.HitPoint <= 0 {
		return [][]byte{packet}, nil
	}
	return nomadDragCompanionAttributes(member, objectID, now, packet)
}

func nomadDragCompanionAttributes(member *gameplayPeerSession, objectID uint32, now time.Time, modifierPacket []byte) ([][]byte, error) {
	packets := [][]byte{modifierPacket}
	movement, isMovementFound := member.zone.Companion().MovementSpeedBuff(objectID, now)
	attack, isAttackFound := member.zone.Companion().EffectiveAttackSpeed(objectID, now)
	if !isMovementFound || !isAttackFound {
		return packets, nil
	}
	packet, err := raknet.MarshalApplication(raknet.AttributeDataUpdateMessage{
		ObjectID: objectID, Value: map[uint8]float32{23: attack, 48: movement},
	})
	if err != nil {
		return packets, fmt.Errorf("dragCompanionAttribute: %w", err)
	}
	return append(packets, packet), nil
}
