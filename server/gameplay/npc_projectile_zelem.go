package gameplay

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	geometryraknet "github.com/darkspinnet/darkspin/server/zone/geometry/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

func (r campaignNPCActionRuntime) produceZelemShot(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, error) {
	return r.produceZelemShotWithVolley(
		packet, sessionKey, generation, objectID, timestamp,
		campaignNPCProjectileVolley{},
	)
}

func (r campaignNPCActionRuntime) produceZelemShotWithProfile(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64, profile zonenpc.ActionProfile,
) ([][]byte, error) {
	return r.produceZelemShotWithVolley(
		packet, sessionKey, generation, objectID, timestamp,
		campaignNPCProjectileVolley{plan: zonenpc.AttackPlan{Profile: profile}},
	)
}

func (r campaignNPCActionRuntime) scheduleZelemVolleyBoundary(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64, volley campaignNPCProjectileVolley,
	profile zonenpc.ActionProfile,
) error {
	elapsed := time.Duration(timestamp-volley.startTimestamp) * time.Millisecond
	nextDelay := max(
		time.Duration(0),
		max(profile.Cooldown, profile.ReleaseDelay)-elapsed,
	)
	if profile.AbilityName == "SawBladeShot" || profile.AbilityName == "ThornDart" {
		nextDelay = max(time.Duration(0), profile.ReleaseDelay-elapsed)
	}
	schedule := campaignNPCProjectileSchedule{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, sourceObjectID: objectID,
		timestamp: timestamp, nextDelay: nextDelay,
		kind: campaignNPCProjectileZelem, plan: volley.plan,
	}
	cancel, err := scheduleNPCProducers(r.registry, packet, []raknet.ScheduledPacketProducer{{
		Delay: nextDelay, Produce: schedule.next,
	}})
	if err != nil {
		return fmt.Errorf("enemyVolleyBoundarySchedule: %w", err)
	}
	if cancel == nil {
		return errors.New("enemy volley boundary cancellation unavailable")
	}
	return nil
}

