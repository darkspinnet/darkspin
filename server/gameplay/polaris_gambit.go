package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/zone"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

func (r campaignNPCActionRuntime) selectPolarisGambit(packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, actionGeneration uint64, timestamp uint64,
) ([][]byte, error) {
	r.registry.mutex.RLock()
	member, isFound := r.registry.sessions[sessionKey]
	if !isFound || !member.isCampaignNPCSourceGenerationActive(generation, objectID, actionGeneration) {
		r.registry.mutex.RUnlock()
		return nil, nil
	}
	boss, isBossFound := member.zone.NPCs().NPC(objectID)
	target, isTargetFound := member.campaignNPCAttackTarget(generation, objectID, boss.TargetObjectID)
	if !isBossFound || !isTargetFound {
		r.registry.mutex.RUnlock()
		r.releaseActionGeneration(sessionKey, generation, objectID, actionGeneration)
		return nil, nil
	}
	target, err := r.registry.sampleNPCTargetLocked(member.zone, target, r.now())
	if err != nil {
		r.registry.mutex.RUnlock()
		return nil, fmt.Errorf("polarisGambitTarget: %w", err)
	}
	_, isMarkAuthored := zonenpc.ZelemMarkProfile(boss.Plan.NounName)
	conditionTarget := target
	if !isMarkAuthored {
		conditionTarget = polarisNonPetTarget(member, boss, target)
	}
	state := member.campaignNPCPolarisStates[objectID]
	isPushReady := timestamp >= state.nextPushTimestamp && conditionTarget.ObjectID != 0
	isOrbReady := conditionTarget.ObjectID != 0 && member.isPolarisOrbReady(objectID, actionGeneration, timestamp)
	// All three authored phases use the inclusive Distance threshold of 8.
	isSeekerReady := timestamp >= state.nextSeekerTimestamp &&
		campaignNPCSurfaceDistance(boss.Plan, target.Position, target.ActorFootprintRadius) >= 8 &&
		campaignNPCWithinStopDistance(boss.Plan, target.Position, target.ActorFootprintRadius, zonenpc.ActionProfile{Range: 30})
	r.registry.mutex.RUnlock()
	if isPushReady {
		return r.produceEnemyConeAttack(packet, sessionKey, generation, objectID, timestamp, conditionTarget.ObjectID)
	}
	if isMarkAuthored {
		if isOrbReady {
			return r.producePolarisGravityOrbAt(packet, sessionKey, generation, objectID, timestamp, conditionTarget.ObjectID)
		}
		packets, isHandled, markErr := r.producePolarisMark(packet, sessionKey, generation, objectID, timestamp)
		if markErr != nil {
			return nil, fmt.Errorf("polarisGambitMark: %w", markErr)
		}
		if isHandled {
			return packets, nil
		}
	}
	if isSeekerReady {
		return r.producePolarisSeeker(packet, sessionKey, generation, boss, target, timestamp)
	}
	if isOrbReady {
		return r.producePolarisGravityOrbAt(packet, sessionKey, generation, objectID, timestamp, conditionTarget.ObjectID)
	}
	return r.producePolarisPose(packet, sessionKey, generation, objectID, timestamp)
}

// IgnorePets supplies a non-pet cast target without changing primary aggro.
func polarisNonPetTarget(member gameplayPeerSession, boss zonenpc.Snapshot, primary zone.NPCTarget) zone.NPCTarget {
	threats := member.zone.NPCs().Threats(boss.Plan.ObjectID)
	for _, threat := range threats {
		target, isFound := member.campaignNPCAttackTarget(member.generation, boss.Plan.ObjectID, threat.ObjectID)
		if isFound && target.IsHero && target.HitPoint > 0 {
			return target
		}
	}
	// Distance-based acquisition can select a hero before a native contact
	// trigger has populated the ledger. Only bridge that empty-ledger case.
	if len(threats) == 0 && primary.IsHero && primary.HitPoint > 0 {
		return primary
	}
	return zone.NPCTarget{}
}

type polarisGambitStep struct {
	runtime          campaignNPCActionRuntime
	packet           raknet.Packet
	sessionKey       string
	generation       uint64
	objectID         uint32
	actionGeneration uint64
	timestamp        uint64
}

func (e polarisGambitStep) resume(timestamp uint64) ([][]byte, error) {
	return e.runtime.producePolarisPhaseTransition(e.packet, e.sessionKey, e.generation, e.objectID, e.actionGeneration, timestamp)
}

func (e polarisGambitStep) produce() ([][]byte, error) {
	return e.resume(e.timestamp)
}

