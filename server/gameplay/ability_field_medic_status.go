package gameplay

import (
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	zoneeffect "github.com/darkspinnet/darkspin/server/zone/effect"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// Build-103 SleepModifier and Exhausted end on TookDamage, including DoT.
// SleepingCloud_SleepModifier has its own authored descriptor filter instead.
func (e *gameplaySessionRegistry) wakeTransferredSleepLocked(
	originalZone *zone.Zone, objectID uint32, pool *modifierPool,
) error {
	runsByIDs := make(map[uint32]*campaignNPCModifierRun)
	for _, member := range e.sessions {
		if member.zone != originalZone {
			continue
		}
		for instanceID, run := range member.campaignNPCModifiers {
			runsByIDs[instanceID] = run
		}
	}
	for _, retained := range e.retainedSessions {
		if retained.peerSession.zone != originalZone {
			continue
		}
		for instanceID, run := range retained.peerSession.campaignNPCModifiers {
			runsByIDs[instanceID] = run
		}
	}
	runs := make([]*campaignNPCModifierRun, 0)
	packets := make([][]byte, 0)
	for instanceID, run := range runsByIDs {
		if run == nil || run.record.TargetObjectID != objectID ||
			run.record.GUID != util.HashID("SleepModifier") && run.record.GUID != exhaustedModifierID ||
			!run.isActive() {
			continue
		}
		packet, err := effectraknet.ModifierDelete(objectID, instanceID)
		if err != nil {
			return fmt.Errorf("transferWakeDelete: %w", err)
		}
		runs = append(runs, run)
		packets = append(packets, packet)
	}
	// Preflight every deletion, then queue before releasing any handle so a
	// new allocation cannot overtake its old deletion on an outgoing queue.
	for candidateKey, candidate := range e.sessions {
		if candidate.zone != originalZone {
			continue
		}
		candidate.queuePackets(packets)
		e.sessions[candidateKey] = candidate
	}
	var wakeErr error
	for _, run := range runs {
		if run.record.GUID == util.HashID("SleepModifier") {
			originalZone.NPCs().ClearSleepModifier(objectID, run.instanceID)
		}
		originalZone.Effect().Remove(run.instanceID)
		if run.cancel != nil {
			run.cancel()
			run.cancel = nil
		}
		for sessionKey, member := range e.sessions {
			if member.zone == originalZone {
				member.untrackCampaignNPCModifier(run)
				e.sessions[sessionKey] = member
			}
		}
		for _, retained := range e.retainedSessions {
			if retained.peerSession.zone == originalZone {
				retained.peerSession.untrackCampaignNPCModifier(run)
			}
		}
		isCreated, releaseErr := run.release(pool)
		if releaseErr != nil {
			wakeErr = errors.Join(wakeErr, fmt.Errorf("transferWakeRelease: %w", releaseErr))
			continue
		}
		if !isCreated {
			wakeErr = errors.Join(wakeErr, errors.New("active transferred sleep was unpublished"))
		}
	}
	if wakeErr != nil {
		return fmt.Errorf("transferWake: %w", wakeErr)
	}
	return nil
}

func fieldMedicCapturedDebuffs(
	peerSession gameplayPeerSession, center game.Vec3, radius float32,
) fieldMedicDebuffCapture {
	selected := make(map[uint32]zoneeffect.Modifier)
	originals := make([]zoneeffect.Modifier, 0)
	for _, modifier := range peerSession.zone.Effect().Snapshot() {
		if modifier.Kind != zoneeffect.ModifierKindDebuff || modifier.IsChannel ||
			!isFieldMedicStatusSupported(modifier.GUID) ||
			!fieldMedicAllyInRange(peerSession, modifier.TargetObjectID, center, radius) {
			continue
		}
		originals = append(originals, modifier)
		current, isFound := selected[modifier.GUID]
		if !isFound || current.Rank < modifier.Rank {
			selected[modifier.GUID] = modifier
		}
	}
	winners := make([]zoneeffect.Modifier, 0, len(selected))
	for _, current := range selected {
		winners = append(winners, current)
	}
	sort.Slice(winners, func(left, right int) bool {
		if winners[left].GUID == winners[right].GUID {
			return winners[left].InstanceID < winners[right].InstanceID
		}
		return winners[left].GUID < winners[right].GUID
	})
	return fieldMedicDebuffCapture{winners: winners, originals: originals}
}

func fieldMedicAllyInRange(
	peerSession gameplayPeerSession, objectID uint32,
	center game.Vec3, radius float32,
) bool {
	if actor, isFound := peerSession.zone.Hero().SnapshotByObjectID(objectID); isFound {
		bodyRadius := peerSession.zone.NPCTargetSpatialRadius(zone.NPCTarget{ObjectID: objectID, IsHero: true})
		return actor.HitPoint > 0 && zonegeometry.Distance(center, actor.Position) < radius+bodyRadius
	}
	actor, isFound := peerSession.zone.Companion().Snapshot(objectID)
	return isFound && actor.HitPoint > 0 && actor.IsTargetable &&
		zonegeometry.Distance(center, actor.Position) < radius+peerSession.zone.NPCTargetSpatialRadius(
			zone.NPCTarget{ObjectID: objectID, FootprintRadius: actor.FootprintRadius})
}

func clearFieldMedicHeroStatus(
	peerSession *gameplayPeerSession, modifier zoneeffect.Modifier,
) {
	if peerSession == nil || peerSession.deployedObjectID != modifier.TargetObjectID {
		return
	}
	peerSession.clearHeroControl(modifier.InstanceID, modifier.TargetObjectID)
}

func isFieldMedicStatusSupported(guid uint32) bool {
	return guid == util.HashID("SleepModifier") ||
		guid == util.HashID("StalkerShock") || guid == util.HashID("CryosBossShock") ||
		guid == util.HashID("CitadelSpecialTwo_StunModifier") ||
		guid == util.HashID("SilenceModifier") ||
		guid == util.HashID("CitadelSpecialTwo_SilenceModifier") ||
		guid == util.HashID("EntangleModifier") ||
		guid == util.HashID("VerdanthBasicRootmobModifier") ||
		isFieldMedicSlowStatus(guid)
}

func isFieldMedicSpeedTemplateStatus(guid uint32) bool {
	return guid == util.HashID("Chilled") || guid == util.HashID("SlowNovaModifier")
}

func isFieldMedicSlowStatus(guid uint32) bool {
	return isFieldMedicSpeedTemplateStatus(guid) || guid == util.HashID("VerdanthMeleeSlow") ||
		guid == util.HashID("NomadSnipe_SlowDebuff") ||
		guid == util.HashID("CitadelSpecialTwo_Snare")
}

func applyFieldMedicNPCStatus(
	npc *zonenpc.Session, objectID, instanceID uint32, modifier zoneeffect.Modifier, at, expiresAt time.Time,
) (bool, error) {
	if isFieldMedicSlowStatus(modifier.GUID) {
		target, isFound := npc.NPC(objectID)
		if !isFound || target.BlocksControlModifier("slow", at) {
			return false, nil
		}
		err := npc.ApplySlowModifier(objectID, instanceID, expiresAt,
			max(float32(0.05), 1+modifier.MovementSpeedBuff),
			max(float32(0.05), 1+modifier.AttackSpeed))
		if err != nil {
			return false, fmt.Errorf("fieldMedicSlow: %w", err)
		}
		return true, nil
	}
	switch modifier.GUID {
	case util.HashID("SleepModifier"):
		isAdmitted, err := npc.AdmitSleepModifier(objectID, instanceID, at, expiresAt)
		if err != nil {
			return false, fmt.Errorf("fieldMedicSleep: %w", err)
		}
		return isAdmitted, nil
	case util.HashID("EntangleModifier"), util.HashID("VerdanthBasicRootmobModifier"):
		isAdmitted, err := npc.AdmitRootModifier(objectID, instanceID, at, expiresAt)
		if err != nil {
			return false, fmt.Errorf("fieldMedicRoot: %w", err)
		}
		return isAdmitted, nil
	default:
		return false, errors.New("unsupported Field Medic status")
	}
}

func clearFieldMedicNPCStatus(
	npc *zonenpc.Session, objectID, instanceID uint32, guid uint32, expiresAt time.Time,
) {
	if npc == nil {
		return
	}
	if isFieldMedicSlowStatus(guid) {
		npc.ClearSlowModifier(objectID, instanceID)
		return
	}
	switch guid {
	case util.HashID("SleepModifier"):
		npc.ClearSleepModifier(objectID, instanceID)
	case util.HashID("StalkerShock"), util.HashID("CryosBossShock"), util.HashID("CitadelSpecialTwo_StunModifier"):
		npc.ClearStunModifier(objectID, instanceID)
	case util.HashID("SilenceModifier"), util.HashID("CitadelSpecialTwo_SilenceModifier"):
		npc.ClearSilenceModifier(objectID, instanceID)
	case util.HashID("EntangleModifier"), util.HashID("VerdanthBasicRootmobModifier"):
		npc.ClearRootModifier(objectID, instanceID)
	}
}

func fieldMedicSlowAttributes(peerSession gameplayPeerSession, modifier zoneeffect.Modifier, at time.Time) ([]byte, error) {
	if !isFieldMedicSlowStatus(modifier.GUID) {
		return nil, nil
	}
	target, isFound := peerSession.zone.NPCs().NPC(modifier.TargetObjectID)
	if !isFound || target.IsDefeated {
		return nil, nil
	}
	scales := target.SlowScalesAt(at, 0)
	attack := (1+zonenpc.EffectiveAttackSpeedBonus(target.Plan))*scales.Attack - 1
	movement := (1+zonenpc.EffectiveMovementSpeedBuffAt(target.Plan, at))*scales.Movement - 1
	packet, err := marshalCampaignNPCSlowAttributes(modifier.TargetObjectID, attack, movement)
	if err != nil {
		return nil, fmt.Errorf("fieldMedicSlowAttributes: %w", err)
	}
	return packet, nil
}

func fieldMedicEffectPacket(effectName string, objectID uint32) ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.ServerEventMessage{
		Asset: util.HashID(effectName), ObjectID: objectID,
	})
	if err != nil {
		return nil, fmt.Errorf("fieldMedicEffectMarshal: %w", err)
	}
	return packet, nil
}
