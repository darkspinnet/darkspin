package gameplay

import (
	"context"
	"fmt"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// produceFlight is entered with the peer registry locked, like the terminal
// impact producers. The shared flight owns collision; the run owns wire events.
func (e campaignProjectileStep) produceFlight(
	peerSession gameplayPeerSession,
) ([][]byte, error) {
	schedule := e.schedule
	isFinalScheduledStep := e.deadline >= schedule.run.LastDeadline()
	// A delayed scheduler must not replay old flight segments against a new
	// target pose. Catch up once to elapsed time; queued callbacks then observe
	// the same or a later sample, never a regressed simulator clock.
	now := schedule.runtime.now()
	e.deadline = max(e.deadline, schedule.run.Now(), now.Sub(schedule.startedAt))
	// Projectile template 38 pays at launch, once for the entire volley.
	if schedule.payment != nil && !schedule.payment.isPaid && e.deadline >= schedule.projectile.HitDelay {
		if peerSession.isCampaignWindupInterrupted(schedule.sourceObjectID, schedule.creatureIndex, now) {
			// The release acknowledgement shares this producer group.
			schedule.run.ClearCancel()
			schedule.retirement.isRetirementPending = true
			schedule.runtime.registry.mutex.Unlock()
			return nil, nil
		}
		paymentPackets, payErr := schedule.payment.payAtImpact(schedule.runtime, &peerSession,
			schedule.sourceObjectID, schedule.creatureIndex)
		if payErr != nil {
			schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("launchPayment: %w", payErr)
		}
		if schedule.retirement.arenaGameID != 0 {
			schedule.runtime.registry.sessions[schedule.sessionKey] = peerSession
			schedule.runtime.registry.queueArenaProjectilePacketsLocked(schedule.retirement, schedule.sessionKey, paymentPackets)
			peerSession = schedule.runtime.registry.sessions[schedule.sessionKey]
		} else {
			peerSession.queueCampaignPackets(paymentPackets)
			schedule.runtime.registry.sessions[schedule.sessionKey] = peerSession
		}
	}
	packets, err := schedule.run.Advance(context.Background(), e.deadline)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("flightAdvance: %w", err)
	}
	if e.deadline < schedule.projectile.HitDelay || schedule.flight.IsResolved() {
		e.finishFlightLocked(&peerSession)
		schedule.runtime.registry.mutex.Unlock()
		return packets, nil
	}
	if contact := schedule.retirement.flakContact; contact != nil {
		segments := []sim.ProjectileMotionSegment{{
			Position: contact.Position, Direction: contact.Direction, IsBlocked: true,
		}}
		result, contactErr := schedule.flight.AdvanceMotion(e.deadline-schedule.projectile.HitDelay, segments, false, nil)
		if contactErr != nil {
			schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("flakContact: %w", contactErr)
		}
		return e.resolveWorldContactLocked(peerSession, packets, result, contact.Direction)
	}
	if schedule.wave != nil {
		return e.produceWaveFlight(peerSession, now, isFinalScheduledStep, packets)
	}
	enemies := schedule.runtime.registry.abilityTargetsLocked(schedule.runtime, peerSession, schedule.definition, schedule.packet.SourceTime)
	if isHeroProjectileTargetRevalidated(schedule.projectile) {
		homingPacket, homingErr := schedule.revalidateHeroHomingTarget(peerSession, enemies, now)
		if homingErr != nil {
			schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("flightHomingTarget: %w", homingErr)
		}
		if homingPacket != nil {
			packets = append(packets, homingPacket)
		}
	} else if schedule.projectile.IsHoming && schedule.targetObjectID != 0 {
		target, isTargetFound := enemies.NPC(schedule.targetObjectID)
		if isTargetFound && target.IsPublished && !target.IsDefeated && target.HitPoint > 0 {
			geometry, isFallback, geometryErr := abilityTargetProjectileGeometryLocked(schedule.runtime, peerSession, target)
			if geometryErr != nil {
				schedule.runtime.registry.mutex.Unlock()
				return nil, fmt.Errorf("homingGeometry: %w", geometryErr)
			}
			// The conservative fallback is shared with the collision sweep.
			if !isFallback || geometry.TargetMinimum != geometry.TargetMaximum {
				aim := campaignProjectileAimPosition(target.Plan.Position, target.Plan.NPCProfile.FootprintRadius, geometry)
				err = schedule.run.SteerHomingTarget(now, sim.Position(aim))
				if err != nil {
					schedule.runtime.registry.mutex.Unlock()
					return nil, fmt.Errorf("homingSteer: %w", err)
				}
			}
		}
	}
	if schedule.definition.Name == "MissileTempestBasic" {
		homingPackets, homingErr := schedule.trackMissileTarget(peerSession, now)
		if homingErr != nil {
			schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("missileHoming: %w", homingErr)
		}
		packets = append(packets, homingPackets...)
	}
	snapshot, segments := schedule.run.SampleCollisionMotion(now)
	targets := make([]sim.ProjectileCollisionTarget, 0)
	var ghostIDs []uint32
	arenaTargets, isArena := enemies.(*arenaAbilityTargets)
	fallbackObjectIDs := make(map[uint32]bool)
	fallbackCount := 0
	volume := schedule.runtime.program.ProjectileDefinition(schedule.projectile.ProjectileNoun, 0).OtherVolume
	for _, target := range flightCandidates(enemies, snapshot, segments, volume) {
		if !target.IsPublished || target.IsDefeated || target.HitPoint <= 0 || target.IsIntangibleAt(now) ||
			!isSupportHealerBasicImpactTarget(target) {
			continue
		}
		geometry, isFallback, geometryErr := abilityTargetProjectileGeometryLocked(schedule.runtime, peerSession, target)
		if geometryErr != nil {
			schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("flightGeometry[%d]: %w", target.Plan.ObjectID, geometryErr)
		}
		if isFallback {
			fallbackCount++
			fallbackObjectIDs[target.Plan.ObjectID] = true
		}
		targets = append(targets, sim.ProjectileCollisionTarget{
			ObjectID: target.Plan.ObjectID, Position: sim.Position(target.Plan.Position),
			Minimum: geometry.TargetMinimum, Maximum: geometry.TargetMaximum,
		})
		if isArena && arenaTargets.isGhostFormTarget(target.Plan.ObjectID) {
			ghostIDs = append(ghostIDs, target.Plan.ObjectID)
		}
	}
	mesh := schedule.runtime.registry.abilityNavigationLocked(peerSession)
	segments, err = clipProjectileObstacles(mesh, segments, volume)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("flightObstacles: %w", err)
	}
	result, ghostPackets, err := schedule.retirement.ghostContacts.advance(schedule.flight,
		e.deadline-schedule.projectile.HitDelay, segments, snapshot.IsActive && snapshot.RemainingDistance <= 0,
		targets, ghostIDs,
	)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("flightCollision: %w", err)
	}
	packets = append(packets, ghostPackets...)
	for _, objectID := range schedule.retirement.ghostContacts.newContactIDs {
		packets = append(packets, arenaTargets.ghostSpeedPacketsLocked(objectID)...)
	}
	if !result.IsResolved {
		schedule.runtime.registry.mutex.Unlock()
		// Freeze and slow can extend flight beyond its original final callback.
		// Only the last nominal step starts this chain, even if callbacks arrive
		// late together and all catch up to the same elapsed time.
		if isFinalScheduledStep {
			if schedule.packet.ScheduleFunc == nil {
				return nil, fmt.Errorf("flightResume: scheduler unavailable")
			}
			next := campaignProjectileStep{schedule: schedule, deadline: e.deadline + abilityraknet.ProjectileCollisionTick}
			err = schedule.packet.ScheduleFunc(abilityraknet.ProjectileCollisionTick, next.produceContinuation)
			if err != nil {
				return nil, fmt.Errorf("flightResume: %w", err)
			}
		}
		return packets, nil
	}
	if result.TargetObjectID == 0 {
		return e.resolveWorldContactLocked(peerSession, packets, result, snapshot.Direction)
	}
	target, isFound := enemies.NPC(result.TargetObjectID)
	if !isFound {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("flightContact: target %d unavailable", result.TargetObjectID)
	}
	plan := schedule.plan
	plan.TargetObjectID = result.TargetObjectID
	if schedule.projectile.DamagePerSpeedUnit > 0 {
		// Build 103's CalculateDamage adds current projectile speed to the
		// authored range before TakeDamage applies attacker-side scaling.
		bonusDamage := result.Speed * schedule.projectile.DamagePerSpeedUnit
		plan.Damage, err = zoneability.ProjectDamage(
			schedule.creature, schedule.projectile,
			schedule.projectile.MinimumDamage+bonusDamage,
			schedule.projectile.MaximumDamage+bonusDamage,
		)
		if err != nil {
			schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("flightSpeedDamage: %w", err)
		}
	}
	schedule.runtime.logger.Printf(
		"RakNet projectile flight contact projectile=%d selected_target=%d struck_target=%d struck_geometry_fallback=%t distance=%.3f speed=%.3f flight_ms=%d candidate_count=%d geometry_fallback_count=%d",
		schedule.projectileObjectID, schedule.targetObjectID, result.TargetObjectID,
		fallbackObjectIDs[result.TargetObjectID],
		result.Distance, result.Speed, (e.deadline - schedule.projectile.HitDelay).Milliseconds(),
		len(targets), fallbackCount,
	)
	if schedule.isElectronSphere {
		impactPackets, impactErr := e.produceElectronSplash(peerSession, result.TargetObjectID, game.Vec3(result.Position))
		if impactErr != nil {
			return nil, fmt.Errorf("electronContact: %w", impactErr)
		}
		return append(packets, impactPackets...), nil
	}
	impactPackets, err := e.produceContact(peerSession, target, plan, sim.ProjectileBoxCollision{
		Position: result.Position, TravelDistance: result.Distance, IsDirectHit: true,
	})
	if err != nil {
		return nil, fmt.Errorf("flightCommit: %w", err)
	}
	return append(packets, impactPackets...), nil
}

