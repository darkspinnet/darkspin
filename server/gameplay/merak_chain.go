package gameplay

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/zone"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

const merakChainJumpDelay = 100 * time.Millisecond

type merakChainStep struct {
	cast       campaignConeSchedule
	source     zonenpc.Snapshot
	previous   zone.NPCTarget
	visitedIDs []uint32
	timestamp  uint64
}

func (e campaignConeSchedule) hitMerakChain() ([][]byte, error) {
	runtime := e.runtime
	runtime.registry.mutex.Lock()
	member, isFound := runtime.registry.sessions[e.sessionKey]
	now := runtime.now()
	if !isFound || !member.isCampaignNPCSourceGenerationActive(e.generation, e.objectID, e.actionGeneration) ||
		!member.isCampaignNPCActionActiveAt(e.generation, e.objectID, now) {
		runtime.registry.mutex.Unlock()
		return nil, nil
	}
	source, isSourceFound := member.zone.NPCs().NPC(e.objectID)
	if !isSourceFound || e.isMerak && !member.zone.NPCs().PayMerakCooldown(e.plan, e.startedAt) {
		runtime.registry.mutex.Unlock()
		return nil, nil
	}
	primary, isPrimaryFound := member.campaignNPCAttackTarget(e.generation, e.plan.SourceObjectID, e.plan.TargetObjectID)
	isPrimaryEligible := isPrimaryFound && !runtime.isNPCTargetIntangibleLocked(&member, primary, now)
	if !isPrimaryEligible {
		// Build 103 chunk 987 searches from the cast's original target position.
		targets, err := runtime.merakTargetsLocked(&member, e.plan.SourceObjectID, now)
		if err != nil {
			runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("chainFallbackTargets: %w", err)
		}
		for _, target := range targets {
			if target.Position.Sub(e.plan.TargetPosition).Length() < 5+member.zone.NPCTargetSpatialRadius(target) {
				primary = target
				isPrimaryEligible = true
				break
			}
		}
	}
	runtime.registry.mutex.Unlock()
	if !isPrimaryEligible {
		return nil, nil
	}
	e.plan.TargetObjectID = primary.ObjectID
	packets, err := npcraknet.CryosBossChainStart(e.plan)
	if err != nil {
		return nil, fmt.Errorf("chainStart: %w", err)
	}
	cleanupDelay := e.plan.Profile.ReleaseDelay - e.plan.Profile.HitDelay
	if cleanupDelay <= 0 {
		return nil, errors.New("invalid Merak channel release delay")
	}
	err = scheduleNPCProducer(runtime.registry, e.packet, cleanupDelay, e.releaseCryosBossChain)
	if err != nil {
		return nil, fmt.Errorf("chainCleanup: %w", err)
	}
	step := merakChainStep{cast: e, source: source, timestamp: e.timestamp + uint64(e.plan.Profile.HitDelay/time.Millisecond)}
	hitPackets, isTargetValid, err := step.damage(primary)
	if err != nil {
		return packets, fmt.Errorf("chainPrimary: %w", err)
	}
	packets = append(packets, hitPackets...)
	if !isTargetValid {
		return packets, nil
	}
	step.previous = primary
	step.visitedIDs = append(step.visitedIDs, primary.ObjectID)
	// Build 103 chunk 987 enters the first jump immediately and waits
	// after each jump before selecting the next target.
	jumpPackets, err := step.produce()
	if err != nil {
		return packets, fmt.Errorf("chainFirstJump: %w", err)
	}
	return append(packets, jumpPackets...), nil
}

