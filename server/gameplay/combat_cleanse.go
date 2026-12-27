package gameplay

import (
	"errors"
	"fmt"
	"github.com/darkspinnet/darkspin/server/game"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

type campaignMaserCleanseStep struct {
	runtime          campaignNPCActionRuntime
	packet           raknet.Packet
	sessionKey       string
	generation       uint64
	actionGeneration uint64
	objectID         uint32
	timestamp        uint64
	profile          zonenpc.ActionProfile
	center           game.Vec3
	cleanedObjectIDs map[uint32]struct{}
}

type campaignMaserCleansePulse struct {
	cast  *campaignMaserCleanseStep
	delay time.Duration
}

const (
	maserCleanseChance        = 0.0075
	maserCleansePulseInterval = 50 * time.Millisecond
)

func (p campaignMaserCleansePulse) produce() ([][]byte, error) {
	e := p.cast
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceGenerationActive(
		e.generation, e.objectID, e.actionGeneration,
	)
	if !isCurrent {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	source, isSourceFound := peerSession.zone.NPCs().NPC(e.objectID)
	if !isSourceFound {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	if p.delay == 0 {
		e.center = source.Plan.Position
		packet, err := npcraknet.PositionedEffect(e.profile.TrailEffectName, e.center)
		e.runtime.registry.mutex.Unlock()
		if err != nil {
			return nil, fmt.Errorf("maserCleanseNova: %w", err)
		}
		return [][]byte{packet}, nil
	}
	// The build-103 nova template begins with a two-unit offset from the query radius.
	radius := min(e.profile.Radius-2, float32(p.delay.Seconds())*e.profile.ProjectileSpeed)
	allies, err := peerSession.zone.NPCs().ActorsInSphere(zonenpc.SphereRequest{
		Center: e.center, Radius: radius, IsBodyOverlapAllowed: true,
	})
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("maserCleanseAllies: %w", err)
	}
	var packets [][]byte
	for _, ally := range allies {
		if ally.Plan.ObjectID == e.objectID || ally.Faction != source.Faction {
			continue
		}
		if _, isCleaned := e.cleanedObjectIDs[ally.Plan.ObjectID]; isCleaned {
			continue
		}
		e.cleanedObjectIDs[ally.Plan.ObjectID] = struct{}{}
		purge, cleanseErr := e.runtime.registry.purgeCampaignNPCDebuffsLocked(peerSession, ally.Plan.ObjectID, e.runtime.modifierPool)
		packets = append(packets, purge.packets...)
		// Shared debuff removal can update the owner's queued packets.
		peerSession = e.runtime.registry.sessions[e.sessionKey]
		if cleanseErr != nil {
			e.runtime.registry.mutex.Unlock()
			return packets, fmt.Errorf("maserCleansePurge: %w", cleanseErr)
		}
		if !purge.isPurged {
			continue
		}
		hitPacket, hitErr := npcraknet.PositionedEffect(
			e.profile.ImpactEffectName, ally.Plan.Position,
		)
		if hitErr != nil {
			e.runtime.registry.mutex.Unlock()
			return packets, fmt.Errorf("maserCleanseHit: %w", hitErr)
		}
		packets = append(packets, hitPacket)
	}
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	return packets, nil
}

func (e campaignMaserCleanseStep) next() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && member.isCampaignNPCSourceGenerationActive(e.generation, e.objectID, e.actionGeneration)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	timestamp := e.timestamp + uint64(e.profile.ReleaseDelay/time.Millisecond)
	packets, err := e.runtime.produceEnemyCone(
		e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
	)
	if err != nil {
		return nil, fmt.Errorf("maserCleanseNext: %w", err)
	}
	return packets, nil
}

func (r campaignNPCActionRuntime) produceScaldronBasicMaserCleanse(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, bool, error) {
	if sessionKey == "" || generation == 0 || objectID == 0 {
		return nil, false, errors.New("maser cleanse request invalid")
	}
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceActive(
		generation, objectID,
	)
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, false, nil
	}
	source, isSourceFound := peerSession.zone.NPCs().NPC(objectID)
	profile, isProfileFound := zonenpc.ScaldronBasicMaserCleanseProfile(
		source.Plan.NounName,
	)
	if !isSourceFound || !isProfileFound ||
		peerSession.campaignNPCMaserCleanseReadiness[objectID] > timestamp {
		r.registry.mutex.Unlock()
		return nil, false, nil
	}
	profile = zonenpc.ApplyAffixTiming(profile, source.Plan)
	random := peerSession.zone.NPCRandom()
	if random == nil {
		r.registry.mutex.Unlock()
		return nil, false, errors.New("maser cleanse random unavailable")
	}
	// Phase 8907 supplies Radius 5 and inherits the condition's 0.0075
	// Randomness default. The condition draws before looking for an ally.
	if random.Float64() >= maserCleanseChance {
		r.registry.mutex.Unlock()
		return nil, false, nil
	}
	allies, err := peerSession.zone.NPCs().ActorsInSphere(zonenpc.SphereRequest{
		Center: source.Plan.Position, Radius: profile.Radius, IsBodyOverlapAllowed: true,
	})
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, false, fmt.Errorf("maserCleanseSelection: %w", err)
	}
	isNeeded := false
	now := r.now()
	for _, ally := range allies {
		if ally.Faction == source.Faction &&
			r.registry.hasCampaignNPCDebuffLocked(peerSession, ally.Plan.ObjectID, now) {
			isNeeded = true
			break
		}
	}
	if !isNeeded {
		r.registry.mutex.Unlock()
		return nil, false, nil
	}
	if peerSession.campaignNPCMaserCleanseReadiness == nil {
		peerSession.campaignNPCMaserCleanseReadiness = make(map[uint32]uint64)
	}
	peerSession.campaignNPCMaserCleanseReadiness[objectID] = timestamp +
		uint64(profile.Cooldown/time.Millisecond)
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()
	plan := zonenpc.AttackPlan{
		ActionGeneration: source.ActionGeneration,
		SourceObjectID:   objectID, TargetObjectID: objectID,
		SourcePosition: source.Plan.Position, TargetPosition: source.Plan.Position,
		Profile: profile,
	}
	startPackets, err := r.startNPCAttack(sessionKey, generation, plan, timestamp)
	if err != nil {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, false, fmt.Errorf("maserCleanseStart: %w", err)
	}
	step := campaignMaserCleanseStep{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, actionGeneration: source.ActionGeneration,
		objectID: objectID, timestamp: timestamp, profile: profile,
		cleanedObjectIDs: make(map[uint32]struct{}),
	}
	waveDuration := time.Duration(float64((profile.Radius-2)/profile.ProjectileSpeed) * float64(time.Second))
	step.profile.ReleaseDelay = max(profile.ReleaseDelay, profile.HitDelay+waveDuration)
	producers := make([]raknet.ScheduledPacketProducer, 0, int(waveDuration/maserCleansePulseInterval)+2)
	for delay := time.Duration(0); ; delay = min(delay+maserCleansePulseInterval, waveDuration) {
		pulse := campaignMaserCleansePulse{cast: &step, delay: delay}
		producers = append(producers, raknet.ScheduledPacketProducer{Delay: profile.HitDelay + delay, Produce: pulse.produce})
		if delay == waveDuration {
			break
		}
	}
	producers = append(producers, raknet.ScheduledPacketProducer{Delay: step.profile.ReleaseDelay, Produce: step.next})
	cancel, err := scheduleNPCProducers(r.registry, packet, producers)
	if err == nil && cancel == nil {
		err = errors.New("nil cancellation")
	}
	if err != nil {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, false, fmt.Errorf("maserCleanseSchedule: %w", err)
	}
	return startPackets, true, nil
}
