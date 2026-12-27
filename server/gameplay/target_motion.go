package gameplay

import (
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/zone"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
)

// The caller pins the member with the registry lock. Sample a copy of retained
// movement so volume checks do not consume command-driven trigger intervals.
func (e gameplayPeerSession) sampleNPCTarget(target zone.NPCTarget, at time.Time) (zone.NPCTarget, error) {
	if !target.IsHero || target.UserID != e.binding.UserID || target.PeerGeneration != e.generation ||
		target.ObjectID != e.deployedObjectID || e.playerMotion == nil {
		return target, nil
	}
	position, err := e.playerMotion.SamplePosition(at)
	if err != nil {
		return target, fmt.Errorf("targetMotion: %w", err)
	}
	target.Position = game.Vec3(position)
	return target, nil
}

func (e *gameplaySessionRegistry) targetAuraDistanceLocked(world *zone.Zone, target zone.NPCTarget, center game.Vec3) float32 {
	if !target.IsHero {
		actor, isFound := world.Companion().Snapshot(target.ObjectID)
		if isFound {
			return actor.ActorFootprint.AuraDistance(center, target.Position, 1)
		}
		return target.Position.Sub(center).Length()
	}
	for _, member := range e.sessions {
		if member.zone == world && member.binding.UserID == target.UserID &&
			member.generation == target.PeerGeneration && member.deployedObjectID == target.ObjectID {
			return member.heroAuraFootprint().AuraDistance(center, target.Position, 1)
		}
	}
	return target.Position.Sub(center).Length()
}

func (e *gameplaySessionRegistry) sampleNPCTargetsLocked(world *zone.Zone, targets []zone.NPCTarget, at time.Time) ([]zone.NPCTarget, error) {
	samples := append([]zone.NPCTarget(nil), targets...)
	for index, target := range samples {
		sampled, err := e.sampleNPCTargetLocked(world, target, at)
		if err != nil {
			return nil, fmt.Errorf("targetSample[%d]: %w", index, err)
		}
		samples[index] = sampled
	}
	return samples, nil
}

func (e *gameplaySessionRegistry) sampleNPCTargetLocked(world *zone.Zone, target zone.NPCTarget, at time.Time) (zone.NPCTarget, error) {
	if !target.IsHero {
		return target, nil
	}
	for _, member := range e.sessions {
		if member.zone != world || member.binding.UserID != target.UserID ||
			member.generation != target.PeerGeneration || member.deployedObjectID != target.ObjectID {
			continue
		}
		sampled, err := member.sampleNPCTarget(target, at)
		if err != nil {
			return target, fmt.Errorf("targetMotion: %w", err)
		}
		return sampled, nil
	}
	return target, nil
}

func (e campaignNPCActionRuntime) alternateMeleeTargetLocked(member *gameplayPeerSession, sourceID, missedID uint32,
	arc zoneability.MeleeArc, at time.Time) (zone.NPCTarget, error) {
	var selected zone.NPCTarget
	bestScore := math.Inf(1)
	for _, target := range member.zone.LiveNPCTargetsForNPC(sourceID) {
		if target.ObjectID == missedID || target.HitPoint <= 0 || e.isNPCTargetIntangibleLocked(member, target, at) {
			continue
		}
		sample, err := e.registry.sampleNPCTargetLocked(member.zone, target, at)
		if err != nil {
			return zone.NPCTarget{}, fmt.Errorf("meleeSample: %w", err)
		}
		if !arc.Contains(sample.Position, sample.ActorFootprintRadius) {
			continue
		}
		score := arc.TargetScore(arc.Position, sample.Position)
		if score < bestScore {
			selected, bestScore = sample, score
		}
	}
	return selected, nil
}

func (e campaignNPCActionRuntime) isNPCTargetIntangibleLocked(member *gameplayPeerSession, target zone.NPCTarget, now time.Time) bool {
	if target.IsHero {
		targetMember, targetSessionKey := e.heroTargetSession(member, target)
		if targetSessionKey == "" {
			return targetMember != member || member.isHeroIntangible(now)
		}
		return targetMember.isHeroIntangible(now)
	}
	companion, isFound := member.zone.Companion().Snapshot(target.ObjectID)
	return !isFound || companion.IsIntangible
}