func (e merakChainStep) damage(target zone.NPCTarget) ([][]byte, bool, error) {
	runtime := e.cast.runtime
	runtime.registry.mutex.Lock()
	member, isFound := runtime.registry.sessions[e.cast.sessionKey]
	if !isFound || !member.isCampaignNPCSourceGenerationActive(e.cast.generation, e.cast.objectID, e.cast.actionGeneration) {
		runtime.registry.mutex.Unlock()
		return nil, false, nil
	}
	current, isFound := member.campaignNPCAttackTarget(e.cast.generation, e.cast.plan.SourceObjectID, target.ObjectID)
	if !isFound || current.HitPoint <= 0 || runtime.isNPCTargetIntangibleLocked(&member, current, runtime.now()) {
		runtime.registry.mutex.Unlock()
		return nil, false, nil
	}
	profile := e.cast.plan.Profile
	falloff := float32(math.Pow(float64(float32(0.7)), float64(len(e.visitedIDs))))
	profile.MinimumDamage *= falloff
	profile.MaximumDamage *= falloff
	plan, err := zonenpc.PlanAreaAttackWithProfile(e.source, target.ObjectID, target.Position, profile)
	if err != nil {
		runtime.registry.mutex.Unlock()
		return nil, false, fmt.Errorf("chainDamagePlan: %w", err)
	}
	impactPacket, err := npcraknet.AttackImpact(plan)
	if err != nil {
		runtime.registry.mutex.Unlock()
		return nil, false, fmt.Errorf("chainImpact: %w", err)
	}
	packets := [][]byte{impactPacket}
	result, err := zonenpc.CommitAttack(member.zone.NPCRandom(), plan, e.source.EffectiveCriticalRating(), runtime.program.Critical)
	if err != nil {
		runtime.registry.mutex.Unlock()
		return nil, false, fmt.Errorf("chainDamageRoll: %w", err)
	}
	damagePackets, stats, isApplied, err := runtime.applyEnemyAreaAttackDamage(&member, e.cast.generation, plan, result, e.timestamp)
	runtime.registry.sessions[e.cast.sessionKey] = member
	runtime.registry.mutex.Unlock()
	if err != nil {
		return packets, false, fmt.Errorf("chainDamage: %w", err)
	}
	packets = append(packets, damagePackets...)
	err = runtime.stats.Record(context.Background(), member.binding, stats)
	if err != nil {
		return packets, false, fmt.Errorf("chainStats: %w", err)
	}
	if !isApplied {
		// The TakeDamage result controls the shock, while the chain still
		// advances from an eligible target that avoided damage.
		return packets, true, nil
	}
	modifierPackets, err := runtime.applyCampaignNPCTimedModifier(e.cast.packet, e.cast.sessionKey, e.cast.generation, plan, e.timestamp)
	if err != nil {
		return packets, true, fmt.Errorf("chainShock: %w", err)
	}
	return append(packets, modifierPackets...), true, nil
}

func (e merakChainStep) produce() ([][]byte, error) {
	runtime := e.cast.runtime
	runtime.registry.mutex.RLock()
	member, isFound := runtime.registry.sessions[e.cast.sessionKey]
	if !isFound || !member.isCampaignNPCSourceGenerationActive(e.cast.generation, e.cast.objectID, e.cast.actionGeneration) ||
		!member.isCampaignNPCActionActiveAt(e.cast.generation, e.cast.objectID, runtime.now()) {
		runtime.registry.mutex.RUnlock()
		return nil, nil
	}
	now := runtime.now()
	origin := e.previous.Position
	previous, isPreviousFound := member.campaignNPCAttackTarget(e.cast.generation, e.cast.objectID, e.previous.ObjectID)
	if isPreviousFound {
		previous, err := runtime.registry.sampleNPCTargetLocked(member.zone, previous, now)
		if err != nil {
			runtime.registry.mutex.RUnlock()
			return nil, fmt.Errorf("chainOrigin: %w", err)
		}
		origin = previous.Position
	}
	targets, err := runtime.merakTargetsLocked(&member, e.cast.objectID, now)
	runtime.registry.mutex.RUnlock()
	if err != nil {
		return nil, fmt.Errorf("chainTargets: %w", err)
	}
	next := e.closestTarget(origin, targets)
	if next.ObjectID == 0 {
		return nil, nil
	}
	link := e.cast.plan
	link.SourceObjectID = e.previous.ObjectID
	link.TargetObjectID = next.ObjectID
	link.Profile.TrailEffectName = link.Profile.SecondaryTrailEffectName
	linkPacket, err := npcraknet.BeamEffect(link)
	if err != nil {
		return nil, fmt.Errorf("chainLink: %w", err)
	}
	packets, isTargetValid, err := e.damage(next)
	packets = append([][]byte{linkPacket}, packets...)
	if err != nil {
		return packets, fmt.Errorf("chainJumpDamage: %w", err)
	}
	e.visitedIDs = append(e.visitedIDs, next.ObjectID)
	if !isTargetValid || uint32(len(e.visitedIDs)) >= e.cast.plan.Profile.MaximumTargetCount {
		return packets, nil
	}
	e.previous = next
	e.timestamp += uint64(merakChainJumpDelay / time.Millisecond)
	err = scheduleNPCProducer(runtime.registry, e.cast.packet, merakChainJumpDelay, e.produce)
	if err != nil {
		return packets, fmt.Errorf("chainJumpSchedule: %w", err)
	}
	return packets, nil
}

func (e merakChainStep) closestTarget(origin game.Vec3, targets []zone.NPCTarget) zone.NPCTarget {
	var closest zone.NPCTarget
	bestDistance := float32(math.MaxFloat32)
	for _, target := range targets {
		if target.ObjectID == e.cast.objectID || target.HitPoint <= 0 {
			continue
		}
		isVisited := false
		for _, objectID := range e.visitedIDs {
			if target.ObjectID == objectID {
				isVisited = true
				break
			}
		}
		distance := target.Position.Sub(origin).Length()
		if isVisited || distance >= e.cast.plan.Profile.Radius+target.FootprintRadius ||
			distance > bestDistance || distance == bestDistance && target.ObjectID >= closest.ObjectID {
			continue
		}
		closest, bestDistance = target, distance
	}
	return closest
}
