package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	geometryraknet "github.com/darkspinnet/darkspin/server/zone/geometry/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

func (e campaignAbilityCommandRuntime) heroProjectileHeight(noun uint32, fallback float32) float32 {
	// Hero ObjectCreate uses scale one independently of graphics scale.
	physics := e.program.NounPhysicsByID[noun]
	return e.program.NavigationFootprintsByNoun[noun].ProjectileCenterHeight(1, max(fallback, physics.BoundMaximum.Z*0.5))
}

func (r campaignAbilityCommandRuntime) handleProjectileBasic(
	request campaignCharacterAbilityRequest,
	peerSession gameplayPeerSession, creature game.GameplayCreature,
	definition sim.AbilityDefinition, plan zoneability.BasicPlan,
	targetObjectID uint32, maximumRange float32,
	activeAbilityID uint32, isElectronSphereRequest bool,
	isBasicHeldRepeat bool, isBasicHeldInput bool,
	sessionKey string, abilityStartTime time.Time,
	directAggro campaignDirectAggroPublication,
) ([][]byte, error) {
	var err error
	packet := request.packet
	command := request.command
	previousProjectileObjectID := peerSession.nextProjectileObjectID
	plan.SourceRank = 1
	if peerSession.isOverdriveActiveAt(abilityStartTime) {
		plan.SourceRank = 3
	}
	cooldownKey := zoneability.CooldownProjectileBasic
	isActiveRequest := activeAbilityID != 0
	if isActiveRequest {
		cooldownKey = zoneability.HeroAbilityCooldown(activeAbilityID)
	}
	if !peerSession.abilityCooldownSession().IsReady(cooldownKey, abilityStartTime) ||
		!peerSession.isAbilityReleaseReady(abilityStartTime) {
		r.registry.mutex.Unlock()
		return request.reject("cooldown or release unavailable")
	}
	projectileDefinition := plan.Definition
	isHomingTargetRevalidated := isHeroProjectileTargetRevalidated(projectileDefinition)
	// The projectile template scales travel independently of cast range.
	projectileDefinition.Distance *= 1 + creature.RangeIncrease
	previousBasicSequence := peerSession.basicSequenceSession().Snapshot()
	selection, selectionErr := zoneability.SelectActivation(projectileDefinition)
	if !isActiveRequest {
		if !isBasicHeldRepeat {
			peerSession.basicSequenceSession().SetHeld(isBasicHeldInput)
		}
		selection, selectionErr = peerSession.basicSequenceSession().Accept(
			abilityStartTime, projectileDefinition,
		)
	}
	if selectionErr != nil {
		if !isActiveRequest {
			peerSession.basicSequenceSession().Restore(
				previousBasicSequence,
				peerSession.basicSequenceSession().Revision(),
			)
		}
		r.registry.mutex.Unlock()
		return request.reject(selectionErr.Error())
	}
	basicSequenceRevision := peerSession.basicSequenceSession().Revision()
	sequenceRollback := campaignBasicSequenceRollback{
		sequence: peerSession.basicSequenceSession(), snapshot: previousBasicSequence,
		revision: basicSequenceRevision, isArmed: !isActiveRequest,
	}
	defer sequenceRollback.restore()
	projectileDefinition.AnimationName = selection.AnimationName
	projectileDefinition.HitDelay = selection.HitDelay
	projectileDefinition.ReleaseDelay = selection.ReleaseDelay
	projectileEffectName := ""
	if projectileDefinition.Name == "SoulRavagerBasic" {
		projectileEffectName = peerSession.soulRavagerBasicProjectileEffect()
	}
	var payment *targetedAreaPayment
	remainingManaPoint := peerSession.deployedManaPoint()
	if isActiveRequest {
		manaCost, manaErr := game.ResolveAbilityManaCost(
			projectileDefinition.ManaCost, creature.DamageProfile.PrimaryAttribute,
			projectileDefinition.ManaCoefficient,
			peerSession.isOverdriveActiveAt(abilityStartTime),
		)
		if manaErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignElectronManaProjection: %w", manaErr)
		}
		if remainingManaPoint < manaCost {
			r.registry.mutex.Unlock()
			return request.reject("power unavailable")
		}
		if isAttackPaymentDeferred(projectileDefinition.Name, peerSession.binding.Mode) {
			projectileDefinition.GlobalCooldown.IsManual = true
			payment = newTargetedAreaPayment(projectileDefinition, activeAbilityID, cooldownKey,
				manaCost, abilityStartTime, packet.SourceTime)
		}
		remainingManaPoint -= manaCost
	}
	projectileDefinition.Speed, err = zoneability.ProjectProjectileSpeed(
		creature, projectileDefinition,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignProjectileSpeed: %w", err)
	}
	targets := r.registry.abilityTargetsLocked(r, peerSession, definition, packet.SourceTime)
	enemy, isEnemyFound := targets.NPC(targetObjectID)
	targetPosition := command.Ability.TargetPosition
	if !isReportedZonePosition(targetPosition) {
		targetPosition = command.Ability.CursorPosition
	}
	reportedTargetPosition := targetPosition
	isClientTargetReported := isReportedZonePosition(reportedTargetPosition)
	if isEnemyFound && !isClientTargetReported {
		targetPosition = raknet.Vector3{
			X: enemy.Plan.Position.X, Y: enemy.Plan.Position.Y, Z: enemy.Plan.Position.Z,
		}
	}
	if !isEnemyFound && (!isReportedZonePosition(targetPosition) ||
		!isFiniteZonePosition(targetPosition)) {
		r.registry.mutex.Unlock()
		return request.reject("cursor position unavailable")
	}
	actorPosition := peerSession.playerPosition
	actorFootprint := peerSession.deployedCampaignActorFootprintRadius()
	actorPosition.Z += r.heroProjectileHeight(creature.Noun, actorFootprint)
	if !isEnemyFound {
		targetPosition.Z = actorPosition.Z
	}
	projectileGeometry := zonenpc.ProjectileGeometry{}
	isTargetGeometryFallback := false
	if isEnemyFound {
		projectileGeometry, isTargetGeometryFallback, err =
			abilityTargetProjectileGeometryLocked(r, peerSession, enemy)
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignProjectileGeometry: %w", err)
		}
		projectileGeometry.ProjectileVolume = r.program.ProjectileDefinition(projectileDefinition.ProjectileNoun, 0).CreatureVolumeFor(false)
		// The command's target point is an observation. Aim from the same
		// authoritative geometry that collision will query during flight.
		targetPosition = raknet.Vector3(campaignProjectileAimPosition(
			enemy.Plan.Position, enemy.Plan.NPCProfile.FootprintRadius,
			projectileGeometry,
		))
	}
	projectileOffsets := selection.ProjectileOffsets
	if len(projectileOffsets) == 0 {
		projectileOffsets = []sim.Position{{}}
	}
	projectileAngles := selection.ProjectileAngles
	if len(projectileAngles) != len(projectileOffsets) {
		projectileAngles = make([]float32, len(projectileOffsets))
	}
	firstProjectileObjectID, err := r.registry.reserveAbilityObjectIDsLocked(&peerSession,
		uint32(len(projectileOffsets)), 1000,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignProjectileObjectID: %w", err)
	}
	facing := geometryraknet.Direction(actorPosition, targetPosition)
	runTargetObjectID := targetObjectID
	targetHitPoint := float32(0)
	if runTargetObjectID == 0 {
		runTargetObjectID = command.Common.ObjectID
	} else {
		targetHitPoint = enemy.HitPoint
	}
	projectileObjectIDs := make([]uint32, 0, len(projectileOffsets))
	projectileRuns := make([]*abilityraknet.ProjectileRun, 0, len(projectileOffsets))
	projectileSchedules := make([]campaignProjectileSchedule, 0, len(projectileOffsets))
	immediatePackets := make([][]byte, 0, len(projectileOffsets)*2)
	nounProjectile := r.program.ProjectileDefinition(projectileDefinition.ProjectileNoun, 0)
	mesh := r.registry.abilityNavigationLocked(peerSession)
	for projectileIndex, projectileOffset := range projectileOffsets {
		projectileObjectID := firstProjectileObjectID + uint32(projectileIndex)
		projectileSource := campaignHeroProjectileSource(
			actorPosition, facing, projectileOffset,
		)
		projectileTarget, projectileFacing := campaignProjectileSpreadTarget(
			actorPosition, projectileSource, targetPosition, projectileAngles[projectileIndex],
		)
		launchPosition := campaignProjectileLaunchPosition(
			game.Vec3(projectileSource), game.Vec3(projectileTarget), actorFootprint,
		)
		travelDistance := projectileDefinition.Distance
		direction := sim.Position(geometryraknet.Direction(raknet.Vector3(launchPosition), projectileTarget))
		var expectedGeometryCollision *sim.Position
		if mesh != nil && !projectileDefinition.IsHoming {
			expectedGeometryCollision, err = predictProjectileObstacle(mesh,
				sim.Position(launchPosition), direction, travelDistance, nounProjectile.OtherVolume)
			if err != nil {
				stopProjectileRuns(projectileRuns)
				r.registry.mutex.Unlock()
				return nil, fmt.Errorf("projectileGeometryPrediction[%d]: %w", projectileIndex, err)
			}
		}
		var wave *campaignProjectileWave
		volume := nounProjectile.CreatureVolumeFor(false)
		if projectileDefinition.ProjectileWave != nil {
			if volume.Kind == sim.ProjectileVolumeLegacyBox {
				physics, isPhysicsFound := r.program.NounPhysics[projectileDefinition.ProjectileNoun]
				if !isPhysicsFound || physics.ProjectileQueryHalfExtent.X <= 0 ||
					physics.ProjectileQueryHalfExtent.Y <= 0 || physics.ProjectileQueryHalfExtent.Z <= 0 {
					stopProjectileRuns(projectileRuns)
					r.registry.mutex.Unlock()
					return nil, errors.New("wave projectile query unavailable")
				}
				volume.Kind = sim.ProjectileVolumeBox
			}
			wave = &campaignProjectileWave{volume: volume, attemptedTargets: make(map[uint32]struct{})}
		}
		flight, err := sim.NewProjectileFlight(sim.ProjectileFlightInput{
			Position:        sim.Position(launchPosition),
			Direction:       direction,
			Volume:          volume,
			Speed:           projectileDefinition.Speed,
			Acceleration:    projectileDefinition.Acceleration,
			MaximumDistance: travelDistance,
		})
		if err != nil {
			stopProjectileRuns(projectileRuns)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("projectileFlight[%d]: %w", projectileIndex, err)
		}
		collisionDelay, travelErr := zoneability.ProjectileTravelDuration(
			travelDistance, projectileDefinition.Speed,
			projectileDefinition.Acceleration,
		)
		if travelErr != nil {
			stopProjectileRuns(projectileRuns)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignProjectileTravel[%d]: %w", projectileIndex, travelErr)
		}
		collisionDelay = max(collisionDelay, abilityraknet.ProjectileCollisionTick)
		if flight != nil {
			collisionDelay = max(flight.Duration(), abilityraknet.ProjectileCollisionTick)
		}
		impactDeadline := projectileDefinition.HitDelay + collisionDelay
		projectilePlan := plan
		if flight == nil && projectileDefinition.DamagePerSpeedUnit > 0 {
			impactSpeed, speedErr := zoneability.ProjectileSpeedAfter(
				projectileDefinition.Speed, projectileDefinition.Acceleration,
				collisionDelay,
			)
			if speedErr != nil {
				stopProjectileRuns(projectileRuns)
				r.registry.mutex.Unlock()
				return nil, fmt.Errorf("campaignProjectileImpactSpeed[%d]: %w", projectileIndex, speedErr)
			}
			bonusDamage := impactSpeed * projectileDefinition.DamagePerSpeedUnit
			projectilePlan.Damage, err = zoneability.ProjectDamage(
				creature, projectileDefinition,
				projectileDefinition.MinimumDamage+bonusDamage,
				projectileDefinition.MaximumDamage+bonusDamage,
			)
			if err != nil {
				stopProjectileRuns(projectileRuns)
				r.registry.mutex.Unlock()
				return nil, fmt.Errorf("projectileSpeedDamage[%d]: %w", projectileIndex, err)
			}
		}
		projectileRun, launchPackets, runErr := abilityraknet.NewProjectileRun(
			abilityraknet.ProjectileInput{
				StartedAt: abilityStartTime,
				Ability:   projectileDefinition, ActorObjectID: command.Common.ObjectID,
				TargetObjectID: runTargetObjectID, ProjectileObjectID: projectileObjectID,
				ActorPosition: toSimPosition(projectileSource),
				TargetPosition: sim.Position{
					X: projectileTarget.X, Y: projectileTarget.Y, Z: projectileTarget.Z,
				},
				ActorFacing: sim.Position{
					X: projectileFacing.X, Y: projectileFacing.Y, Z: projectileFacing.Z,
				},
				ImpactPosition: sim.Position{
					X: projectileTarget.X, Y: projectileTarget.Y, Z: projectileTarget.Z,
				},
				FootprintRadius: actorFootprint,
				CollisionDelay:  collisionDelay, IsDirectHit: isEnemyFound,
				IsHoming:                    isHomingTargetRevalidated || isEnemyFound && projectileDefinition.IsHoming,
				IsHomingTargetDeferred:      isHomingTargetRevalidated,
				ExpectedGeometryCollision:   expectedGeometryCollision,
				HomingDelay:                 projectileDefinition.HomingDelay,
				IsCollisionExternallyDriven: true, Damage: projectilePlan.Damage.Maximum,
				IsCollisionSampled: flight != nil,
				IsPiercing:         projectileDefinition.IsPiercing,
				TargetHitPoint:     targetHitPoint, ActorTeam: abilityActorTeam(peerSession), SourceTime: packet.SourceTime,
				ActionSyncStamp:        command.Common.Unknown[0],
				IsActivationSuppressed: projectileIndex > 0,
				IsCooldownSuppressed:   projectileIndex > 0 || payment != nil,
				IsReleaseSuppressed:    projectileIndex > 0,
				ProjectileEffectName:   projectileEffectName,
			},
		)
		if runErr != nil {
			stopProjectileRuns(projectileRuns)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("projectileRun[%d]: %w", projectileIndex, runErr)
		}
		projectileRun.AddDeadline(impactDeadline)
		if flight != nil {
			// One shared schedule retains cast release even after an early hit.
			for deadline := projectileDefinition.HitDelay + abilityraknet.ProjectileCollisionTick; deadline < impactDeadline; deadline += abilityraknet.ProjectileCollisionTick {
				projectileRun.AddDeadline(deadline)
			}
		}
		projectileObjectIDs = append(projectileObjectIDs, projectileObjectID)
		projectileRuns = append(projectileRuns, projectileRun)
		immediatePackets = append(immediatePackets, launchPackets...)
		projectileSchedules = append(projectileSchedules, campaignProjectileSchedule{
			payment: payment, creatureIndex: peerSession.deployedCreatureIndex,
			runtime: r, packet: packet, sessionKey: sessionKey,
			generation: peerSession.generation, sourceObjectID: command.Common.ObjectID,
			targetObjectID: targetObjectID, projectileObjectID: projectileObjectID,
			impactDeadline: impactDeadline, maximumRange: maximumRange,
			sourcePosition: game.Vec3(projectileSource), targetPosition: projectileTarget,
			travelDistance: travelDistance, actorFootprint: actorFootprint,
			geometry: projectileGeometry, facing: projectileFacing,
			creature: creature, definition: definition,
			projectile: projectileDefinition, plan: projectilePlan,
			binding: peerSession.binding, run: projectileRun,
			isElectronSphere: isElectronSphereRequest,
			wave:             wave,
			flight:           flight, startedAt: abilityStartTime,
			retirement: &campaignProjectileRetirement{
				isFlakSampled: flight != nil && wave == nil && peerSession.binding.Mode == game.ModeArena,
				originalZone:  peerSession.zone, arenaGameID: arenaAbilityGameID(peerSession), generation: peerSession.generation, objectID: projectileObjectID, run: projectileRun,
			},
		})
	}
	isMoving := peerSession.playerMotionSnapshot().Movement().IsMoving
	err = peerSession.stopPlayerMovement(abilityStartTime)
	if err != nil {
		stopProjectileRuns(projectileRuns)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignProjectileStop: %w", err)
	}
	movementPackets, marshalErr := marshalZonePlayerAttackPose(
		command.Common.ObjectID, peerSession.playerPosition, facing, targetPosition,
	)
	if marshalErr != nil {
		stopProjectileRuns(projectileRuns)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignProjectileStopMarshal: %w", marshalErr)
	}
	// The attack pose already mirrors native TurnToFace (0x42), including
	// stopping motion. A following Stop (0x20) replaces its facing mode;
	// keep the existing Blitz basic correction scoped to that observed case.
	if !isActiveRequest && definition.Name == "LightningTempest_Basic" && isMoving {
		stopPacket, stopErr := marshalReflectedPlayerStop(command.Common.ObjectID, peerSession.playerPosition)
		if stopErr != nil {
			stopProjectileRuns(projectileRuns)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("lightningTempestBasicStop: %w", stopErr)
		}
		movementPackets = append(movementPackets, stopPacket)
	}
	cooldownEnd := packet.SourceTime
	if payment == nil {
		cooldownEnd += uint64(projectileDefinition.Cooldown / time.Millisecond)
	}
	ackPacket, marshalErr := abilityraknet.Acknowledge(
		abilityraknet.AcknowledgeRequest{
			SyncStamp:    command.Common.Unknown[0],
			ResponseType: raknet.ActionResponseAccepted,
			ObjectID:     plan.AbilityID, AbilityIndex: command.Ability.Index,
			SourceStartMilliseconds: packet.SourceTime,
			SourceCommitMilliseconds: packet.SourceTime +
				uint64(projectileDefinition.ReleaseDelay/time.Millisecond),
			SourceEndMilliseconds: cooldownEnd,
			NextAnimationIndex:    selection.NextAnimationIndex,
		},
	)
	if marshalErr != nil {
		stopProjectileRuns(projectileRuns)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignProjectileAck: %w", marshalErr)
	}
	releaseResponsePacket, marshalErr := abilityraknet.ReleaseResponse(
		command.Common.Unknown[0], plan.AbilityID, command.Ability.Index,
		packet.SourceTime, projectileDefinition.HitDelay,
		projectileDefinition.ReleaseDelay,
	)
	if marshalErr != nil {
		stopProjectileRuns(projectileRuns)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignProjectileReleaseResponse: %w", marshalErr)
	}
	previousManaPoint := peerSession.deployedManaPoint()
	var cooldownPacket, manaPacket []byte
	var cooldownReservation zoneability.CooldownReservation
	if payment == nil {
		var isCooldownReserved bool
		cooldownPacket, marshalErr = abilityraknet.Cooldown(
			abilityraknet.CooldownRequest{
				ObjectID: command.Common.ObjectID, AbilityID: plan.AbilityID,
				Duration: projectileDefinition.Cooldown, StartTime: packet.SourceTime,
			},
		)
		if marshalErr != nil {
			stopProjectileRuns(projectileRuns)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignProjectileCooldown: %w", marshalErr)
		}

		if isActiveRequest {
			manaPacket, marshalErr = abilityraknet.Mana(
				command.Common.ObjectID, remainingManaPoint,
			)
			if marshalErr != nil {
				stopProjectileRuns(projectileRuns)
				r.registry.mutex.Unlock()
				return nil, fmt.Errorf("campaignElectronMana: %w", marshalErr)
			}
		}

		cooldownReservation, isCooldownReserved =
			peerSession.abilityCooldownSession().Reserve(
				cooldownKey, abilityStartTime, projectileDefinition.Cooldown,
			)
		if !isCooldownReserved {
			stopProjectileRuns(projectileRuns)
			r.registry.mutex.Unlock()
			return request.reject("cooldown unavailable")
		}
	}
	releaseReservation, isReleaseReserved :=
		peerSession.abilityReleaseSession().Reserve(
			abilityStartTime, projectileDefinition.ReleaseDelay,
		)
	if !isReleaseReserved {
		peerSession.abilityCooldownSession().Rollback(cooldownReservation)
		stopProjectileRuns(projectileRuns)
		r.registry.mutex.Unlock()
		return request.reject("release unavailable")
	}
	heldGeneration := peerSession.basicSequenceSession().HeldGeneration()
	generation := peerSession.generation
	binding := peerSession.binding
	if peerSession.sageAttacks == nil {
		peerSession.sageAttacks = make(map[uint32]*abilityraknet.ProjectileRun)
	}
	peerSession.basicProjectileRegistry = r.registry
	for index, projectileObjectID := range projectileObjectIDs {
		peerSession.sageAttacks[projectileObjectID] = projectileRuns[index]
	}
	peerSession.retainAttackPose(
		facing, targetPosition, targetObjectID,
		abilityStartTime.Add(projectileDefinition.ReleaseDelay),
	)
	if isActiveRequest && payment == nil {
		err = peerSession.setDeployedManaPoints(remainingManaPoint)
	}
	if err != nil {
		peerSession.abilityCooldownSession().Rollback(cooldownReservation)
		peerSession.abilityReleaseSession().Rollback(releaseReservation)
		stopProjectileRuns(projectileRuns)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignElectronManaCommit: %w", err)
	}
	firstSecondaryDeadline := time.Duration(0)
	if isElectronSphereRequest {
		random, randomErr := r.registry.abilityRandomLocked(peerSession)
		if randomErr != nil {
			peerSession.abilityCooldownSession().Rollback(cooldownReservation)
			peerSession.abilityReleaseSession().Rollback(releaseReservation)
			manaErr := peerSession.setDeployedManaPoints(previousManaPoint)
			stopProjectileRuns(projectileRuns)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("electronRandom: %w", errors.Join(randomErr, manaErr))
		}
		firstDelay, secondaryErr :=
			zoneability.ElectronSphereSecondaryDelay(
				random,
				projectileDefinition.LightningSecondary,
			)
		if secondaryErr != nil {
			peerSession.abilityCooldownSession().Rollback(cooldownReservation)
			peerSession.abilityReleaseSession().Rollback(releaseReservation)
			_ = peerSession.setDeployedManaPoints(previousManaPoint)
			stopProjectileRuns(projectileRuns)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf(
				"campaignElectronSecondaryFirstDelay: %w", secondaryErr,
			)
		}
		firstSecondaryDeadline = projectileDefinition.HitDelay + firstDelay
	}
	repeatDelay := max(projectileDefinition.Cooldown, projectileDefinition.ReleaseDelay)
	if !isActiveRequest {
		repeatDelay = peerSession.basicSequenceSession().CooldownEnd().Sub(abilityStartTime)
	}
	r.registry.sessions[sessionKey] = peerSession
	sequenceRollback.isArmed = false
	r.registry.mutex.Unlock()

	producers := make([]raknet.ScheduledPacketProducer, 0, len(projectileRuns)*3)
	for _, projectileSchedule := range projectileSchedules {
		for _, deadline := range projectileSchedule.run.Deadlines() {
			producers = append(
				producers, projectileSchedule.producer(deadline),
			)
		}
	}
	releaseStep := campaignProjectileReleaseStep{
		releaseReservation: releaseReservation,
		isAnimationOneShot: selection.AnimationName == "lightspeedtempest_basic_b" ||
			selection.AnimationName == "lightspeedtempest_basic_c",
		registry: r.registry, sessionKey: sessionKey,
		generation: generation, sourceObjectID: command.Common.ObjectID,
		timestamp: packet.SourceTime +
			uint64(projectileDefinition.ReleaseDelay/time.Millisecond),
		packet: releaseResponsePacket,
	}
	producers = append(producers, raknet.ScheduledPacketProducer{
		Delay:   projectileDefinition.ReleaseDelay,
		Produce: releaseStep.produce,
	})
	if isElectronSphereRequest {
		projectileSchedule := projectileSchedules[0]
		secondarySchedule := campaignElectronSecondarySchedule{
			runtime: r, packet: packet, sessionKey: sessionKey,
			generation: generation, sourceObjectID: command.Common.ObjectID,
			projectileObjectID: projectileSchedule.projectileObjectID,
			impactDeadline:     projectileSchedule.impactDeadline,
			travelDistance:     projectileSchedule.travelDistance,
			startPosition:      raknet.Vector3(projectileSchedule.sourcePosition), facing: facing,
			creature: creature, definition: projectileDefinition,
			binding: binding, run: projectileSchedule.run,
		}
		if firstSecondaryDeadline < projectileSchedule.impactDeadline {
			producers = append(
				producers,
				secondarySchedule.producer(firstSecondaryDeadline),
			)
		}
	}
	repeatPayload := append([]byte(nil), packet.Payload...)
	repeatPacket := packet
	repeatPacket.Payload = repeatPayload
	repeatPacket.SourceTime += uint64(repeatDelay / time.Millisecond)
	repeatStep := campaignHeldRepeatStep{
		runtime: r, sessionKey: sessionKey, generation: generation,
		heldGeneration: heldGeneration, packet: repeatPacket,
		command: command,
	}
	if isBasicHeldInput {
		producers = append(producers, raknet.ScheduledPacketProducer{
			Delay: repeatDelay, Produce: repeatStep.produce,
		})
	}
	sortScheduledPacketProducersByDelay(producers)
	producers = r.registry.producerGuard.scheduledProducers(sessionKey, producers)
	scheduleFailure := campaignProjectileScheduleFailure{
		isPaymentDeferred: payment != nil,
		runtime:           r, sessionKey: sessionKey, generation: generation,
		projectileObjectIDs:        projectileObjectIDs,
		previousProjectileObjectID: previousProjectileObjectID,
		creatureIndex:              peerSession.deployedCreatureIndex,
		previousManaPoint:          previousManaPoint, runs: projectileRuns,
		previousSequence:    previousBasicSequence,
		sequenceRevision:    basicSequenceRevision,
		cooldownReservation: cooldownReservation,
		releaseReservation:  releaseReservation,
	}
	for _, projectileSchedule := range projectileSchedules {
		scheduleFailure.retirements = append(scheduleFailure.retirements, projectileSchedule.retirement)
	}
	var cancel raknet.CancelSchedule
	if packet.ScheduleGroupResult != nil {
		cancel, err = packet.ScheduleGroupResult(
			producers, scheduleFailure.handle,
		)
	} else {
		cancel, err = packet.ScheduleGroup(producers)
	}
	if err != nil {
		scheduleFailure.handle(err)
		scheduleFailure.rollbackAdmission()
		return nil, fmt.Errorf("campaignProjectileSchedule: %w", err)
	}
	r.registry.mutex.Lock()
	current, isCurrentFound := r.registry.sessions[sessionKey]
	isCurrent := isCurrentFound && current.generation == generation && current.zone == peerSession.zone
	for _, projectileSchedule := range projectileSchedules {
		if projectileSchedule.retirement.isRetired || projectileSchedule.retirement.isRetirementPending || current.sageAttacks[projectileSchedule.projectileObjectID] != projectileSchedule.run {
			isCurrent = false
		}
	}
	if isCurrent {
		r.registry.queueCampaignProjectilePublicationLocked(projectileSchedules[0].retirement, sessionKey, immediatePackets)
		for _, projectileSchedule := range projectileSchedules {
			projectileSchedule.retirement.recordPublication(immediatePackets)
			r.registry.admitCampaignProjectilePublicationLocked(projectileSchedule.retirement, sessionKey)
			projectileSchedule.run.SetCancel(cancel)
		}
	}
	r.registry.mutex.Unlock()
	if !isCurrent {
		if cancel != nil {
			cancel()
		}
		scheduleFailure.handle(errors.New("projectile admission no longer current"))
		scheduleFailure.rollbackAdmission()
		return nil, nil
	}
	for _, projectileSchedule := range projectileSchedules {
		r.logger.Printf(
			"RakNet projectile trajectory launched kind=hero-basic projectile=%d source=%d target=%d target_noun=%q target_geometry_fallback=%t ability=%q origin=(%.3f,%.3f,%.3f) aim=(%.3f,%.3f,%.3f) client_target=(%.3f,%.3f,%.3f) client_target_reported=%t client_drift=%.3f travel=%.3f delay_ms=%d facing=(%.3f,%.3f,%.3f)",
			projectileSchedule.projectileObjectID, command.Common.ObjectID,
			targetObjectID, enemy.Plan.NounName, isTargetGeometryFallback,
			projectileDefinition.Name, projectileSchedule.sourcePosition.X,
			projectileSchedule.sourcePosition.Y, projectileSchedule.sourcePosition.Z,
			targetPosition.X, targetPosition.Y, targetPosition.Z,
			reportedTargetPosition.X, reportedTargetPosition.Y,
			reportedTargetPosition.Z, isClientTargetReported,
			zonegeometry.Distance(
				game.Vec3(reportedTargetPosition), game.Vec3(targetPosition),
			), projectileSchedule.travelDistance,
			(projectileSchedule.impactDeadline - projectileDefinition.HitDelay).Milliseconds(),
			facing.X, facing.Y, facing.Z,
		)
	}
	var startPackets [][]byte
	if payment == nil {
		startPackets = append(startPackets, cooldownPacket)
	}
	if len(manaPacket) != 0 {
		startPackets = append(startPackets, manaPacket)
	}
	responsePackets := append([][]byte{ackPacket}, movementPackets...)
	responsePackets = append(responsePackets, startPackets...)
	return directAggro.publish(responsePackets)
}
