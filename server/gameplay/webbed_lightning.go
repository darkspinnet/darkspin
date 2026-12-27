package gameplay

import (
	"context"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// Build 103 chunk 840 uses the arc targets only to aim. Piercing contacts
// share a single hit allowance per enemy across the entire cast.
func (e heroBurstStep) sweepWebbedLocked(member gameplayPeerSession) ([][]byte, error) {
	s := e.schedule
	at := s.runtime.now()
	e.deadline = max(s.run.Now(), e.deadline, at.Sub(s.startedAt))
	if minimum := s.startedAt.Add(e.deadline); at.Before(minimum) {
		at = minimum
	}
	shots := s.run.Snapshots(at)
	timestamp := s.packet.SourceTime + uint64(e.deadline/time.Millisecond)
	world := s.runtime.registry.abilityTargetsLocked(s.runtime, member, s.definition, timestamp)
	arena, isArena := world.(*arenaAbilityTargets)
	mesh := s.runtime.registry.abilityNavigationLocked(member)
	enemies := world.LiveSnapshots()
	targets := make([]zonenpc.Snapshot, 0)
	packets := make([][]byte, 0)
	isFlying := false
	projectile := s.runtime.program.ProjectileDefinition(s.definition.ProjectileNoun, 0)
	volume := projectile.CreatureVolumeFor(false)
	padding := max(volume.Radius, game.Vec3(volume.HalfExtent).Length())
	candidates := enemies[:0]
	for _, enemy := range enemies {
		if isArena && arena.isIntangible(enemy.Plan.ObjectID, at) {
			continue
		}
		if !s.hasSpentWebbedHit(enemy.Plan.ObjectID) && zoneability.IsHostileTarget(enemy) &&
			!enemy.Plan.IsFixture && !enemy.IsIntangibleAt(at) {
			candidates = append(candidates, enemy)
		}
	}
	for _, shot := range shots {
		index := int(shot.ObjectID - s.firstProjectileObjectID)
		sample, segments, err := s.run.SampleSweptShot(index, at, shot.TargetPosition, false)
		if err != nil {
			s.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("webbedSample: %w", err)
		}
		end := sample.Position
		isBlocked := false
		for _, segment := range segments {
			start := game.Vec3(segment.Position)
			destination := start.Add(game.Vec3(segment.Direction).Scale(segment.Distance))
			end, isBlocked, err = projectileWorldContact(mesh, start, sim.Position(destination), projectile.OtherVolume)
			if err != nil {
				s.runtime.registry.mutex.Unlock()
				return nil, fmt.Errorf("webbedWorld: %w", err)
			}
			travel := game.Vec3(end).Sub(start).Length()
			if travel <= 0 {
				if isBlocked {
					break
				}
				continue
			}
			for i := range candidates {
				enemy := &candidates[i]
				id := enemy.Plan.ObjectID
				if s.hasSpentWebbedHit(id) || enemy.Plan.NPCProfile.ActorFootprint != nil &&
					enemy.Plan.Position.Sub(start).Length() > travel+padding+enemy.Plan.SpatialRadius() {
					continue
				}
				geometry, isFallback, err := abilityTargetProjectileGeometryLocked(s.runtime, member, *enemy)
				if err != nil {
					s.runtime.registry.mutex.Unlock()
					return nil, fmt.Errorf("webbedGeometry: %w", err)
				}
				if isFallback && geometry.TargetMinimum == geometry.TargetMaximum {
					continue
				}
				geometry.ProjectileVolume = volume
				contact, err := zonenpc.ResolveProjectileCollision(start, game.Vec3(end), enemy.Plan.Position, travel, geometry)
				if err != nil {
					s.runtime.registry.mutex.Unlock()
					return nil, fmt.Errorf("webbedSweep: %w", err)
				}
				if !contact.IsDirectHit || isBlocked && contact.TravelDistance >= travel {
					continue
				}
				s.hitCounts[id]++
				if isArena && arena.isGhostFormTarget(id) {
					packet, ghostErr := ghostFormPassthroughPacket(id)
					if ghostErr != nil {
						s.runtime.registry.mutex.Unlock()
						return nil, fmt.Errorf("webbedGhost: %w", ghostErr)
					}
					packets = append(packets, packet)
					packets = append(packets, arena.ghostSpeedPacketsLocked(id)...)
					continue
				}
				targets = append(targets, *enemy)
			}
			if isBlocked {
				break
			}
		}
		if !isBlocked && shot.RemainingDistance > 0 {
			isFlying = true
			continue
		}
		retired, err := s.run.ResolveCollision(context.Background(), index, e.deadline, false, false,
			0, 0, false, end, shot.Direction)
		if err != nil {
			s.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("webbedRetire: %w", err)
		}
		packets = append(packets, retired...)
	}
	if isFlying {
		err := scheduleNPCProducer(s.runtime.registry, s.packet, abilityraknet.ProjectileCollisionTick, e.produceImpact)
		if err != nil {
			s.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("webbedScan: %w", err)
		}
	}
	if len(targets) == 0 {
		s.runtime.registry.mutex.Unlock()
		return packets, nil
	}
	plan := zoneability.AreaPlan{
		SourceObjectID: s.sourceObjectID, AbilityID: s.plan.AbilityID,
		Definition: s.definition, Damage: s.plan.Damage, Center: s.sourcePosition, Target: targets,
	}
	random, err := s.runtime.registry.abilityRandomLocked(member)
	if err != nil {
		s.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("webbedRandom: %w", err)
	}
	results, err := zoneability.CommitArea(random, world,
		plan, s.creature, member.binding.Difficulty, s.runtime.program.Critical)
	if isArena {
		s.runtime.registry.mutex.Unlock()
		arena.finish()
		if err != nil {
			return packets, fmt.Errorf("webbedArenaDamage: %w", err)
		}
		hits, hitErr := arena.packets(results)
		if hitErr != nil {
			return packets, fmt.Errorf("webbedArenaPublish: %w", hitErr)
		}
		packets = append(packets, hits...)
		for _, result := range results {
			packets = append(packets, e.webbedStatusPackets(result.Damage)...)
		}
		return packets, nil
	}
	if err != nil {
		s.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("webbedDamage: %w", err)
	}
	transitions := make([]campaignDamageTransition, 0, len(results))
	for _, result := range results {
		transition, err := member.applyCampaignDamageTransition(result.Damage)
		if err != nil {
			s.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("webbedTransition: %w", err)
		}
		transitions = append(transitions, transition)
	}
	s.runtime.registry.sessions[s.sessionKey] = member
	s.runtime.registry.mutex.Unlock()
	impact := campaignPointBlankImpact{
		assetName: s.definition.ImpactEffectName, attackerID: s.sourceObjectID, source: raknet.Vector3(s.sourcePosition),
	}
	hits, err := s.runtime.damage.publishAreaResults(s.packet, s.sessionKey, s.generation, s.sourceObjectID,
		timestamp, s.binding, results, transitions, impact.marshal, false)
	if err != nil {
		return packets, fmt.Errorf("webbedPublish: %w", err)
	}
	packets = append(packets, hits...)
	for _, result := range results {
		packets = append(packets, e.webbedStatusPackets(result.Damage)...)
	}
	return packets, nil
}
