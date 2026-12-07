package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	zoneeffect "github.com/darkspinnet/darkspin/server/zone/effect"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const ragetuskEnrageModifierID = 0x7ce2ea5d

type ragetuskEnrageKey struct {
	world    *zone.Zone
	objectID uint32
}

type ragetuskEnrageRun struct {
	instanceID uint32
	expiresAt  time.Time
	timer      *time.Timer
}

type ragetuskEnrageExpiry struct {
	runtime campaignDamageRuntime
	key     ragetuskEnrageKey
	run     *ragetuskEnrageRun
}

func (e ragetuskEnrageExpiry) expire() {
	r := e.runtime
	r.registry.mutex.Lock()
	defer r.registry.mutex.Unlock()
	if r.registry.ragetuskEnrageRuns[e.key] != e.run {
		return
	}
	packets, err := r.retireRagetuskEnrageLocked(e.key)
	if err != nil {
		r.logger.Printf("RakNet Ragetusk Enrage expiry failed target=%d: %v", e.key.objectID, err)
	}
	if len(packets) == 0 {
		return
	}
	for sessionKey, member := range r.registry.sessions {
		if member.zone == e.key.world {
			member.queueCampaignPackets(packets)
			r.registry.sessions[sessionKey] = member
		}
	}
}

func (r campaignDamageRuntime) publishRagetuskEnrages(sessionKey string, generation uint64,
	transition campaignDamageTransition, timestamp uint64,
) ([][]byte, error) {
	if transition.defeatedObjectID == 0 && len(transition.enragedObjectIDs) == 0 {
		return nil, nil
	}
	r.registry.mutex.Lock()
	defer r.registry.mutex.Unlock()
	member, isFound := r.registry.sessions[sessionKey]
	if !isFound || member.generation != generation || member.zone == nil || member.zone.Effect() == nil {
		return nil, nil
	}
	packets, resultErr := r.retireRagetuskEnrageLocked(ragetuskEnrageKey{world: member.zone, objectID: transition.defeatedObjectID})
	for _, objectID := range transition.enragedObjectIDs {
		updates, err := r.publishRagetuskEnrageLocked(ragetuskEnrageKey{world: member.zone, objectID: objectID}, timestamp)
		if err != nil {
			resultErr = errors.Join(resultErr, fmt.Errorf("enragePublish[%d]: %w", objectID, err))
			continue
		}
		packets = append(packets, updates...)
	}
	if resultErr != nil {
		return packets, fmt.Errorf("enrageTransition: %w", resultErr)
	}
	return packets, nil
}

func (r campaignDamageRuntime) publishRagetuskEnrageLocked(key ragetuskEnrageKey, timestamp uint64) ([][]byte, error) {
	actor, isFound := key.world.NPCs().NPC(key.objectID)
	now := time.Now()
	enrage := actor.RagetuskEnrage(now)
	if !isFound || actor.IsDefeated || enrage.StackCount == 0 {
		return nil, nil
	}
	previous := r.registry.ragetuskEnrageRuns[key]
	if previous != nil && previous.expiresAt.Equal(enrage.ExpiresAt) {
		return nil, nil
	}
	scalePacket, err := ragetuskEnrageScale(actor, now)
	if err != nil {
		return nil, fmt.Errorf("enrageScale: %w", err)
	}
	duration := enrage.ExpiresAt.Sub(now)
	record := zoneeffect.Modifier{
		GUID: ragetuskEnrageModifierID, SourceObjectID: key.objectID, TargetObjectID: key.objectID,
		Rank: enrage.Rank, Duration: duration, ExpiresAt: enrage.ExpiresAt, Kind: zoneeffect.ModifierKindBuff,
		StackCount: enrage.StackCount, DamageBuff: enrage.DamageBuff(), InitiatorObject: key.objectID,
	}
	packets, instanceID, err := r.ragetuskEnragePresentation(key, previous, record, timestamp)
	if err != nil {
		return nil, fmt.Errorf("enragePresentation: %w", err)
	}
	if previous != nil {
		previous.timer.Stop()
	}
	if r.registry.ragetuskEnrageRuns == nil {
		r.registry.ragetuskEnrageRuns = make(map[ragetuskEnrageKey]*ragetuskEnrageRun)
	}
	run := &ragetuskEnrageRun{instanceID: instanceID, expiresAt: enrage.ExpiresAt}
	expiry := ragetuskEnrageExpiry{runtime: r, key: key, run: run}
	run.timer = time.AfterFunc(duration, expiry.expire)
	r.registry.ragetuskEnrageRuns[key] = run
	return append(packets, scalePacket), nil
}