func (e campaignProjectileStep) resolveWorldContactLocked(peerSession gameplayPeerSession, packets [][]byte,
	result sim.ProjectileFlightResult, direction sim.Position,
) ([][]byte, error) {
	schedule := e.schedule
	if schedule.isElectronSphere {
		impactPackets, impactErr := e.produceElectronSplash(peerSession, 0, game.Vec3(result.Position))
		if impactErr != nil {
			return nil, fmt.Errorf("electronExpiry: %w", impactErr)
		}
		return append(packets, impactPackets...), nil
	}
	if schedule.isAreaImpact() {
		impactPackets, impactErr := e.produceProjectileAreaImpact(peerSession, result.Position, schedule.plan.Damage)
		if impactErr != nil {
			return nil, fmt.Errorf("projectileAreaExpiry: %w", impactErr)
		}
		return append(packets, impactPackets...), nil
	}
	impactPackets, resolveErr := schedule.run.ResolveWorldCollision(
		context.Background(), e.deadline, result.IsBlocked, result.Position, direction,
	)
	if resolveErr != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("flightExpire: %w", resolveErr)
	}
	e.finishFlightLocked(&peerSession)
	schedule.runtime.registry.mutex.Unlock()
	outcome := "range-expired"
	if result.IsBlocked {
		outcome = "obstacle"
	}
	schedule.runtime.logger.Printf(
		"RakNet projectile trajectory resolved kind=hero-basic projectile=%d source=%d target=%d outcome=%s endpoint=(%.3f,%.3f,%.3f) distance=%.3f flight_ms=%d",
		schedule.projectileObjectID, schedule.sourceObjectID, schedule.targetObjectID,
		outcome, result.Position.X, result.Position.Y, result.Position.Z, result.Distance,
		(e.deadline - schedule.projectile.HitDelay).Milliseconds(),
	)
	return append(packets, impactPackets...), nil
}