func (r campaignNPCActionRuntime) produceZelemShotWithVolley(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64, volley campaignNPCProjectileVolley,
) ([][]byte, error) {
	if !volley.isActive {
		launchPackets, isLaunchHandled, launchErr := r.produceArcturusLaunch(packet, sessionKey, generation, objectID, timestamp)
		if launchErr != nil {
			return nil, fmt.Errorf("enemyShotArcturus: %w", launchErr)
		}
		if isLaunchHandled {
			return launchPackets, nil
		}
	}
	r.registry.mutex.RLock()
	peekSession, isPeekFound := r.registry.sessions[sessionKey]
	prioritySource := zonenpc.Snapshot{}
	isPriorityCandidate := false
	isTurtleActive := false
	isLob := false
	isHomerMelee := false
	isNashiraMelee := false
	isPullerMelee := false
	if isPeekFound && peekSession.generation == generation &&
		peekSession.zone != nil && peekSession.zone.NPCs() != nil {
		peekNPC, isPeekNPCFound := peekSession.zone.NPCs().NPC(objectID)
		if !volley.isActive && isPeekNPCFound && !peekNPC.IsIntroductionPending() &&
			peekSession.isCampaignNPCActionActiveAt(generation, objectID, r.now()) {
			prioritySource = peekNPC
			isPriorityCandidate = true
		}
		isTurtleActive = isPeekNPCFound && peekNPC.IsTurtleActive
		peekProfile, isPeekProfileFound := zonenpc.ActionProfileForPlan(peekNPC.Plan)
		peekTarget, isPeekTargetFound := peekSession.campaignNPCAttackTarget(
			generation, objectID, peekNPC.TargetObjectID,
		)
		if isPeekNPCFound && isPeekTargetFound && peekProfile.AbilityName == "Puller" &&
			volley.plan.Profile.AbilityName != "Puller" {
			// VerdanthSpecialThree.Phase gives Puller first choice at every range it can cast.
			isPullerMelee = peekSession.campaignNPCPullReadiness[objectID] > timestamp ||
				peekSession.zone.NPCs().SilenceRemaining(objectID, r.now()) > 0
		}
		isHomerMelee = isPeekNPCFound && isPeekTargetFound && isPeekProfileFound &&
			peekProfile.AbilityName == "NocturnaSpecialHomer" && peekNPC.IsScenarioAIEnabled() &&
			!peekNPC.IsNocturnaHomerReady(r.now())
		_, isNashiraFamily := zonenpc.NashiraSwipeProfile(peekNPC.Plan.NounName)
		if isPeekNPCFound && isPeekTargetFound && isNashiraFamily {
			selectedProfile, isSelectedFound := campaignNPCActionProfile(
				peekNPC.Plan, peekTarget.Position, peekTarget.ActorFootprintRadius,
			)
			isNashiraMelee = isSelectedFound &&
				selectedProfile.AbilityName == "ShadowBossSwipe"
		}
		isLob = isPeekNPCFound && isPeekProfileFound &&
			zonenpc.IsTossActionProfile(peekProfile) && !isNashiraMelee
	}
	r.registry.mutex.RUnlock()
	if isPriorityCandidate {
		priorityPackets, isPriorityHandled, priorityErr := r.producePriorityNPCAbility(
			packet, sessionKey, generation, prioritySource, timestamp,
		)
		if priorityErr != nil {
			return nil, fmt.Errorf("enemyShotPriority: %w", priorityErr)
		}
		if isPriorityHandled {
			return priorityPackets, nil
		}
	}
	if isPullerMelee {
		return r.produceEnemyMeleeWithPull(packet, sessionKey, generation, objectID, timestamp, false)
	}
	if isTurtleActive {
		return nil, nil
	}
	if isHomerMelee || isNashiraMelee {
		return r.produceEnemyMelee(
			packet, sessionKey, generation, objectID, timestamp,
		)
	}
	if isLob {
		return r.produceEnemyLob(
			packet, sessionKey, generation, objectID, timestamp,
		)
	}
	r.registry.mutex.RLock()
	buffSession, isBuffSessionFound := r.registry.sessions[sessionKey]
	buffSource, isBuffSourceFound := zonenpc.Snapshot{}, false
	if isBuffSessionFound && buffSession.generation == generation &&
		buffSession.zone != nil && buffSession.zone.NPCs() != nil {
		buffSource, isBuffSourceFound = buffSession.zone.NPCs().NPC(objectID)
	}
	r.registry.mutex.RUnlock()
	if isBuffSourceFound && !volley.isActive {
		clonePackets, isCloneSelected, cloneErr := r.produceScaldronBasicDopplerClone(
			packet, sessionKey, generation, buffSource, timestamp,
		)
		if cloneErr != nil {
			return nil, fmt.Errorf("enemyDopplerClone: %w", cloneErr)
		}
		if isCloneSelected {
			return clonePackets, nil
		}
		buffPackets, isBuffSelected, buffErr := r.produceZelemSpecialThreeEnergyBuff(
			packet, sessionKey, generation, buffSource, timestamp,
		)
		if buffErr != nil {
			return nil, fmt.Errorf("enemyEnergyBuff: %w", buffErr)
		}
		if isBuffSelected {
			return buffPackets, nil
		}
	}
	if !volley.isActive {
		sinkholePackets, isSinkholeSelected, sinkholeErr :=
			r.produceScaldronBasicSinkhole(
				packet, sessionKey, generation, objectID, timestamp,
			)
		if sinkholeErr != nil {
			return nil, fmt.Errorf("enemySinkhole: %w", sinkholeErr)
		}
		if isSinkholeSelected {
			return sinkholePackets, nil
		}
	}
	// This continuation can run after a stun or a chase, before an attack
	// plan exists. Bind it to the admitted action now; a zero generation is
	// deliberately rejected by resumeZelem and would strand the enemy.
	actionGeneration := buffSource.ActionGeneration
	if volley.isActive {
		actionGeneration = volley.plan.ActionGeneration
	}
	resume := campaignNPCProjectileSchedule{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, sourceObjectID: objectID, timestamp: timestamp,
		kind: campaignNPCProjectileZelem,
		plan: zonenpc.AttackPlan{ActionGeneration: actionGeneration},
		// A stun or pursuit resumes this selected shot, not the source's
		// default attack family (Polaris defaults to its non-projectile push).
		volley: volley, isShotPending: true,
	}
	isDeferred, err := r.pursuit.deferAction(
		packet, sessionKey, generation, objectID, timestamp,
		resume.resume,
	)
	if err != nil {
		return nil, fmt.Errorf("enemyZelemShotStun: %w", err)
	}
	if isDeferred {
		return nil, nil
	}
	r.registry.mutex.RLock()
	healSession, isHealSessionFound := r.registry.sessions[sessionKey]
	source, isSourceFound := zonenpc.Snapshot{}, false
	if isHealSessionFound && healSession.generation == generation &&
		healSession.zone != nil && healSession.zone.NPCs() != nil {
		source, isSourceFound = healSession.zone.NPCs().NPC(objectID)
	}
	r.registry.mutex.RUnlock()
	if isSourceFound && !volley.isActive {
		fleePackets, isFleeSelected, fleeErr := r.produceRayKillerFlee(
			packet, sessionKey, generation, objectID, timestamp,
		)
		if fleeErr != nil {
			return nil, fmt.Errorf("enemyRayKillerFlee: %w", fleeErr)
		}
		if isFleeSelected {
			return fleePackets, nil
		}
		healPackets, isHealSelected, healErr :=
			r.produceVerdanthBasicHealerRootedHeal(
				packet, sessionKey, generation, source, timestamp,
			)
		if healErr != nil {
			return nil, fmt.Errorf("enemyRootedHeal: %w", healErr)
		}
		if isHealSelected {
			return healPackets, nil
		}
	}
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound &&
		peerSession.isCampaignNPCSourceActive(generation, objectID)
	if isCurrent && volley.isActive {
		isCurrent = peerSession.isCampaignNPCSourceGenerationActive(
			generation, objectID, volley.plan.ActionGeneration,
		)
	}
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	enemy, isEnemyFound := peerSession.zone.NPCs().NPC(objectID)
	if !isEnemyFound || enemy.IsDefeated {
		r.registry.mutex.Unlock()
		if volley.isActive {
			r.releaseActionGeneration(
				sessionKey, generation, objectID,
				volley.plan.ActionGeneration,
			)
		} else {
			r.releaseAction(sessionKey, generation, objectID)
		}
		return nil, nil
	}
	targetObjectID := enemy.TargetObjectID
	isNomadDrone := !volley.isActive && isAutonomousNomadDrone(enemy)
	droneSelection := campaignNPCFirstActionStep{
		runtime: r, packet: packet, sessionKey: sessionKey, generation: generation,
		objectID: objectID, actionGeneration: enemy.ActionGeneration, timestamp: timestamp,
	}
	if isNomadDrone {
		target, isOwnerValid, targetErr := r.selectNomadDroneTargetLocked(&peerSession, enemy)
		if targetErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("enemyDroneTarget: %w", targetErr)
		}
		if !isOwnerValid {
			r.registry.mutex.Unlock()
			r.releaseActionGeneration(sessionKey, generation, objectID, enemy.ActionGeneration)
			return nil, nil
		}
		if target.ObjectID == 0 {
			r.registry.mutex.Unlock()
			return droneSelection.waitForNomadDroneTarget()
		}
		targetObjectID = target.ObjectID
		enemy.TargetObjectID = targetObjectID
	}
	if volley.isActive && len(volley.targets) > volley.shotIndex {
		targetObjectID = volley.targets[volley.shotIndex].ObjectID
	}
	peerSession, err = r.pursuit.advanceTargetPoseLocked(
		peerSession, targetObjectID,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("enemyZelemTargetPose: %w", err)
	}
	target, isTargetFound := peerSession.campaignNPCAttackTarget(
		generation, objectID, targetObjectID,
	)
	if !isTargetFound {
		r.registry.mutex.Unlock()
		if isNomadDrone {
			return droneSelection.waitForNomadDroneTarget()
		}
		if volley.isActive {
			err = r.scheduleZelemVolleyBoundary(
				packet, sessionKey, generation, objectID, timestamp,
				volley, volley.plan.Profile,
			)
			if err != nil {
				r.releaseActionGeneration(
					sessionKey, generation, objectID,
					volley.plan.ActionGeneration,
				)
				return nil, fmt.Errorf("enemyZelemMissingTarget: %w", err)
			}
			return nil, nil
		}
		r.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	profile, isProfileFound := zonenpc.ActionProfileForPlan(enemy.Plan)
	if isProfileFound && profile.AbilityName == "CitadelSpecialTwo_HomingStun" {
		selectedProfile, isSelectedFound := campaignNPCActionProfile(enemy.Plan, target.Position, target.ActorFootprintRadius)
		if isSelectedFound && (selectedProfile.AbilityName == "CitadelSpecialTwo_Melee" || !enemy.IsCitadelHomingStunReady(r.now())) {
			r.registry.sessions[sessionKey] = peerSession
			r.registry.mutex.Unlock()
			return r.produceEnemyMelee(packet, sessionKey, generation, objectID, timestamp)
		}
	}
	if profile.AbilityName == "ZelemBasicHybridProjectile" && volley.plan.Profile.AbilityName == "" {
		profile, isProfileFound = campaignNPCActionProfile(enemy.Plan, target.Position, target.ActorFootprintRadius)
		at := r.now()
		remaining := enemy.CannonatorShotReadyAt().Sub(at)
		if isProfileFound && (profile.AbilityName == "ZelemBasicHybridMelee" || isCannonatorMeleeFallback(enemy, target, at)) {
			var idlePackets [][]byte
			if remaining > 0 && !at.Before(enemy.CannonatorMeleeReadyAt()) {
				var isWindowSet bool
				var idleErr error
				idlePackets, isWindowSet, idleErr = prepareNPCIdleWindow(peerSession.zone.NPCs(), enemy, at, 0, 0)
				if idleErr != nil {
					r.registry.mutex.Unlock()
					return nil, fmt.Errorf("cannonatorIdleRetire: %w", idleErr)
				}
				if !isWindowSet {
					r.registry.mutex.Unlock()
					return nil, nil
				}
			}
			r.registry.sessions[sessionKey] = peerSession
			r.registry.mutex.Unlock()
			meleePackets, meleeErr := r.produceEnemyMelee(packet, sessionKey, generation, objectID, timestamp)
			if meleeErr != nil {
				return idlePackets, fmt.Errorf("cannonatorMelee: %w", meleeErr)
			}
			return append(idlePackets, meleePackets...), nil
		}
		if remaining > 0 {
			r.registry.sessions[sessionKey] = peerSession
			r.registry.mutex.Unlock()
			resume.plan.ActionGeneration = enemy.ActionGeneration
			err = resume.retryCannonatorPhase(remaining)
			if err != nil {
				return nil, fmt.Errorf("cannonatorShotWait: %w", err)
			}
			return nil, nil
		}
	}
	if zonenpc.ArcturusRank(enemy.Plan.NounName) != 0 && !volley.isActive {
		profile, isProfileFound = campaignNPCActionProfile(enemy.Plan, target.Position, target.ActorFootprintRadius)
		if isProfileFound && (profile.Family == zonenpc.ActionCone || r.now().Before(enemy.ArcturusSawReadyAt)) {
			r.registry.mutex.Unlock()
			return r.produceEnemyCone(packet, sessionKey, generation, objectID, timestamp)
		}
	}
	if volley.plan.Profile.AbilityName != "" {
		profile = volley.plan.Profile
		isProfileFound = true
	}
	if profile.Family == zonenpc.ActionZelemRanged &&
		profile.TeleportNormalDistance > 0 {
		profile = zonenpc.ApplyAffixTiming(zonenpc.ZelemRangedShotProfile(), enemy.Plan)
	}
	isBarracudaShot := profile.AbilityName == "ZelemBasicRanged" &&
		campaignDifficultyNounFamily(enemy.Plan.NounName) == "zelembasicranged"
	_, isHomerFamily := zonenpc.NocturnaSpecialHomerMeleeProfile(enemy.Plan.NounName)
	if isHomerFamily {
		profile = scaleNocturnaSpecialHomerCooldown(
			profile, uint32(len(peerSession.zone.Snapshot().Members)),
		)
	}
	if !isProfileFound {
		r.registry.mutex.Unlock()
		return nil, errors.New("enemy projectile profile unavailable")
	}
	if profile.AbilityName == "ThornDart" && !volley.isActive {
		remaining := enemy.ThornDartReadyAt().Sub(r.now())
		if remaining > 0 {
			r.registry.mutex.Unlock()
			resume.plan.ActionGeneration = enemy.ActionGeneration
			err = resume.waitThornDart(remaining)
			if err != nil {
				return nil, fmt.Errorf("enemyThornDartRetry: %w", err)
			}
			return nil, nil
		}
	}
	if profile.AbilityName == "ZelemSpecialThree" {
		at := r.now()
		shotReadyAt := enemy.RayKillerShotReadyAt()
		if at.Before(shotReadyAt) {
			retryAt := shotReadyAt
			if buffReadyAt := enemy.RayKillerBuffReadyAt(); at.Before(buffReadyAt) && buffReadyAt.Before(retryAt) {
				retryAt = buffReadyAt
			}
			r.registry.sessions[sessionKey] = peerSession
			r.registry.mutex.Unlock()
			resume.plan.ActionGeneration = enemy.ActionGeneration
			err = resume.waitRayKiller(retryAt.Sub(at))
			if err != nil {
				return nil, fmt.Errorf("enemyRayKillerRetry: %w", err)
			}
			return nil, nil
		}
	}
	if profile.AbilityName == "CitadelSpecificFour_Bolt" && enemy.IsScenarioAIEnabled() {
		isInRange := campaignNPCSurfaceDistance(enemy.Plan, target.Position, target.ActorFootprintRadius) <= blastopodAttackDistance
		isClear, sightErr := isCampaignLaserPathClear(peerSession.zone, enemy.Plan.Position, target.Position,
			enemy.NavigationRadius(), enemy.Navigation)
		if sightErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("blastopodSight: %w", sightErr)
		}
		isReady := enemy.IsBlastopodDeployed && isInRange && isClear &&
			blastopodFacingWithin(enemy, target.Position, min(blastopodStanceAngle(enemy.Plan), 25)) &&
			!r.now().Before(enemy.BlastopodBoltReadyAt)
		if !isReady {
			r.registry.mutex.Unlock()
			step := blastopodPositionStep{selection: campaignNPCFirstActionStep{runtime: r, packet: packet, sessionKey: sessionKey,
				generation: generation, objectID: objectID, actionGeneration: actionGeneration, timestamp: timestamp}}
			packets, positionErr := step.position(peerSession, enemy, target, profile, isInRange, isClear)
			if positionErr != nil {
				r.releaseActionGeneration(sessionKey, generation, objectID, actionGeneration)
				return nil, fmt.Errorf("blastopodPosition: %w", positionErr)
			}
			return packets, nil
		}
	}
	if !volley.isActive {
		_, slowAttackScale := peerSession.zone.NPCs().SlowProfile(
			objectID, r.now(),
		)
		profile = applyNPCSlowTiming(profile, slowAttackScale)
	}
	if !volley.isActive && profile.ProjectileTargetRadius > 0 {
		targets := peerSession.zone.LiveNPCTargets()
		sort.Slice(targets, func(a, b int) bool {
			return targets[a].ObjectID < targets[b].ObjectID
		})
		// Keep the admitted target first, then emit one beam per other target.
		if zonegeometry.Distance(enemy.Plan.Position, target.Position) <= profile.ProjectileTargetRadius {
			volley.targets = append(volley.targets, target)
		}
		for _, candidate := range targets {
			if candidate.ObjectID == target.ObjectID || zonegeometry.Distance(enemy.Plan.Position, candidate.Position) > profile.ProjectileTargetRadius {
				continue
			}
			volley.targets = append(volley.targets, candidate)
		}
		if len(volley.targets) == 0 {
			r.registry.mutex.Unlock()
			r.releaseAction(sessionKey, generation, objectID)
			return nil, nil
		}
		target = volley.targets[0]
		profile.ProjectileShotCount = uint32(len(volley.targets))
	}
	isControlProjectile := profile.AbilityName == "Puller"
	isThornNova := profile.AbilityName == "ScaldronBasicThorno_ThornNova"
	ability, abilityErr := campaignNPCProjectileAbility(profile)
	if abilityErr != nil {
		r.registry.mutex.Unlock()
		r.releaseActionGeneration(sessionKey, generation, objectID, actionGeneration)
		return nil, fmt.Errorf("enemyZelemAbility: %w", abilityErr)
	}
	plan := zonenpc.AttackPlan{}
	var planErr error
	if volley.isActive {
		if profile.ProjectileShotCount < 2 ||
			(len(volley.targets) == 0 && volley.plan.TargetObjectID != target.ObjectID) {
			r.registry.mutex.Unlock()
			if volley.plan.Profile.AbilityName == "BurstShot" {
				err = r.scheduleZelemVolleyBoundary(packet, sessionKey, generation, objectID, timestamp, volley, volley.plan.Profile)
				if err != nil {
					r.releaseActionGeneration(sessionKey, generation, objectID, volley.plan.ActionGeneration)
					return nil, fmt.Errorf("enemyBurstTargetChanged: %w", err)
				}
			}
			return nil, nil
		}
		attackRange := profile.Range
		if profile.ProjectileTargetRadius > 0 {
			attackRange = profile.ProjectileTargetRadius
		}
		volleyRange, rangeErr := zoneaction.NPCStopDistance(
			attackRange, enemy.Plan.ActorFootprintRadius(),
			target.ActorFootprintRadius,
		)
		isVolleyTargetInRange := rangeErr == nil &&
			zonegeometry.Distance(enemy.Plan.Position, target.Position) < volleyRange
		if !isVolleyTargetInRange && !isThornNova {
			r.registry.mutex.Unlock()
			r.logger.Printf(
				"RakNet campaign projectile volley stopped object=%d target=%d shot=%d/%d distance=%.3f range=%.3f reason=live target out of range",
				objectID, target.ObjectID, volley.shotIndex+1,
				profile.ProjectileShotCount,
				zonegeometry.Distance(enemy.Plan.Position, target.Position),
				volleyRange,
			)
			err = r.scheduleZelemVolleyBoundary(
				packet, sessionKey, generation, objectID, timestamp,
				volley, profile,
			)
			if err != nil {
				r.releaseActionGeneration(
					sessionKey, generation, objectID,
					volley.plan.ActionGeneration,
				)
				return nil, fmt.Errorf("enemyZelemVolleyRange: %w", err)
			}
			return nil, nil
		}
		plan = volley.plan
		plan.TargetObjectID = target.ObjectID
		plan.SourcePosition = enemy.Plan.Position
		plan.TargetPosition = target.Position
		plan.Profile = profile
	} else {
		if isControlProjectile {
			plan, planErr = zonenpc.PlanControlWithProfile(
				enemy, target.ObjectID, target.Position, profile,
				target.ActorFootprintRadius,
			)
		} else {
			plan, planErr = zonenpc.PlanAttackWithProfile(
				enemy, target.ObjectID, target.Position, profile,
				target.ActorFootprintRadius,
			)
		}
	}
	if planErr != nil {
		if isNomadDrone {
			r.registry.mutex.Unlock()
			return droneSelection.waitForNomadDroneTarget()
		}
		action, actionErr := campaignNPCActionWithProfile(
			enemy.Plan, target.ObjectID, target.Position, profile,
			target.ActorFootprintRadius,
		)
		if actionErr != nil || !action.IsPursuitNeeded {
			r.registry.mutex.Unlock()
			return nil, nil
		}
		if profile.MovementSpeed <= 0 {
			// A stationary attacker must re-enter attack selection when a
			// target returns. Pursuit would wait indefinitely for movement.
			peerSession.zone.NPCs().ReleaseBlockedPursuit(
				objectID, enemy.ActionOwner, actionGeneration, r.now().Add(500*time.Millisecond),
			)
			r.registry.mutex.Unlock()
			return nil, nil
		}
		pursuitPackets, marshalErr := npcraknet.Pursuit(action)
		if marshalErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("enemyHybridPursuitMarshal: %w", marshalErr)
		}
		if profile.AbilityName == "ZelemBasicHybridProjectile" {
			at := r.now()
			if at.Before(enemy.CannonatorMeleeReadyAt()) {
				idlePackets, isWindowSet, idleErr := prepareNPCIdleWindow(peerSession.zone.NPCs(), enemy, at, 0, 0)
				if idleErr != nil {
					r.registry.mutex.Unlock()
					return nil, fmt.Errorf("cannonatorPursuitIdle: %w", idleErr)
				}
				if !isWindowSet {
					r.registry.mutex.Unlock()
					return nil, nil
				}
				pursuitPackets = append(idlePackets, pursuitPackets...)
			}
		}
		r.registry.mutex.Unlock()
		if isBarracudaShot {
			resume.isShotPending = false
		}
		scheduleErr := r.pursuit.schedule(
			packet, sessionKey, generation, objectID, timestamp,
			action.TargetPosition, profile, resume.resume,
		)
		if scheduleErr != nil {
			r.releaseAction(sessionKey, generation, objectID)
			r.logger.Printf(
				"RakNet campaign projectile pursuit not scheduled object=%d: %v",
				objectID, scheduleErr,
			)
		}
		return pursuitPackets, nil
	}
	if peerSession.zone.NPCRandom() == nil {
		r.registry.mutex.Unlock()
		return nil, errors.New("enemy random unavailable")
	}
	result := zonenpc.AttackResult{}
	if !isControlProjectile {
		result, err = zonenpc.CommitAttack(
			peerSession.zone.NPCRandom(), plan,
			enemy.EffectiveCriticalRating(), r.program.Critical,
		)
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("enemyZelemCommit: %w", err)
		}
	}
	geometry, geometryErr := r.program.ProjectileGeometry(0)
	if geometryErr != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("enemyZelemGeometry: %w", geometryErr)
	}
	projectileObjectID, objectIDErr := peerSession.reserveCampaignProjectileIDs(1, 1000)
	if objectIDErr != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("enemyZelemObjectID: %w", objectIDErr)
	}
	isProjectileVolley := profile.ProjectileShotCount > 1 &&
		(profile.ProjectileShotInterval > 0 || profile.IsProjectileParallelVolley ||
			len(profile.ProjectileShotDeadlines) > 0)
	if isProjectileVolley && !volley.isActive {
		volley = campaignNPCProjectileVolley{
			isActive: true, startTimestamp: timestamp,
			retainedTargetPosition: target.Position,
			targets:                volley.targets,
			plan:                   plan,
		}
	}
	aimTarget := target
	if volley.isActive && len(volley.targets) > volley.shotIndex {
		aimTarget.Position = volley.targets[volley.shotIndex].Position
	} else if volley.isActive && !profile.IsProjectileTrackingBetweenShots {
		aimTarget.Position = volley.retainedTargetPosition
	}
	aimGeometry := geometry
	if isCampaignNPCProjectileSampled(profile) {
		var isAimGeometryFallback bool
		aimGeometry, isAimGeometryFallback = r.projectileTargetGeometryLocked(&peerSession, aimTarget, geometry)
		if isAimGeometryFallback {
			r.logger.Printf("RakNet enemy projectile aim geometry fallback source=%d target=%d", objectID, aimTarget.ObjectID)
		}
	}
	sourcePosition, targetPosition := campaignNPCProjectileEndpoints(
		enemy, aimTarget, aimGeometry, r.program.NounPhysics[enemy.Plan.NounName],
	)
	if profile.AbilityName == "SawBladeShot" && !volley.isActive {
		sourcePosition.Z += profile.ProjectileOffset.Z
	}
	if profile.AbilityName == "ZelemBasicHybridProjectile" {
		sourcePosition.Z += profile.ProjectileOffset.Z
		sourcePosition = campaignNPCParallelProjectileSource(
			sourcePosition, targetPosition, profile.ProjectileOffset, 0,
		)
	}
	projectileOffset := profile.ProjectileOffset
	if volley.isActive && volley.shotIndex < len(profile.ProjectileOffsets) {
		projectileOffset = profile.ProjectileOffsets[volley.shotIndex]
	}
	if volley.isActive {
		sourcePosition.Z += projectileOffset.Z
	}
	isBurstShotRooted := profile.AbilityName == "BurstShot" &&
		peerSession.zone.NPCs().RootRemaining(objectID, r.now()) > 0
	if isBurstShotRooted {
		// Immobilized gunners can fire along their existing heading.
		targetPosition = sourcePosition.Add(enemy.Facing.Scale(profile.ProjectileDistance))
	}
	if volley.isActive && profile.IsProjectileParallelVolley && len(volley.targets) == 0 && !isThornNova {
		if volley.shotIndex < len(profile.ProjectileOffsets) {
			sourcePosition = campaignNPCProjectileSourceOffset(
				sourcePosition, targetPosition, projectileOffset,
			)
		} else {
			sourcePosition = campaignNPCParallelProjectileSource(
				sourcePosition, targetPosition, projectileOffset,
				volley.shotIndex,
			)
		}
	}
	if volley.isActive && (len(profile.ProjectileShotAngles) > volley.shotIndex ||
		profile.ProjectileSpreadAngle > 0) {
		spread := float64(0)
		if len(profile.ProjectileShotAngles) > volley.shotIndex {
			spread = float64(profile.ProjectileShotAngles[volley.shotIndex]) *
				math.Pi / 180
		} else {
			spread = peerSession.zone.NPCRandom().Float64() *
				float64(profile.ProjectileSpreadAngle) * math.Pi / 180
			if volley.shotIndex%2 == 1 {
				spread = -spread
			}
		}
		deltaX := targetPosition.X - sourcePosition.X
		deltaY := targetPosition.Y - sourcePosition.Y
		cosine := float32(math.Cos(spread))
		sine := float32(math.Sin(spread))
		targetPosition.X = sourcePosition.X + deltaX*cosine - deltaY*sine
		targetPosition.Y = sourcePosition.Y + deltaX*sine + deltaY*cosine
	}
	if profile.IsProjectileLeadingTarget ||
		profile.ProjectileMaximumLeadAngle > 0 {
		maximumLeadAngle := profile.ProjectileMaximumLeadAngle
		if maximumLeadAngle <= 0 {
			maximumLeadAngle = 180
		}
		if profile.AbilityName == "CryosBasicFireWave" {
			// The accepted cast owns the source heading. Native prediction
			// clamps around that heading using actor roots, then launches from
			// the center; a muzzle-to-target ray is a different reference axis.
			sourceFacing := enemy.Facing
			if plan.IsFacingTarget() {
				sourceFacing = plan.TargetPosition.Sub(plan.SourcePosition)
			}
			predicted := zonenpc.PredictFacingProjectileTarget(
				enemy.Plan.Position, sourceFacing, aimTarget.Position, aimTarget.LinearVelocity,
				profile.ProjectileSpeed, maximumLeadAngle,
			)
			targetPosition = sourcePosition.Add(predicted.Sub(enemy.Plan.Position))
		} else {
			targetPosition = zonenpc.PredictProjectileTarget(
				sourcePosition, targetPosition, aimTarget.LinearVelocity,
				profile.ProjectileSpeed, maximumLeadAngle,
			)
		}
	}
	if profile.AbilityName == "CryosBasicFireWave" && !profile.IsProjectileLeadingTarget &&
		profile.ProjectileMaximumLeadAngle <= 0 {
		// The non-leading first rank also aims between actor roots,
		// independently of the query-box centers used for collision.
		targetPosition = sourcePosition.Add(aimTarget.Position.Sub(enemy.Plan.Position))
	}
	if profile.IsProjectilePiercing {
		targetPosition = campaignNPCProjectileRangeEndpoint(
			sourcePosition, targetPosition, profile.ProjectileDistance,
		)
	}
	sourceFootprint := enemy.Plan.NPCProfile.FootprintRadius
	if profile.AbilityName == "CryosBasicFireWave" {
		// Chunk 367 authors launchFromCenter for every rank.
		sourceFootprint = 0
	}
	if isThornNova {
		// Build 103 SpawnThorn starts at the caster center. GetFixedDir
		// spaces the one-based shot indices around the world XY plane.
		angle := 2 * math.Pi * (float64(volley.shotIndex) + 1.5) / float64(profile.ProjectileShotCount)
		sine, cosine := math.Sincos(angle)
		targetPosition = sourcePosition.Add(game.Vec3{X: float32(cosine), Y: float32(sine)}.Scale(profile.ProjectileDistance))
		sourceFootprint = 0
	}
	isDelayedVolleyShot := volley.isActive && volley.shotIndex > 0 &&
		volley.shotIndex < len(profile.ProjectileShotDeadlines) &&
		profile.ProjectileShotDeadlines[volley.shotIndex] > 0
	if volley.isActive && volley.shotIndex > 0 &&
		(!profile.IsProjectileParallelVolley || isDelayedVolleyShot) {
		ability.HitDelay = 0
		ability.ReleaseDelay = 0
	}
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
	isActivationSuppressed := profile.AnimationName == "" ||
		(volley.isActive && volley.shotIndex > 0)
	startedAt := r.now()
	definition := r.program.ProjectileDefinition(ability.ProjectileNoun, 0)
	volume := definition.CreatureVolumeFor(false)
	flight, flightErr := newCampaignNPCProjectileFlight(profile, ability, launchPosition,
		sim.Position(facing), volume, startedAt)
	if flightErr != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("enemyZelemFlight: %w", flightErr)
	}
	if flight != nil {
		distance = ability.Distance
		collisionDelay = max(flight.collision.Duration(), abilityraknet.ProjectileCollisionTick)
		impactDeadline = ability.HitDelay + collisionDelay
	}
	var expectedGeometryCollision *sim.Position
	if flight != nil && !profile.IsHomingProjectile() {
		direction := geometryraknet.Direction(raknet.Vector3(launchPosition), raknet.Vector3(targetPosition))
		expected, predictionErr := predictProjectileObstacle(peerSession.zone.Navigation(), sim.Position(launchPosition),
			sim.Position(direction), ability.Distance, definition.OtherVolume)
		if predictionErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("enemyZelemPrediction: %w", predictionErr)
		}
		expectedGeometryCollision = expected
	}
	projectileRun, immediatePackets, err := abilityraknet.NewProjectileRun(abilityraknet.ProjectileInput{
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
		IsPiercing:  profile.IsProjectilePiercing,
		HomingDelay: profile.HomingDelay, IsHoming: profile.IsHomingProjectile(),
		IsHomingTargetDeferred: isNPCProjectileTargetRevalidated(profile.AbilityName),
		Damage:                 result.Damage, IsCritical: result.IsCritical,
		IsControl:      isControlProjectile,
		TargetHitPoint: target.HitPoint, TargetManaPoint: target.ManaPoint,
		ActorTeam: 0, SourceTime: timestamp,
		IsActivationSuppressed: isActivationSuppressed,
		IsTurnSuppressed:       true,
		IsCooldownSuppressed:   volley.isActive && volley.shotIndex > 0,
		IsReleaseSuppressed:    volley.isActive && volley.shotIndex > 0,
	})
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("enemyZelemProjectileRun: %w", err)
	}
	// Most casts face the selected target independently of projectile spread.
	if !isBurstShotRooted &&
		(!volley.isActive || volley.shotIndex == 0 || profile.IsProjectileTrackingBetweenShots) {
		facingPlan := plan
		facingPlan.SourcePosition = enemy.Plan.Position
		facingPlan.TargetPosition = aimTarget.Position
		if profile.AbilityName == "PoisonSpit" && profile.IsProjectileLeadingTarget {
			// Build 103 chunk 395 enables lead on higher ranks. Face the same
			// intercept direction as the straight shot, relative to the root.
			facingPlan.TargetPosition = facingPlan.SourcePosition.Add(targetPosition.Sub(sourcePosition))
		}
		if profile.IsProjectileTrackingBetweenShots {
			// Explicit Lua tracking is independent of faceTargetOnCreate.
			facingPlan.Profile.IsFacingPolicyKnown = true
			facingPlan.Profile.IsFacingSuppressed = false
		}
		// Burst Shot validates its target again for each shot. A live object
		// facing goal would keep tracking independently of those checks.
		isLiveTracking := profile.IsProjectileTrackingBetweenShots && profile.AbilityName != "BurstShot"
		turnPackets, turnErr := npcraknet.FaceTarget(facingPlan, isLiveTracking)
		if turnErr != nil {
			projectileRun.Stop()
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("enemyProjectileTurn: %w", turnErr)
		}
		if !peerSession.zone.NPCs().CommitFacing(facingPlan) {
			projectileRun.Stop()
			r.registry.mutex.Unlock()
			return nil, nil
		}
		immediatePackets = append(turnPackets, immediatePackets...)
	}
	if !volley.isActive || volley.shotIndex == 0 {
		releaseDelay := profile.ReleaseDelay
		for _, shotDelay := range profile.ProjectileShotDeadlines {
			releaseDelay = max(releaseDelay, shotDelay+profile.HitDelay)
		}
		idlePackets, isWindowSet, idleErr := prepareNPCIdleWindow(peerSession.zone.NPCs(), enemy,
			startedAt, releaseDelay, profile.Cooldown)
		if idleErr != nil || !isWindowSet {
			projectileRun.Stop()
			r.registry.mutex.Unlock()
			if idleErr != nil {
				return nil, fmt.Errorf("enemyShotIdle: %w", idleErr)
			}
			return nil, nil
		}
		immediatePackets = append(idlePackets, immediatePackets...)
	}
	trackErr := peerSession.trackCampaignNPCProjectile(projectileObjectID, projectileRun)
	if trackErr != nil {
		projectileRun.Stop()
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("enemyZelemProjectileTrack: %w", trackErr)
	}
	if flight == nil {
		projectileRun.AddDeadline(impactDeadline)
	}
	lastDeadline := projectileRun.LastDeadline()
	if isControlProjectile {
		if peerSession.campaignNPCPullReadiness == nil {
			peerSession.campaignNPCPullReadiness = make(map[uint32]uint64)
		}
		peerSession.campaignNPCPullReadiness[objectID] = timestamp + uint64(profile.Cooldown/time.Millisecond)
	}
	binding := peerSession.binding
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()

	projectileDeadlines := projectileRun.Deadlines()
	projectileSchedule := campaignNPCProjectileSchedule{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, sourceObjectID: objectID,
		projectileObjectID: projectileObjectID, timestamp: timestamp,
		impactDeadline: impactDeadline, lastDeadline: lastDeadline,
		kind: campaignNPCProjectileZelem, source: enemy, target: aimTarget,
		plan: plan, result: result, geometry: geometry, facing: facing,
		binding: binding, run: projectileRun, volley: volley, flight: flight,
		projectileSourcePosition:    sourcePosition,
		projectileTargetPosition:    targetPosition,
		isProjectileTrajectoryFound: true,
		retirement: &campaignProjectileRetirement{
			originalZone: peerSession.zone, generation: generation, objectID: projectileObjectID, run: projectileRun,
		},
	}
	producers := make([]raknet.ScheduledPacketProducer, 0, len(projectileDeadlines))
	for _, scheduledDeadline := range projectileDeadlines {
		producers = append(
			producers, projectileSchedule.producer(scheduledDeadline),
		)
	}
	if profile.AbilityName == "ZelemMarkSeeker" && volley.shotIndex == 0 {
		step := polarisSeekerCooldownStep{schedule: projectileSchedule}
		producers = append(producers, raknet.ScheduledPacketProducer{Delay: profile.HitDelay, Produce: step.produce})
	}
	if isBarracudaShot {
		step := campaignBarracudaShotCooldown{schedule: projectileSchedule}
		producers = append(producers, raknet.ScheduledPacketProducer{Delay: profile.HitDelay, Produce: step.pay})
	}
	// Sampled missiles expire when the flight exhausts its actual range. A
	// wall-clock deadline based on nominal speed can cut a slowed flight short.
	if profile.IsHomingProjectile() && flight == nil {
		expiryDelay := ability.HitDelay + time.Duration(
			float64(profile.ProjectileDistance)/float64(profile.ProjectileSpeed)*
				float64(time.Second),
		) + time.Second
		expiryStep := campaignNPCProjectileExpiryStep{schedule: projectileSchedule}
		producers = append(producers, raknet.ScheduledPacketProducer{
			Delay: expiryDelay, Produce: expiryStep.produce,
		})
	}
	if volley.isActive {
		elapsed := time.Duration(timestamp-volley.startTimestamp) * time.Millisecond
		nextDeadline := profile.Cooldown
		if volley.shotIndex+1 < int(profile.ProjectileShotCount) {
			nextShotIndex := volley.shotIndex + 1
			if nextShotIndex < len(profile.ProjectileShotDeadlines) {
				nextDeadline = profile.ProjectileShotDeadlines[nextShotIndex]
			} else if profile.IsProjectileParallelVolley {
				nextDeadline = 0
			} else {
				nextDeadline = profile.HitDelay +
					time.Duration(volley.shotIndex+1)*profile.ProjectileShotInterval
			}
		} else {
			nextDeadline = max(profile.Cooldown, profile.ReleaseDelay)
			if profile.AbilityName == "ZelemMarkSeeker" || profile.AbilityName == "SawBladeShot" || profile.AbilityName == "ThornDart" {
				nextDeadline = max(profile.HitDelay, profile.ReleaseDelay)
			}
		}
		projectileSchedule.nextDelay = max(time.Duration(0), nextDeadline-elapsed)
		producers = append(producers, raknet.ScheduledPacketProducer{
			Delay: projectileSchedule.nextDelay, Produce: projectileSchedule.next,
		})
		sortScheduledPacketProducersByDelay(producers)
	} else if profile.ProjectileNoun != "" {
		nextDelay := max(ability.Cooldown, ability.ReleaseDelay)
		// Build 103 CitadelSpecialTwo.Phase falls through to pursuing melee
		// while HomingStun is cooling down, rather than waiting idle for it.
		if profile.AbilityName == "CitadelSpecialTwo_HomingStun" || profile.AbilityName == "CitadelSpecificFour_Bolt" && enemy.IsScenarioAIEnabled() {
			nextDelay = ability.ReleaseDelay
		}
		if isBarracudaShot || profile.AbilityName == "NocturnaSpecialHomer" || profile.AbilityName == "ZelemBasicHybridProjectile" ||
			profile.AbilityName == "ZelemSpecialThree" {
			nextDelay = ability.ReleaseDelay
		}
		if isControlProjectile {
			// Puller uses the projectile template's release wait. Its tracking
			// thread and the target's pull modifier continue independently.
			nextDelay = ability.ReleaseDelay
		}
		projectileSchedule.nextDelay = nextDelay
		producers = append(producers, raknet.ScheduledPacketProducer{
			Delay: nextDelay, Produce: projectileSchedule.next,
		})
		sortScheduledPacketProducersByDelay(producers)
	}
	cancel, scheduleErr := scheduleNPCProducers(r.registry, packet, producers)
	if scheduleErr == nil && cancel == nil {
		scheduleErr = errors.New("nil cancellation")
	}
	if scheduleErr != nil {
		r.projectile.retire(
			sessionKey, generation, projectileObjectID, projectileRun,
		)
		return nil, fmt.Errorf("enemyZelemSchedule: %w", scheduleErr)

	}
	r.registry.mutex.Lock()
	currentSession, isCurrentFound := r.registry.sessions[sessionKey]
	isTracked := isCurrentFound && currentSession.generation == generation && currentSession.zone == projectileSchedule.retirement.originalZone && !projectileSchedule.retirement.isRetired && !projectileSchedule.retirement.isRetirementPending &&
		currentSession.campaignNPCProjectiles[projectileObjectID] == projectileRun
	if isTracked {
		if profile.AbilityName == "SawBladeShot" && volley.shotIndex == 0 {
			currentSession.zone.NPCs().PayArcturusSawCooldown(plan, startedAt)
		}
		if profile.AbilityName == "CitadelSpecificFour_Bolt" && enemy.IsScenarioAIEnabled() {
			currentSession.zone.NPCs().PayBlastopodBoltCooldown(plan, startedAt)
		}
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
		return nil, nil
	}
	r.logger.Printf(
		"RakNet projectile trajectory launched kind=npc projectile=%d source=%d target=%d ability=%q volley_shot=%d/%d origin=(%.3f,%.3f,%.3f) launch=(%.3f,%.3f,%.3f) aim=(%.3f,%.3f,%.3f) target_velocity=(%.3f,%.3f,%.3f) travel=%.3f delay_ms=%d homing=%t piercing=%t event_unix_nano=%d motion_origin_unix_nano=%d motion_launch_unix_nano=%d",
		projectileObjectID, objectID, target.ObjectID, profile.AbilityName,
		volley.shotIndex+1, max(uint32(1), profile.ProjectileShotCount),
		sourcePosition.X, sourcePosition.Y, sourcePosition.Z,
		launchPosition.X, launchPosition.Y, launchPosition.Z,
		targetPosition.X, targetPosition.Y, targetPosition.Z,
		aimTarget.LinearVelocity.X, aimTarget.LinearVelocity.Y,
		aimTarget.LinearVelocity.Z, distance, collisionDelay.Milliseconds(),
		profile.IsHomingProjectile(), profile.IsProjectilePiercing,
		r.now().UnixNano(), startedAt.UnixNano(), startedAt.Add(ability.HitDelay).UnixNano(),
	)
	return nil, nil
}
