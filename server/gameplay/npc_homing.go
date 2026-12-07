package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/zone"
)

const markOfZelemID = 0xbf77e6b0
const polarisSeekerSearchRadius = 20
const nocturnaHomerSearchRadius = 10

func isNPCProjectileTargetRevalidated(abilityName string) bool {
	switch abilityName {
	case "ZelemMarkSeeker", "NocturnaSpecialHomer",
		"CitadelSpecificFour_Bolt", "CitadelSpecialTwo_HomingStun", "HomingSwarm",
		"ZelemBasicRangedHomingProjectile":
		return true
	default:
		return false
	}
}

func (e campaignNPCProjectileStep) revalidateHomingTargetLocked(member *gameplayPeerSession, now time.Time) ([]byte, error) {
	schedule := e.schedule
	snapshot := schedule.run.Snapshot(now)
	if !snapshot.IsActive || snapshot.IsFrozen {
		return nil, nil
	}
	target, isFound := member.campaignNPCAttackTarget(schedule.generation, schedule.plan.SourceObjectID, snapshot.TargetObjectID)
	origin := game.Vec3(snapshot.Position)
	switch schedule.plan.Profile.AbilityName {
	case "NocturnaSpecialHomer":
		// Chunk 146 always searches first. Only when that query is empty
		// does the authored validator fall back to its previous live target.
		closest := e.closestNPCHomingTarget(member, origin, nocturnaHomerSearchRadius, 0, now, false)
		if closest.ObjectID != 0 {
			target = closest
		}
	case "ZelemMarkSeeker":
		if !isFound || !member.zone.Effect().HasActiveOnTarget(markOfZelemID, target.ObjectID, now) {
			target = e.closestNPCHomingTarget(member, origin, polarisSeekerSearchRadius, markOfZelemID, now, false)
		}
	default:
		// The default template keeps the previous living, visible target
		// before running its hostile query from the projectile position.
		if !isFound {
			target = e.closestNPCHomingTarget(member, origin, defaultProjectileHomingSearchRadius, 0, now, true)
		}
	}
	var aim game.Vec3
	if target.ObjectID != 0 {
		geometry, isFallback := schedule.runtime.projectileTargetGeometryLocked(member, target, schedule.geometry)
		aim = target.Position
		if !isFallback {
			aim.Z += geometry.TargetMaximum.Z * 0.5
		} else if target.ObjectID == schedule.target.ObjectID {
			aim = schedule.projectileTargetPosition.Add(target.Position.Sub(schedule.target.Position))
		}
	}
	packet, err := schedule.run.SetDeferredHomingTarget(now, target.ObjectID, sim.Position(aim))
	if err != nil {
		return nil, fmt.Errorf("npcHomingTarget: %w", err)
	}
	return packet, nil
}

// LiveNPCTargets supplies living non-stealthed heroes and targetable
// companions. Those are the supported hostile creatures for these NPCs.
func (e campaignNPCProjectileStep) closestNPCHomingTarget(member *gameplayPeerSession, origin game.Vec3,
	radius float32, modifierID uint32, now time.Time, isIntangibleExcluded bool,
) zone.NPCTarget {
	var closest zone.NPCTarget
	var closestDistance float32
	for _, candidate := range member.zone.LiveNPCTargets() {
		distance := candidate.Position.Sub(origin).Length()
		if distance >= radius+member.zone.NPCTargetSpatialRadius(candidate) ||
			modifierID != 0 && !member.zone.Effect().HasActiveOnTarget(modifierID, candidate.ObjectID, now) {
			continue
		}
		if isIntangibleExcluded && e.isIntangibleNPCHomingTarget(member, candidate, now) {
			continue
		}
		if closest.ObjectID == 0 || distance < closestDistance ||
			distance == closestDistance && candidate.ObjectID < closest.ObjectID {
			closest, closestDistance = candidate, distance
		}
	}
	return closest
}

func (e campaignNPCProjectileStep) isIntangibleNPCHomingTarget(member *gameplayPeerSession, target zone.NPCTarget, now time.Time) bool {
	if target.IsHero {
		targetSession, targetSessionKey := e.schedule.runtime.heroTargetSession(member, target)
		if targetSessionKey == "" {
			return targetSession == member && member.isHeroIntangible(now)
		}
		return targetSession.isHeroIntangible(now)
	}
	companion, isFound := member.zone.Companion().Snapshot(target.ObjectID)
	return isFound && companion.IsIntangible
}
