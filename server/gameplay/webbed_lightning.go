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
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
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
	reach := float32(0)
	for _, shot := range shots {
		reach = max(reach, game.Vec3(shot.Position).Sub(s.sourcePosition).Length())
	}
	enemies := nearbyTargets(world, s.sourcePosition, reach)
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
			packets = append(packets, e.arenaWebbedStatusPackets(result.Damage)...)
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
	// Build 103 chunks 840 and 38 request Shock on contact. Keep damage and
	// stun admission under one lock so a pending attack cannot land between them.
	for _, result := range results {
		shock, shockErr := e.webbedShockLocked(result, timestamp, at)
		packets = append(packets, shock...)
		if shockErr != nil && s.runtime.logger != nil {
			s.runtime.logger.Printf("Webbed Lightning shock failed source=%d target=%d: %v",
				s.sourceObjectID, result.Damage.ObjectID, shockErr)
		}
	}
	s.runtime.registry.mutex.Unlock()
	impact := campaignPointBlankImpact{
		assetName: s.definition.ImpactEffectName, attackerID: s.sourceObjectID, source: raknet.Vector3(s.sourcePosition),
	}
	hits, err := s.runtime.damage.publishAreaResults(s.packet, s.sessionKey, s.generation, s.sourceObjectID,
		timestamp, s.binding, results, transitions, impact.marshal, false)
	if err != nil {
		return packets, fmt.Errorf("webbedPublish: %w", err)
	}
	return append(packets, hits...), nil
}

func (e heroBurstStep) canShock(damage zonenpc.DamageResult) bool {
	definition := e.schedule.definition
	return definition.Name == "PlasmaRandom_WebbedLightning" &&
		definition.RootModifierID != 0 && definition.StatusDuration > 0 &&
		!damage.IsDamageImmune && !damage.IsDefeated && damage.Damage > 0
}

func (e heroBurstStep) webbedShockLocked(result zoneability.AreaResult, timestamp uint64, at time.Time) ([][]byte, error) {
	if !e.canShock(result.Damage) {
		return nil, nil
	}
	s := e.schedule
	duration, err := projectRecipientModifierDuration(s.definition.StatusDuration, 1<<5,
		game.GameplayCreature{}, s.creature.PartAttribute[equipmentDebuffDurationIncrease])
	if err != nil {
		return nil, fmt.Errorf("shockDuration: %w", err)
	}
	targetID := result.Damage.ObjectID
	creation, err := s.runtime.damage.admitNPCStunLocked(s.packet, s.sessionKey, s.generation,
		s.sourceObjectID, timestamp, targetID, s.definition.RootModifierID, duration)
	if err != nil {
		return nil, fmt.Errorf("shockAdmission: %w", err)
	}
	if len(creation) == 0 {
		return nil, nil
	}
	// Chunk 721 immobilizes on activation. Forced travel owns its landing pose.
	if result.Snapshot.IsJumping() || result.Snapshot.IsHeldByGravityStorm(at) {
		return [][]byte{creation}, nil
	}
	stop, err := npcraknet.InterruptForShock(targetID, result.Snapshot.Plan.Position, timestamp)
	if err != nil {
		return [][]byte{creation}, fmt.Errorf("shockStop: %w", err)
	}
	return append(stop, creation), nil
}

func (e heroBurstStep) arenaWebbedStatusPackets(damage zonenpc.DamageResult) [][]byte {
	if !e.canShock(damage) {
		return nil
	}
	s := e.schedule
	increase := s.creature.PartAttribute[equipmentDebuffDurationIncrease]
	plan := zoneability.AreaPlan{
		SourceObjectID: s.sourceObjectID, AbilityID: s.plan.AbilityID,
		Definition: s.definition, InitiatorDebuffDurationIncrease: &increase,
	}
	timestamp := s.packet.SourceTime + uint64(e.deadline/time.Millisecond)
	packets, err := s.runtime.applyArenaTargetStatus(s.sessionKey, s.generation, s.sourceObjectID,
		timestamp, plan, []uint32{damage.ObjectID})
	if err != nil && s.runtime.logger != nil {
		s.runtime.logger.Printf("Webbed Lightning shock failed source=%d target=%d: %v",
			s.sourceObjectID, damage.ObjectID, err)
	}
	return packets
}
