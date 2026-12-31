package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	geometryraknet "github.com/darkspinnet/darkspin/server/zone/geometry/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

func (r campaignNPCActionRuntime) produceHasterProjectile(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, error) {
	resume := campaignNPCProjectileSchedule{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, sourceObjectID: objectID, timestamp: timestamp,
		kind: campaignNPCProjectileHaster,
	}
	isDeferred, err := r.pursuit.deferAction(
		packet, sessionKey, generation, objectID, timestamp,
		resume.resume,
	)
	if err != nil {
		return nil, fmt.Errorf("enemyHasterProjectileStun: %w", err)
	}
	if isDeferred {
		return nil, nil
	}
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound &&
		peerSession.isCampaignNPCSourceActive(generation, objectID)
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	enemy, isEnemyFound := peerSession.zone.NPCs().NPC(objectID)
	if !isEnemyFound || enemy.IsDefeated {
		r.registry.mutex.Unlock()
		r.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	peerSession, err = r.pursuit.advanceTargetPoseLocked(
		peerSession, enemy.TargetObjectID,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("enemyHasterTargetPose: %w", err)
	}
	target, isTargetFound := peerSession.campaignNPCTarget(
		generation, enemy.TargetObjectID,
	)
	if !isTargetFound {
		r.registry.mutex.Unlock()
		r.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	hasteAttackSpeed, hasteCooldownReduction, hasteMovementSpeedBuff :=
		peerSession.zone.NPCs().HasteProfile(objectID, r.now())
	plan, planErr := planCampaignNPCHasterAttack(
		enemy, target.ObjectID, target.Position, target.ActorFootprintRadius,
	)
	if planErr == nil {
		plan.Profile = applyNPCHaste(
			plan.Profile, hasteAttackSpeed,
			hasteCooldownReduction, hasteMovementSpeedBuff,
		)
	}
	if planErr != nil {
		profile, isProfileFound := zonenpc.ActionProfileForNoun(enemy.Plan.NounName)
		attackProfile := zonenpc.ZelemHasterAttackProfile()
		attackProfile = zonenpc.ApplyAffixTiming(attackProfile, enemy.Plan)
		if isProfileFound && profile.Family == zonenpc.ActionZelemHaster {
			attackProfile.MovementSpeed = profile.MovementSpeed
			attackProfile.NonCombatMovementSpeed = profile.NonCombatMovementSpeed
			attackProfile = applyNPCHaste(
				attackProfile, hasteAttackSpeed,
				hasteCooldownReduction, hasteMovementSpeedBuff,
			)
		}
		action, actionErr := campaignNPCActionWithProfile(
			enemy.Plan, target.ObjectID, target.Position,
			attackProfile, target.ActorFootprintRadius,
		)
		r.registry.mutex.Unlock()
		if actionErr != nil {
			return nil, fmt.Errorf("enemyHasterPursuitAction: %w", actionErr)
		}
		if !action.IsPursuitNeeded {
			r.releaseAction(sessionKey, generation, objectID)
			return nil, nil
		}
		pursuitPackets, marshalErr := npcraknet.Pursuit(action)
		if marshalErr != nil {
			return nil, fmt.Errorf("enemyHasterPursuitMarshal: %w", marshalErr)
		}
		scheduleErr := r.pursuit.schedule(
			packet, sessionKey, generation, objectID, timestamp,
			action.TargetPosition, action.Profile, resume.resume,
		)
		if scheduleErr != nil {
			r.releaseAction(sessionKey, generation, objectID)
			r.logger.Printf("RakNet campaign Haster pursuit not scheduled object=%d: %v", objectID, scheduleErr)
		}
		return pursuitPackets, nil
	}
	if peerSession.zone.NPCRandom() == nil {
		r.registry.mutex.Unlock()
		return nil, errors.New("enemy random unavailable")
	}
	result, commitErr := zonenpc.CommitAttack(
		peerSession.zone.NPCRandom(), plan, enemy.EffectiveCriticalRating(), r.program.Critical,
	)
	if commitErr != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("enemyHasterCommit: %w", commitErr)
	}
	ability, abilityErr := campaignNPCHasterProjectileAbility(plan.Profile)
	if abilityErr != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("enemyHasterAbility: %w", abilityErr)
	}
	geometry, geometryErr := r.program.ProjectileGeometry(0)
	if geometryErr != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("enemyHasterGeometry: %w", geometryErr)
	}
	projectileObjectID, objectIDErr := peerSession.reserveCampaignProjectileIDs(1, 1000)
	if objectIDErr != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("enemyHasterObjectID: %w", objectIDErr)
	}
	aimGeometry := geometry
	if isCampaignNPCProjectileSampled(plan.Profile) {
		var isAimGeometryFallback bool
		aimGeometry, isAimGeometryFallback = r.projectileTargetGeometryLocked(&peerSession, target, geometry)
		if isAimGeometryFallback {
			r.logger.Printf("RakNet enemy projectile aim geometry fallback source=%d target=%d", objectID, target.ObjectID)
		}
	}
	sourcePosition, targetPosition := campaignNPCProjectileEndpoints(
		enemy, target, aimGeometry, r.program.NounPhysics[enemy.Plan.NounName],
	)
	sourcePosition = campaignNPCProjectileSourceOffset(sourcePosition, targetPosition, plan.Profile.ProjectileOffset)
	sourcePosition.Z += plan.Profile.ProjectileOffset.Z
	sourceFootprint := enemy.Plan.ActorFootprintRadius()
	launchPosition := campaignProjectileLaunchPosition(
		sourcePosition, targetPosition, sourceFootprint,
	)
	distance := zoneability.Distance(launchPosition, targetPosition)
	collisionDelay := max(
		time.Duration(float64(distance)/float64(ability.Speed)*float64(time.Second)),
		abilityraknet.ProjectileCollisionTick,
	)
	impactDeadline := ability.HitDelay + collisionDelay
	facing := geometryraknet.Direction(
		raknet.Vector3{
			X: sourcePosition.X, Y: sourcePosition.Y, Z: sourcePosition.Z,
		},
		raknet.Vector3{
			X: targetPosition.X, Y: targetPosition.Y, Z: targetPosition.Z,
		},
	)
	startedAt := r.now()
	definition := r.program.ProjectileDefinition(ability.ProjectileNoun, 0)
	volume := definition.CreatureVolumeFor(false)
	flight, flightErr := newCampaignNPCProjectileFlight(plan.Profile, ability, launchPosition,
		sim.Position(facing), volume, startedAt)
	if flightErr != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("enemyHasterFlight: %w", flightErr)
	}
	if flight != nil {
		distance = ability.Distance
		collisionDelay = max(flight.collision.Duration(), abilityraknet.ProjectileCollisionTick)
		impactDeadline = ability.HitDelay + collisionDelay
	}
	var expectedGeometryCollision *sim.Position
	if flight != nil {
		direction := geometryraknet.Direction(raknet.Vector3(launchPosition), raknet.Vector3(targetPosition))
		expected, predictionErr := predictProjectileObstacle(peerSession.zone.Navigation(), sim.Position(launchPosition),
			sim.Position(direction), ability.Distance, definition.OtherVolume)
		if predictionErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("enemyHasterPrediction: %w", predictionErr)
		}
		expectedGeometryCollision = expected
	}
	projectileRun, immediatePackets, runErr := abilityraknet.NewProjectileRun(abilityraknet.ProjectileInput{
		StartedAt: startedAt, IsCollisionSampled: flight != nil,
		ExpectedGeometryCollision: expectedGeometryCollision,
		Ability:                   ability, ActorObjectID: objectID, TargetObjectID: target.ObjectID,
		ProjectileObjectID: projectileObjectID,
		ActorPosition: sim.Position{
			X: sourcePosition.X, Y: sourcePosition.Y, Z: sourcePosition.Z,
		},
		TargetPosition: sim.Position{
			X: targetPosition.X, Y: targetPosition.Y, Z: targetPosition.Z,
		},
		ActorFacing: sim.Position{X: facing.X, Y: facing.Y, Z: facing.Z},
		ImpactPosition: sim.Position{
			X: targetPosition.X, Y: targetPosition.Y, Z: targetPosition.Z,
		},
		FootprintRadius: sourceFootprint,
		CollisionDelay:  collisionDelay, IsDirectHit: true, IsCollisionExternallyDriven: true,
		IsPiercing: plan.Profile.IsProjectilePiercing,
		Damage:     result.Damage, IsCritical: result.IsCritical,
		TargetHitPoint: target.HitPoint, TargetManaPoint: target.ManaPoint,
		ActorTeam: 0, SourceTime: timestamp,
	})
	if runErr != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("enemyHasterProjectileRun: %w", runErr)
	}
	idlePackets, isWindowSet, idleErr := prepareNPCIdleWindow(peerSession.zone.NPCs(), enemy,
		startedAt, ability.ReleaseDelay, ability.Cooldown)
	if idleErr != nil || !isWindowSet {
		projectileRun.Stop()
		r.registry.mutex.Unlock()
		if idleErr != nil {
			return nil, fmt.Errorf("enemyHasterIdle: %w", idleErr)
		}
		return nil, nil
	}
	immediatePackets = append(idlePackets, immediatePackets...)
	trackErr := peerSession.trackCampaignNPCProjectile(projectileObjectID, projectileRun)
	if trackErr != nil {
		projectileRun.Stop()
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("enemyHasterProjectileTrack: %w", trackErr)
	}
	if flight == nil {
		projectileRun.AddDeadline(impactDeadline)
	}
	lastProjectileDeadline := projectileRun.LastDeadline()
	binding := peerSession.binding
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()

	projectileDeadlines := projectileRun.Deadlines()
	projectileSchedule := campaignNPCProjectileSchedule{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, sourceObjectID: objectID,
		projectileObjectID: projectileObjectID, timestamp: timestamp,
		impactDeadline: impactDeadline, lastDeadline: lastProjectileDeadline,
		nextDelay: ability.ReleaseDelay,
		kind:      campaignNPCProjectileHaster, source: enemy, target: target,
		plan: plan, result: result, geometry: geometry, facing: facing,
		binding: binding, run: projectileRun, flight: flight,
		projectileSourcePosition:    sourcePosition,
		projectileTargetPosition:    targetPosition,
		isProjectileTrajectoryFound: true,
		retirement: &campaignProjectileRetirement{
			originalZone: peerSession.zone, generation: generation, objectID: projectileObjectID, run: projectileRun,
		},
	}
	producers := make([]raknet.ScheduledPacketProducer, 0, len(projectileDeadlines)+1)
	for _, scheduledDeadline := range projectileDeadlines {
		producers = append(
			producers, projectileSchedule.producer(scheduledDeadline),
		)
	}
	producers = append(producers, raknet.ScheduledPacketProducer{
		Delay: ability.ReleaseDelay, Produce: projectileSchedule.next,
	})
	cancel, scheduleErr := scheduleNPCProducers(r.registry, packet, producers)
	if scheduleErr == nil && cancel == nil {
		scheduleErr = errors.New("nil cancellation")
	}
	if scheduleErr != nil {
		r.projectile.retire(
			sessionKey, generation, projectileObjectID, projectileRun,
		)
		return nil, fmt.Errorf("enemyHasterSchedule: %w", scheduleErr)
	}
	r.registry.mutex.Lock()
	currentSession, isCurrentFound := r.registry.sessions[sessionKey]
	isTracked := isCurrentFound && currentSession.generation == generation && currentSession.zone == projectileSchedule.retirement.originalZone && !projectileSchedule.retirement.isRetired && !projectileSchedule.retirement.isRetirementPending &&
		currentSession.campaignNPCProjectiles[projectileObjectID] == projectileRun
	var sourceRetireErr error
	if isTracked && !currentSession.isCampaignNPCSourceGenerationActive(generation, objectID, enemy.ActionGeneration) {
		// Scheduling releases the registry lock. A killing hit or replacement
		// action can win before admission; do not publish its old cast afterward.
		isTracked = false
		sourceRetireErr = r.registry.retireCampaignProjectileLocked(projectileSchedule.retirement)
	}
	if isTracked {
		r.registry.queueCampaignProjectilePublicationLocked(projectileSchedule.retirement, sessionKey, immediatePackets)
		r.registry.admitCampaignProjectilePublicationLocked(projectileSchedule.retirement, sessionKey)
	}
	if isTracked && flight == nil {
		projectileRun.SetCancel(cancel)
	}
	r.registry.mutex.Unlock()
	if !isTracked {
		cancel()
		projectileRun.Stop()
		r.releaseActionGeneration(sessionKey, generation, objectID, plan.ActionGeneration)
		if sourceRetireErr != nil {
			return nil, fmt.Errorf("enemyHasterSourceRetire: %w", sourceRetireErr)
		}
		return nil, nil
	}
	r.logger.Printf(
		"RakNet projectile trajectory launched kind=npc projectile=%d source=%d target=%d ability=%q origin=(%.3f,%.3f,%.3f) launch=(%.3f,%.3f,%.3f) aim=(%.3f,%.3f,%.3f) target_velocity=(%.3f,%.3f,%.3f) travel=%.3f delay_ms=%d homing=%t piercing=%t event_unix_nano=%d motion_origin_unix_nano=%d motion_launch_unix_nano=%d",
		projectileObjectID, objectID, target.ObjectID, plan.Profile.AbilityName,
		sourcePosition.X, sourcePosition.Y, sourcePosition.Z,
		launchPosition.X, launchPosition.Y, launchPosition.Z,
		targetPosition.X, targetPosition.Y, targetPosition.Z,
		target.LinearVelocity.X, target.LinearVelocity.Y,
		target.LinearVelocity.Z, distance, collisionDelay.Milliseconds(),
		plan.Profile.HomingDelay > 0, plan.Profile.IsProjectilePiercing,
		r.now().UnixNano(), startedAt.UnixNano(), startedAt.Add(ability.HitDelay).UnixNano(),
	)
	return nil, nil
}