// flightCandidateMargin is added to the reach of a nearby query. It covers the
// largest actor bound and a target that moves during the step.
const flightCandidateMargin = float32(40)

// flightCandidates limits the 16 ms collision sweep to actors near the swept
// path. Copying every living actor costs 13 KB each under the registry lock.
func flightCandidates(
	enemies zoneability.TargetReader, snapshot abilityraknet.ProjectileSnapshot,
	segments []sim.ProjectileMotionSegment, volume sim.ProjectileVolume,
) []zonenpc.Snapshot {
	reach := float32(0)
	for _, segment := range segments {
		offset := game.Vec3(segment.Position).Sub(game.Vec3(snapshot.Position))
		offset.Z = 0
		reach = max(reach, offset.Length()+segment.Distance)
	}
	return nearbyTargets(enemies, game.Vec3(snapshot.Position), reach+max(volume.Radius, volume.HalfExtent.X+volume.HalfExtent.Y))
}

// nearbyTargets is LiveSnapshots for a caller that only needs the actors within
// reach of center. An Arena match has a handful of targets and no such query.
func nearbyTargets(enemies zoneability.TargetReader, center game.Vec3, reach float32) []zonenpc.Snapshot {
	campaign, isCampaign := enemies.(interface {
		LiveSnapshotsNear(game.Vec3, float32) []zonenpc.Snapshot
	})
	if !isCampaign {
		return enemies.LiveSnapshots()
	}
	return campaign.LiveSnapshotsNear(center, reach+flightCandidateMargin)
}

