package gameplay

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sporenet"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const npcChainLightningDelay = 100 * time.Millisecond

type npcChainLightningStep struct {
	request   campaignNPCAttackRequest
	plan      zonenpc.AttackPlan
	source    zonenpc.Snapshot
	previous  zone.NPCTarget
	hitIDs    map[uint32]bool
	timestamp uint64
	index     int
	limit     int
	radius    float32
	isRepeat  bool
}

func (e campaignNPCAttackSchedule) startNPCChainLightning(
	plan zonenpc.AttackPlan, source zonenpc.Snapshot, previous zone.NPCTarget,
) ([][]byte, error) {
	rank := min(max(plan.Profile.AbilityRank, 1), 3)
	step := npcChainLightningStep{
		request: e.request, plan: plan, source: source, previous: previous,
		hitIDs:    map[uint32]bool{previous.ObjectID: true},
		timestamp: e.request.timestamp, index: 1,
		limit: [...]int{3, 3, 5}[rank-1], radius: [...]float32{6, 7, 8}[rank-1],
		isRepeat: rank >= 2,
	}
	packets, err := step.produce()
	if err != nil {
		return packets, fmt.Errorf("chainFirstHop: %w", err)
	}
	return packets, nil
}

func (e npcChainLightningStep) produce() ([][]byte, error) {
	r := e.request.runtime
	r.registry.mutex.Lock()
	member, isFound := r.registry.sessions[e.request.sessionKey]
	if !isFound || !member.isCampaignNPCSourceGenerationActive(
		e.request.generation, e.plan.SourceObjectID, e.plan.ActionGeneration,
	) || member.zone.NPCRandom() == nil {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	origin := e.previous.Position
	source, isSourceFound := member.zone.NPCs().NPC(e.plan.SourceObjectID)
	if e.previous.ObjectID == e.plan.SourceObjectID {
		if isSourceFound {
			origin = source.Plan.Position
		}
	} else if previous, isPreviousFound := member.zone.NPCTarget(e.previous.ObjectID); isPreviousFound {
		origin = previous.Position
	}
	target := e.nearestTarget(member.zone.LiveNPCTargets(), origin, e.previous.ObjectID)
	if target.ObjectID == 0 && e.isRepeat && !e.hitIDs[e.plan.SourceObjectID] && isSourceFound {
		// The caster is the fallback hop when no hostile target is available.
		target = zone.NPCTarget{ObjectID: e.plan.SourceObjectID, Position: source.Plan.Position}
	}
	if target.ObjectID == 0 {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	packets, err := effectraknet.ChainHit(effectraknet.ChainHitRequest{
		EffectID:       util.HashID("arcMelee_chain_effect.ServerEventDef"),
		HitEffectID:    util.HashID(e.plan.Profile.ImpactEffectName),
		SourceObjectID: e.previous.ObjectID, TargetObjectID: target.ObjectID,
	})
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("chainHitEffect: %w", err)
	}
	var statDelta sporenet.PlayerStatDelta
	if target.ObjectID != e.plan.SourceObjectID {
		damagePackets, hitDelta, hitErr := e.damage(&member, target)
		if hitErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("chainHit: %w", hitErr)
		}
		statDelta = hitDelta
		packets = append(packets, damagePackets...)
		r.registry.sessions[e.request.sessionKey] = member
	}
	r.registry.mutex.Unlock()
	if statDelta.PVEDamageTaken > 0 {
		statsErr := r.stats.Record(context.Background(), member.binding, statDelta)
		if statsErr != nil {
			r.logger.Printf("RakNet NPC Chain Lightning stats omitted source=%d: %v", e.plan.SourceObjectID, statsErr)
		}
	}
	if e.index == e.limit {
		return packets, nil
	}
	if e.isRepeat {
		clear(e.hitIDs)
	}
	e.hitIDs[target.ObjectID] = true
	e.previous = target
	e.index++
	e.timestamp += uint64(npcChainLightningDelay.Milliseconds())
	err = scheduleNPCProducer(r.registry, e.request.packet, npcChainLightningDelay, e.produce)
	if err != nil {
		return packets, fmt.Errorf("chainNextHop: %w", err)
	}
	return packets, nil
}

func (e npcChainLightningStep) nearestTarget(targets []zone.NPCTarget, origin game.Vec3, previousID uint32) zone.NPCTarget {
	var nearest zone.NPCTarget
	var bestDistance float32
	for _, target := range targets {
		if target.ObjectID == previousID || e.hitIDs[target.ObjectID] || target.HitPoint <= 0 {
			continue
		}
		distance := zonegeometry.Distance(origin, target.Position)
		if distance >= e.radius+target.FootprintRadius {
			continue
		}
		if nearest.ObjectID != 0 && (distance > bestDistance ||
			distance == bestDistance && target.ObjectID >= nearest.ObjectID) {
			continue
		}
		nearest = target
		bestDistance = distance
	}
	return nearest
}

func (e npcChainLightningStep) damage(
	member *gameplayPeerSession, target zone.NPCTarget,
) ([][]byte, sporenet.PlayerStatDelta, error) {
	profile := e.plan.Profile
	scale := float32(math.Pow(float64(float32(0.7)), float64(e.index)))
	profile.MinimumDamage *= scale
	profile.MaximumDamage *= scale
	plan, err := zonenpc.PlanAreaAttackWithProfile(e.source, target.ObjectID, target.Position, profile)
	if err != nil {
		return nil, sporenet.PlayerStatDelta{}, fmt.Errorf("chainPlan: %w", err)
	}
	r := e.request.runtime
	result, err := zonenpc.CommitAttack(member.zone.NPCRandom(), plan, e.source.EffectiveCriticalRating(), r.program.Critical)
	if err != nil {
		return nil, sporenet.PlayerStatDelta{}, fmt.Errorf("chainCommit: %w", err)
	}
	packets, statDelta, isApplied, err := r.applyEnemyAreaAttackDamage(member, e.request.generation, plan, result, e.timestamp)
	if err != nil {
		return nil, sporenet.PlayerStatDelta{}, fmt.Errorf("chainDamage: %w", err)
	}
	if !isApplied {
		return packets, sporenet.PlayerStatDelta{}, nil
	}
	return packets, statDelta, nil
}