func (r campaignDamageRuntime) ragetuskEnragePresentation(key ragetuskEnrageKey,
	previous *ragetuskEnrageRun, record zoneeffect.Modifier, timestamp uint64,
) ([][]byte, uint32, error) {
	if previous != nil {
		record.InstanceID = previous.instanceID
		packet, err := raknet.MarshalApplication(raknet.ModifierUpdatedMessage{
			TargetID: key.objectID, InstanceID: record.InstanceID,
			StartMilliseconds: int64(timestamp), StackCount: record.StackCount,
		})
		if err != nil {
			return nil, 0, fmt.Errorf("enrageStack: %w", err)
		}
		err = key.world.Effect().Update(record)
		if err != nil {
			return nil, 0, fmt.Errorf("enrageInventoryUpdate: %w", err)
		}
		return [][]byte{packet}, record.InstanceID, nil
	}
	effectPacket, err := raknet.MarshalApplication(raknet.ServerEventMessage{
		Asset: util.HashID("nomad_lieu_lf_1_enraged_blast.ServerEventDef"), ObjectID: key.objectID,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("enrageEffect: %w", err)
	}
	instanceID, err := r.npc.modifierPool.Allocate()
	if err != nil {
		return nil, 0, fmt.Errorf("enrageAllocate: %w", err)
	}
	record.InstanceID = instanceID
	modifierPacket, err := effectraknet.ModifierCreate(effectraknet.ModifierCreateRequest{
		SourceObjectID: key.objectID, TargetObjectID: key.objectID, InstanceID: instanceID,
		ModifierID: record.GUID, Rank: record.Rank, StackCount: record.StackCount, Duration: record.Duration, Timestamp: timestamp,
	})
	if err == nil {
		err = key.world.Effect().Put(record)
	}
	if err != nil {
		releaseErr := r.npc.modifierPool.Release(instanceID)
		return nil, 0, fmt.Errorf("enrageCreate: %w", errors.Join(err, releaseErr))
	}
	return [][]byte{modifierPacket, effectPacket}, instanceID, nil
}

func (r campaignDamageRuntime) retireRagetuskEnrageLocked(key ragetuskEnrageKey) ([][]byte, error) {
	run := r.registry.ragetuskEnrageRuns[key]
	if run == nil {
		return nil, nil
	}
	delete(r.registry.ragetuskEnrageRuns, key)
	run.timer.Stop()
	key.world.Effect().Remove(run.instanceID)
	releaseErr := r.npc.modifierPool.Release(run.instanceID)
	deletePacket, packetErr := effectraknet.ModifierDelete(key.objectID, run.instanceID)
	if releaseErr != nil || packetErr != nil {
		return nil, fmt.Errorf("enrageDelete: %w", errors.Join(releaseErr, packetErr))
	}
	actor, isFound := key.world.NPCs().NPC(key.objectID)
	if !isFound {
		return [][]byte{deletePacket}, nil
	}
	scalePacket, err := ragetuskEnrageScale(actor, time.Now())
	if err != nil {
		return [][]byte{deletePacket}, fmt.Errorf("enrageScaleReset: %w", err)
	}
	return [][]byte{deletePacket, scalePacket}, nil
}

func ragetuskEnrageScale(actor zonenpc.Snapshot, at time.Time) ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.AttributeDataUpdateMessage{
		ObjectID: actor.Plan.ObjectID,
		Value:    map[uint8]float32{uint8(game.AttributeBodyScale): actor.BodyScaleAt(at)},
	})
	if err != nil {
		return nil, fmt.Errorf("enrageScaleMarshal: %w", err)
	}
	return packet, nil
}