func (e campaignProjectileStep) produceContinuation() ([][]byte, error) {
	packets, err := e.produceTracked()
	if err == nil {
		return packets, nil
	}
	return nil, fmt.Errorf("flightContinuation: %w", err)
}

func (e campaignProjectileStep) produceTracked() ([][]byte, error) {
	retirement := e.schedule.retirement
	if retirement == nil {
		packets, err := e.produce()
		if err != nil {
			return nil, fmt.Errorf("flightProduce: %w", err)
		}
		return packets, nil
	}
	e.schedule.runtime.registry.mutex.Lock()
	member, isFound := e.schedule.runtime.registry.sessions[e.schedule.sessionKey]
	isCurrent := isFound && member.generation == e.schedule.generation && member.zone == retirement.originalZone &&
		member.sageAttacks[e.schedule.projectileObjectID] == e.schedule.run
	isStarted := isCurrent && e.schedule.runtime.registry.beginCampaignProjectilePublicationLocked(retirement)
	e.schedule.runtime.registry.mutex.Unlock()
	if !isStarted {
		return nil, nil
	}
	packets, err := e.produce()
	e.schedule.runtime.registry.mutex.Lock()
	retireErr := e.schedule.runtime.registry.finishCampaignProjectilePublicationLocked(retirement, e.schedule.sessionKey, packets, err)
	if err != nil {
		member, isFound = e.schedule.runtime.registry.sessions[e.schedule.sessionKey]
		if isFound && member.generation == e.schedule.generation {
			member.basicSequenceSession().ReleaseHeld()
			e.schedule.runtime.registry.sessions[e.schedule.sessionKey] = member
		}
	}
	e.schedule.runtime.registry.mutex.Unlock()
	if retireErr != nil && e.schedule.runtime.logger != nil {
		e.schedule.runtime.logger.Printf("RakNet projectile producer cleanup failed projectile=%d: %v", e.schedule.projectileObjectID, retireErr)
	}
	if err != nil {
		return nil, fmt.Errorf("flightProduce: %w", err)
	}
	return nil, nil
}

func (e campaignProjectileStep) finishFlightLocked(peerSession *gameplayPeerSession) {
	schedule := e.schedule
	if !schedule.flight.IsResolved() || e.deadline < schedule.projectile.ReleaseDelay {
		return
	}
	delete(peerSession.sageAttacks, schedule.projectileObjectID)
	schedule.runtime.registry.sessions[schedule.sessionKey] = *peerSession
}
