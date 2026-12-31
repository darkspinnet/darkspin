package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const defaultProjectileHomingSearchRadius = 10
const heroHomingDestructibleNPCType = 3

func isHeroProjectileTargetRevalidated(definition sim.AbilityDefinition) bool {
	return definition.IsHoming && definition.Name == "FieldMedicBasic"
}

func (e campaignProjectileSchedule) revalidateHeroHomingTarget(member gameplayPeerSession,
	enemies zoneability.TargetReader, now time.Time,
) ([]byte, error) {
	motion := e.run.Snapshot(now)
	if !motion.IsActive || motion.IsFrozen {
		return nil, nil
	}
	target := findHeroHomingTarget(member, enemies, e.sourceObjectID, motion, now)
	aim, err := heroHomingAim(e.runtime, member, target)
	if err != nil {
		return nil, fmt.Errorf("heroHomingAim: %w", err)
	}
	packet, err := e.run.SetDeferredHomingTarget(now, target.Plan.ObjectID, aim)
	if err != nil {
		return nil, fmt.Errorf("heroHomingTarget: %w", err)
	}
	return packet, nil
}

func findHeroHomingTarget(member gameplayPeerSession, enemies zoneability.TargetReader,
	sourceObjectID uint32, motion abilityraknet.ProjectileSnapshot, now time.Time,
) zonenpc.Snapshot {
	// Build-103 template chunk 38 retains a living, non-stealthed lock
	// before looking for a new hostile target around the projectile itself.
	if motion.TargetObjectID != 0 && motion.TargetObjectID != sourceObjectID {
		target, isFound := enemies.NPC(motion.TargetObjectID)
		if isFound && target.IsPublished && !target.IsDefeated && target.HitPoint > 0 &&
			!isHeroHomingTargetStealthed(member, enemies, target) {
			return target
		}
	}
	return closestHeroHomingTarget(member, enemies, game.Vec3(motion.Position), now)
}

func heroHomingAim(runtime campaignAbilityCommandRuntime, member gameplayPeerSession, target zonenpc.Snapshot) (sim.Position, error) {
	if target.Plan.ObjectID == 0 {
		return sim.Position{}, nil
	}
	geometry, isFallback, err := abilityTargetProjectileGeometryLocked(runtime, member, target)
	if err != nil {
		return sim.Position{}, fmt.Errorf("heroHomingGeometry: %w", err)
	}
	aim := target.Plan.Position
	if !isFallback || geometry.TargetMinimum != geometry.TargetMaximum {
		aim = campaignProjectileAimPosition(aim, target.Plan.NPCProfile.FootprintRadius, geometry)
	}
	return sim.Position(aim), nil
}

func closestHeroHomingTarget(member gameplayPeerSession, enemies zoneability.TargetReader, origin game.Vec3, now time.Time) zonenpc.Snapshot {
	var closest zonenpc.Snapshot
	var closestDistance float32
	for _, target := range nearbyTargets(enemies, origin, defaultProjectileHomingSearchRadius) {
		profile := target.Plan.NPCProfile
		if !zoneability.IsHostileTarget(target) || target.Plan.IsFixture ||
			profile.NPCType == heroHomingDestructibleNPCType || profile.NounType == game.NounTypeDestructibleOrnament ||
			isHeroHomingTargetStealthed(member, enemies, target) {
			continue
		}
		if arenaTargets, isArena := enemies.(*arenaAbilityTargets); isArena {
			if arenaTargets.isIntangible(target.Plan.ObjectID, now) {
				continue
			}
		} else if target.IsIntangibleAt(now) {
			continue
		}
		distance := target.Plan.Position.Sub(origin).Length()
		if distance >= defaultProjectileHomingSearchRadius+target.Plan.SpatialRadius() {
			continue
		}
		if closest.Plan.ObjectID == 0 || distance < closestDistance ||
			distance == closestDistance && target.Plan.ObjectID < closest.Plan.ObjectID {
			closest, closestDistance = target, distance
		}
	}
	return closest
}

func isHeroHomingTargetStealthed(member gameplayPeerSession, enemies zoneability.TargetReader, target zonenpc.Snapshot) bool {
	if arenaTargets, isArena := enemies.(*arenaAbilityTargets); isArena {
		_, enemy, isFound := arenaTargets.member(target.Plan.ObjectID)
		return isFound && enemy.isArenaStealthed()
	}
	return target.IsSpawnStealthActive || member.zone.NPCs().IsStealthed(target.Plan.ObjectID)
}