func (r campaignNPCActionRuntime) producePolarisPose(packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, error) {
	r.registry.mutex.RLock()
	member, isFound := r.registry.sessions[sessionKey]
	if !isFound || !member.isCampaignNPCSourceActive(generation, objectID) {
		r.registry.mutex.RUnlock()
		return nil, nil
	}
	boss, isBossFound := member.zone.NPCs().NPC(objectID)
	target, isTargetFound := member.campaignNPCAttackTarget(generation, objectID, boss.TargetObjectID)
	random := member.zone.NPCRandom()
	r.registry.mutex.RUnlock()
	if !isBossFound || !isTargetFound || random == nil {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	step := polarisGambitStep{runtime: r, packet: packet, sessionKey: sessionKey, generation: generation,
		objectID: objectID, actionGeneration: boss.ActionGeneration}
	profile := zonenpc.ActionProfile{Family: zonenpc.ActionCone, AbilityName: "ZelemBossPose", Range: 32, MovementSpeed: 5}
	if !campaignNPCWithinStopDistance(boss.Plan, target.Position, target.ActorFootprintRadius, profile) {
		action, err := campaignNPCActionWithProfile(boss.Plan, target.ObjectID, target.Position, profile, target.ActorFootprintRadius)
		if err != nil {
			return nil, fmt.Errorf("polarisPosePursuit: %w", err)
		}
		packets, err := npcraknet.Pursuit(action)
		if err != nil {
			return nil, fmt.Errorf("polarisPoseMove: %w", err)
		}
		err = r.pursuit.schedule(packet, sessionKey, generation, objectID, timestamp, action.TargetPosition, action.Profile, step.resume)
		if err != nil {
			return nil, fmt.Errorf("polarisPoseArrival: %w", err)
		}
		return packets, nil
	}
	poses := [...]string{"zlm_boss_pose_1", "zlm_boss_pose_2", "zlm_boss_pose_3"}
	durations := [...]time.Duration{2400 * time.Millisecond, 1800 * time.Millisecond, 2267 * time.Millisecond}
	index := min(int(random.Float64()*float64(len(poses))), len(poses)-1)
	pose, err := npcraknet.AnimationState(objectID, poses[index], timestamp)
	if err != nil {
		return nil, fmt.Errorf("polarisPoseAnimation: %w", err)
	}
	delay := max(2*time.Second, durations[index])
	step.timestamp = timestamp + uint64(delay/time.Millisecond)
	err = scheduleNPCProducer(r.registry, packet, delay, step.produce)
	if err != nil {
		r.releaseActionGeneration(sessionKey, generation, objectID, boss.ActionGeneration)
		return nil, fmt.Errorf("polarisPoseNext: %w", err)
	}
	return [][]byte{pose}, nil
}

func (e *gameplayPeerSession) payPolarisCooldown(objectID uint32, abilityName string, startTimestamp uint64, cooldown time.Duration) {
	state := e.campaignNPCPolarisStates[objectID]
	readyTimestamp := startTimestamp + uint64(cooldown/time.Millisecond)
	switch abilityName {
	case "ZelemBossPush":
		state.nextPushTimestamp = readyTimestamp
	case "SummonGravityOrb":
		state.nextOrbTimestamp = readyTimestamp
	case "ZelemMarkSeeker":
		state.nextSeekerTimestamp = readyTimestamp
	default:
		return
	}
	if e.campaignNPCPolarisStates == nil {
		e.campaignNPCPolarisStates = make(map[uint32]campaignNPCPolarisState)
	}
	e.campaignNPCPolarisStates[objectID] = state
}

type polarisSeekerCooldownStep struct {
	schedule campaignNPCProjectileSchedule
}

type polarisOrbCooldownStep struct {
	schedule  campaignNPCGravityOrbSchedule
	timestamp uint64
}

func (e polarisOrbCooldownStep) produce() ([][]byte, error) {
	schedule := e.schedule
	registry := schedule.runtime.registry
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	member, isFound := registry.sessions[schedule.sessionKey]
	if !schedule.isCurrent(member, isFound) || !schedule.run.isSpawned {
		return nil, nil
	}
	owner, isOwnerAlive := member.zone.NPCs().LiveNPC(schedule.sourceID)
	state := member.campaignNPCPolarisStates[schedule.sourceID]
	if !isOwnerAlive || owner.HitPoint <= 0 || state.nextPushTimestamp <= e.timestamp {
		return nil, nil
	}
	reduction := uint64(-schedule.run.profile.CooldownModifyAmount / time.Millisecond)
	for _, orb := range schedule.run.orbs {
		_, isLive := member.zone.NPCs().LiveNPC(orb.objectID)
		if isLive {
			state.nextPushTimestamp -= min(reduction, state.nextPushTimestamp-e.timestamp)
		}
	}
	member.campaignNPCPolarisStates[schedule.sourceID] = state
	registry.sessions[schedule.sessionKey] = member
	return nil, nil
}

func (e polarisSeekerCooldownStep) produce() ([][]byte, error) {
	schedule := e.schedule
	registry := schedule.runtime.registry
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	member, isFound := registry.sessions[schedule.sessionKey]
	if !isFound || !member.isCampaignNPCSourceGenerationActive(schedule.generation, schedule.sourceObjectID, schedule.plan.ActionGeneration) ||
		!member.isCampaignNPCActionActiveAt(schedule.generation, schedule.sourceObjectID, schedule.runtime.now()) {
		return nil, nil
	}
	profile := schedule.plan.Profile
	member.payPolarisCooldown(schedule.sourceObjectID, profile.AbilityName,
		schedule.timestamp, profile.Cooldown)
	registry.sessions[schedule.sessionKey] = member
	return nil, nil
}
