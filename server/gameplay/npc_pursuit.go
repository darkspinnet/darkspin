package gameplay

import (
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

const campaignPursuitFallbackTick = 50 * time.Millisecond
const campaignPursuitRedirectInterval = 250 * time.Millisecond
const campaignPursuitRedirectDistance = 0.75

type campaignNPCArrival func(uint64) ([][]byte, error)

type campaignNPCPursuitRuntime struct {
	registry     *gameplaySessionRegistry
	logger       *log.Logger
	now          func() time.Time
	landing      *nomadLanding
	supportSpell *zonenpc.SupportSpell
	sightRange   float32
}

func (e campaignNPCPursuitRuntime) approachSpell(
	packet raknet.Packet, sessionKey string, generation, timestamp uint64,
	plan zonenpc.AttackPlan, onArrival campaignNPCArrival,
) ([][]byte, error) {
	packets, err := npcraknet.Pursuit(zonenpc.FirstActionPlan{
		ObjectID: plan.SourceObjectID, TargetObjectID: plan.TargetObjectID,
		SourcePosition: plan.SourcePosition, TargetPosition: plan.TargetPosition,
		Profile: plan.Profile, IsPursuitNeeded: true,
	})
	if err != nil {
		return nil, fmt.Errorf("spellMove: %w", err)
	}
	err = e.scheduleActionCorrection(packet, sessionKey, generation, plan.ActionGeneration,
		plan.SourceObjectID, plan.TargetObjectID, timestamp, plan.TargetPosition, timestamp,
		plan.Profile, onArrival, e.now(), false, false, nil)
	if err != nil {
		return nil, fmt.Errorf("spellSchedule: %w", err)
	}
	return packets, nil
}

func (r campaignNPCPursuitRuntime) advanceTargetPoseLocked(
	peerSession gameplayPeerSession, targetObjectID uint32,
) (gameplayPeerSession, error) {
	updated, err := r.advanceTargetPoseAtLocked(peerSession, targetObjectID, r.now())
	if err != nil {
		return gameplayPeerSession{}, fmt.Errorf("targetPose: %w", err)
	}
	return updated, nil
}

func (r campaignNPCPursuitRuntime) advanceTargetPoseAtLocked(
	peerSession gameplayPeerSession, targetObjectID uint32, now time.Time,
) (gameplayPeerSession, error) {
	if targetObjectID == 0 || peerSession.zone == nil {
		return peerSession, nil
	}
	if peerSession.deployedObjectID == targetObjectID {
		err := peerSession.advancePlayerPosition(now, raknet.Vector3{})
		if err != nil {
			return gameplayPeerSession{}, fmt.Errorf("enemyTargetAdvance: %w", err)
		}
		err = peerSession.syncZoneHeroPose()
		if err != nil {
			return gameplayPeerSession{}, fmt.Errorf("enemyTargetSync: %w", err)
		}
		return peerSession, nil
	}
	for targetSessionKey, targetSession := range r.registry.sessions {
		if targetSession.zone != peerSession.zone ||
			targetSession.deployedObjectID != targetObjectID {
			continue
		}
		err := targetSession.advancePlayerPosition(now, raknet.Vector3{})
		if err != nil {
			return gameplayPeerSession{}, fmt.Errorf("enemyRemoteTargetAdvance: %w", err)
		}
		err = targetSession.syncZoneHeroPose()
		if err != nil {
			return gameplayPeerSession{}, fmt.Errorf("enemyRemoteTargetSync: %w", err)
		}
		r.registry.sessions[targetSessionKey] = targetSession
		break
	}
	return peerSession, nil
}

type campaignNPCPursuitStep struct {
	runtime                  campaignNPCPursuitRuntime
	packet                   raknet.Packet
	sessionKey               string
	generation               uint64
	actionGeneration         uint64
	objectID                 uint32
	targetObjectID           uint32
	timestamp                uint64
	movementAt               time.Time
	publishedGoal            game.Vec3
	lastPublicationTimestamp uint64
	profile                  zonenpc.ActionProfile
	onArrival                campaignNPCArrival
	isMovementPaused         bool
	isCorridorActive         bool
	route                    *zoneaction.PursuitRoute
}

func (s campaignNPCPursuitStep) produce() ([][]byte, error) {
	return s.runtime.produceStep(
		s.packet, s.sessionKey, s.generation, s.actionGeneration,
		s.objectID, s.timestamp,
		s.targetObjectID, s.publishedGoal, s.lastPublicationTimestamp,
		s.profile, s.onArrival, s.movementAt, s.isMovementPaused,
		s.isCorridorActive, s.route,
	)
}

func (r campaignNPCPursuitRuntime) deferAction(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64, resume campaignNPCArrival,
) (bool, error) {
	if resume == nil {
		return false, errors.New("enemy stun resume unavailable")
	}
	step := campaignNPCControlResume{
		runtime: r, packet: packet, sessionKey: sessionKey, generation: generation,
		objectID: objectID, timestamp: timestamp, resumeAction: resume,
	}
	isDeferred, err := step.deferControl()
	if err != nil {
		return false, fmt.Errorf("enemyActionDefer: %w", err)
	}
	return isDeferred, nil
}

func (r campaignNPCPursuitRuntime) deferCommit(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, resume func() ([][]byte, error),
) (bool, error) {
	if resume == nil {
		return false, errors.New("enemy commit resume unavailable")
	}
	step := campaignNPCControlResume{
		runtime: r, packet: packet, sessionKey: sessionKey, generation: generation,
		objectID: objectID, resumeCommit: resume,
	}
	isDeferred, err := step.deferControl()
	if err != nil {
		return false, fmt.Errorf("enemyCommitDefer: %w", err)
	}
	return isDeferred, nil
}
func (r campaignNPCPursuitRuntime) schedule(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64, publishedGoal game.Vec3,
	profile zonenpc.ActionProfile, onArrival campaignNPCArrival,
) error {
	return r.scheduleCorrection(
		packet, sessionKey, generation, objectID, timestamp, publishedGoal,
		timestamp, profile, onArrival,
	)
}

func (r campaignNPCPursuitRuntime) scheduleTarget(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, targetObjectID uint32, timestamp uint64,
	publishedGoal game.Vec3, profile zonenpc.ActionProfile,
	onArrival campaignNPCArrival,
) error {
	return r.scheduleTargetCorrection(
		packet, sessionKey, generation, objectID, targetObjectID, timestamp,
		publishedGoal, timestamp, profile, onArrival,
	)
}

func (r campaignNPCPursuitRuntime) scheduleCorrection(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64, publishedGoal game.Vec3,
	lastPublicationTimestamp uint64,
	profile zonenpc.ActionProfile,
	onArrival campaignNPCArrival,
) error {
	return r.scheduleTargetCorrection(
		packet, sessionKey, generation, objectID, 0, timestamp,
		publishedGoal, lastPublicationTimestamp,
		profile, onArrival,
	)
}

func (r campaignNPCPursuitRuntime) scheduleTargetCorrection(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, targetObjectID uint32, timestamp uint64,
	publishedGoal game.Vec3, lastPublicationTimestamp uint64,
	profile zonenpc.ActionProfile, onArrival campaignNPCArrival,
) error {
	if r.registry == nil || r.now == nil {
		return errors.New("enemy pursuit runtime unavailable")
	}
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		peerSession.zone != nil && peerSession.zone.NPCs() != nil
	actionGeneration := uint64(0)
	if isCurrent {
		npc, isNPCFound := peerSession.zone.NPCs().NPC(objectID)
		if isNPCFound && npc.IsActionStarted {
			actionGeneration = npc.ActionGeneration
		}
	}
	r.registry.mutex.RUnlock()
	if actionGeneration == 0 {
		return errors.New("enemy pursuit action unavailable")
	}
	if targetObjectID == 0 && !isCampaignNPCSecondaryPursuit(profile.AbilityName) &&
		profile.Family != zonenpc.ActionCharge && profile.AbilityName != "Repair" {
		isHandled, err := r.startTargetTooFar(packet, sessionKey, generation, objectID,
			targetObjectID, timestamp, profile, onArrival)
		if err != nil {
			return fmt.Errorf("targetFarStart: %w", err)
		}
		if isHandled {
			return nil
		}
	}
	return r.scheduleActionCorrection(
		packet, sessionKey, generation, actionGeneration, objectID,
		targetObjectID, timestamp, publishedGoal, lastPublicationTimestamp,
		profile, onArrival, r.now(), false, false, nil,
	)
}

func (r campaignNPCPursuitRuntime) scheduleActionCorrection(
	packet raknet.Packet, sessionKey string, generation uint64,
	actionGeneration uint64, objectID uint32, targetObjectID uint32,
	timestamp uint64, publishedGoal game.Vec3, lastPublicationTimestamp uint64,
	profile zonenpc.ActionProfile, onArrival campaignNPCArrival, movementAt time.Time,
	isMovementPaused bool, isCorridorActive bool, route *zoneaction.PursuitRoute,
) error {
	if onArrival == nil {
		return errors.New("enemy pursuit arrival unavailable")
	}
	if route == nil {
		route = zoneaction.NewCombatPursuitRoute()
	}
	step := campaignNPCPursuitStep{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, actionGeneration: actionGeneration,
		objectID: objectID, timestamp: timestamp, movementAt: movementAt,
		targetObjectID:           targetObjectID,
		publishedGoal:            publishedGoal,
		lastPublicationTimestamp: lastPublicationTimestamp,
		profile:                  profile,
		onArrival:                onArrival,
		isMovementPaused:         isMovementPaused,
		isCorridorActive:         isCorridorActive,
		route:                    route,
	}
	delay := campaignPursuitFallbackTick
	if r.landing != nil {
		delay = min(delay, max(time.Duration(0), r.landing.deadline.Sub(r.now())))
	}
	producer := raknet.ScheduledPacketProducer{
		Delay: delay, Produce: step.produce,
	}
	producers := r.registry.producerGuard.scheduledProducers(
		sessionKey, []raknet.ScheduledPacketProducer{producer},
	)
	cancel, err := packet.ScheduleProducers(producers)
	if err == nil && cancel == nil {
		err = errors.New("nil cancellation")
	}
	if err != nil {
		return fmt.Errorf("enemyPursuitSchedule: %w", err)
	}
	return nil
}

func (r campaignNPCPursuitRuntime) produceStep(
	packet raknet.Packet, sessionKey string, generation uint64,
	actionGeneration uint64,
	objectID uint32, timestamp uint64, targetObjectID uint32, publishedGoal game.Vec3,
	lastPublicationTimestamp uint64,
	profile zonenpc.ActionProfile,
	onArrival campaignNPCArrival, movementAt time.Time,
	isMovementPaused bool, isCorridorActive bool, route *zoneaction.PursuitRoute,
) ([][]byte, error) {
	if profile.AbilityName == "Burrow" || profile.AbilityName == "Flee" || profile.AbilityName == "NomadSpacetimeAgent_Blink" {
		defer r.retireInterruptedMovement(sessionKey, generation, objectID, actionGeneration)
	}
	r.registry.mutex.Lock()
	advancedAt := r.now()
	if r.landing != nil && advancedAt.After(r.landing.deadline) {
		advancedAt = r.landing.deadline
	}
	elapsed := max(time.Duration(0), advancedAt.Sub(movementAt))
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		!peerSession.isZoneTerminal() && peerSession.zone.NPCs() != nil &&
		peerSession.squad != nil &&
		(peerSession.zone.Boss() == nil ||
			!peerSession.zone.Boss().IsBeamOutCommitted())
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	npcSession := peerSession.zone.NPCs()
	enemy, isEnemyFound := npcSession.NPC(objectID)
	if !isEnemyFound || enemy.IsDefeated {
		if isEnemyFound {
			npcSession.ReleaseActionGeneration(
				objectID, enemy.ActionOwner, actionGeneration,
			)
		}
		r.registry.mutex.Unlock()
		return nil, nil
	}
	owner := zonenpc.ActionOwner{
		UserID: peerSession.binding.UserID, PeerGeneration: generation,
	}
	if !enemy.IsActionStarted || enemy.ActionOwner != owner ||
		enemy.ActionGeneration != actionGeneration {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	if enemy.IsTurtleActive {
		// The turtle modifier resumes the owned action after recovery. Retire
		// this pursuit producer so its old goal cannot move the closed shell.
		r.registry.mutex.Unlock()
		return nil, nil
	}
	isLandingExpired := r.landing != nil && !advancedAt.Before(r.landing.deadline)
	if r.landing != nil && (enemy.TargetObjectID != r.landing.charge.plan.TargetObjectID ||
		isLandingExpired && npcSession.FearRemaining(objectID, advancedAt) > 0) {
		r.registry.mutex.Unlock()
		return r.landing.charge.haltNomadLanding(timestamp+uint64(elapsed/time.Millisecond), enemy.Plan.Position, enemy.Facing)
	}
	isSpacetimeBlink := profile.AbilityName == "NomadSpacetimeAgent_Blink"
	if isSpacetimeBlink {
		blink := peerSession.agentBlinkStates[objectID]
		if blink == nil || blink.plan.ActionGeneration != actionGeneration || blink.isArrived {
			r.registry.mutex.Unlock()
			return nil, nil
		}
		if !advancedAt.Before(blink.movementEnd) {
			r.registry.mutex.Unlock()
			return finishSpacetimeBlinkMovement(enemy, timestamp+uint64(elapsed/time.Millisecond), onArrival)
		}
	}
	if profile.AbilityName != "Flee" &&
		npcSession.FearRemaining(objectID, r.now()) > 0 {
		r.registry.mutex.Unlock()
		nextTimestamp := timestamp +
			uint64(elapsed/time.Millisecond)
		err := r.scheduleActionCorrection(
			packet, sessionKey, generation, actionGeneration, objectID,
			targetObjectID, nextTimestamp,
			publishedGoal, lastPublicationTimestamp,
			profile, onArrival, advancedAt, isMovementPaused,
			isCorridorActive, route,
		)
		if err != nil {
			npcSession.ReleaseActionGeneration(objectID, owner, actionGeneration)
			return nil, fmt.Errorf("enemyPursuitFearReschedule: %w", err)
		}
		return nil, nil
	}
	movementPlan := enemy.Plan
	isFearSpeedActive := enemy.IsFearSpeedActive(advancedAt)
	if isFearSpeedActive {
		// Build 103 template_modifier_fear adds to attribute 48 before GoToPoint.
		movementPlan.MovementSpeedBuff += authoredFearSpeedBonus
	}
	nounProfile, isProfileFound := zonenpc.ActionProfileForPlan(movementPlan)
	isSecondaryFamily := isCampaignNPCSecondaryPursuit(profile.AbilityName) || profile.AbilityName == "Repair" ||
		r.sightRange > 0 && profile.AbilityName == "SawBladeShot"
	isMerakMelee := profile.AbilityName == "CryosBossMelee"
	isOrcusCone := nounProfile.AbilityName == "VerdanthBossMelee" && profile.Family == zonenpc.ActionCone &&
		(profile.AbilityName == "VerdanthBoss_GroundSlam" || profile.AbilityName == "VerdanthBossDiseaseCone")
	isMeleeApproach := profile.Family == zonenpc.ActionMelee &&
		((nounProfile.AbilityName == "ShadowToss" &&
			(profile.AbilityName == "ShadowBossSwipe" || profile.AbilityName == "ShadowBossPose")) ||
			(nounProfile.AbilityName == "NocturnaSpecialHomer" && profile.AbilityName == "NocturnaSpecialHomerMelee"))
	isMerakBolt := profile.AbilityName == "ChainLightningBolt" && zonenpc.IsMerakNoun(enemy.Plan.NounName)
	isPickyGambit := isPickyGambitAbility(profile.AbilityName)
	if !isProfileFound ||
		(nounProfile.Family != profile.Family && !isSecondaryFamily && !isMerakMelee && !isOrcusCone && !isMeleeApproach) {
		npcSession.ReleaseActionGeneration(objectID, owner, actionGeneration)
		r.registry.mutex.Unlock()
		return nil, nil
	}
	// Ordinary pursuit must observe aura entry/exit while a path is already
	// running. Secondary actions retain their scripted charge/leap speed.
	isAttributeDrivenRetreat := profile.AbilityName == "SupportFlee" || profile.AbilityName == "SupportFleeFacing" ||
		profile.AbilityName == "OmicronApproach" || profile.AbilityName == "Burrow"
	isAttributeDrivenMovement := isAttributeDrivenRetreat ||
		profile.AbilityName == "Smash" || profile.AbilityName == "GhostlyBolt" || profile.AbilityName == "GhostlyBoltFlee" ||
		(profile.AbilityName == "Flee" && (nounProfile.AbilityName == "CryosBasicLightningRanged" ||
			isFearSpeedActive || enemy.IsFearSpeedPublished()))
	// The drainer switches from a channel to ordinary melee when its target
	// runs out of mana. It retains class/aura speed rather than a scripted leap speed.
	isDrainerMelee := profile.AbilityName == "DrainerMelee"
	if (!isSecondaryFamily && profile.Family != zonenpc.ActionCharge) || isAttributeDrivenMovement || isDrainerMelee {
		profile.MovementSpeed = nounProfile.MovementSpeed
		profile.NonCombatMovementSpeed = nounProfile.NonCombatMovementSpeed
	}
	stopDistance := profile.Range
	resolvedTargetObjectID := enemy.TargetObjectID
	targetPosition := game.Vec3{}
	isTargetFound := false
	if isSpacetimeBlink {
		targetPosition = publishedGoal
		isTargetFound = true
	} else if targetObjectID != 0 && (r.supportSpell == nil || r.supportSpell.IsAlly) &&
		profile.AbilityName != "ZelemBossPush" && !isMerakMelee && !isMerakBolt && !isPickyGambit {
		targetNPC, isNPCFound := npcSession.NPC(targetObjectID)
		isTargetFound = isNPCFound && !targetNPC.IsDefeated &&
			targetNPC.IsPublished && targetNPC.HitPoint > 0
		if profile.AbilityName == "Repair" {
			isTargetFound = isNPCFound && targetNPC.IsDefeated && targetNPC.IsPublished
		} else if profile.Family == zonenpc.ActionResurrect {
			isTargetFound = isNPCFound && isRezzerCorpseEligible(peerSession, enemy, targetNPC)
		}
		if isTargetFound {
			resolvedTargetObjectID = targetObjectID
			targetPosition = targetNPC.Plan.Position
		}
	} else {
		if targetObjectID != 0 {
			resolvedTargetObjectID = targetObjectID
		}
		var poseErr error
		peerSession, poseErr = r.advanceTargetPoseLocked(
			peerSession, resolvedTargetObjectID,
		)
		if poseErr != nil {
			npcSession.ReleaseActionGeneration(objectID, owner, actionGeneration)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("enemyPursuitTargetPose: %w", poseErr)
		}
		target, isCampaignTargetFound := peerSession.campaignNPCAttackTarget(
			generation, objectID, resolvedTargetObjectID,
		)
		isTargetFound = isCampaignTargetFound && target.HitPoint > 0
		if isPickyGambit && !enemy.IsGambitTargetAllowed(resolvedTargetObjectID, advancedAt) {
			isTargetFound = false
		}
		if isTargetFound {
			targetPosition = target.Position
			stopDistance = npcPositionStopDistance(peerSession.zone, enemy, target, profile)
			if r.sightRange > 0 && targetPosition.Sub(enemy.Plan.Position).Length() < r.sightRange &&
				isNPCPositionSightClear(peerSession.zone, enemy, targetPosition) {
				stopDistance = r.sightRange
			}
		}
	}
	if spell := r.supportSpell; isTargetFound && spell != nil {
		padding := profile.Range - spell.Profile.Range
		isTargetFound = targetPosition.Sub(enemy.Plan.Position).Length() <= spell.ConditionRadius+padding &&
			!peerSession.hasNPCSupportModifier(targetObjectID, spell.Profile.ModifierName)
	}
	if !isTargetFound {
		if r.landing != nil {
			r.registry.sessions[sessionKey] = peerSession
			r.registry.mutex.Unlock()
			return r.landing.charge.haltNomadLanding(timestamp+uint64(elapsed/time.Millisecond), enemy.Plan.Position, enemy.Facing)
		}
		restorePackets, restoreErr := chargeCancelSpeed(objectID, enemy, profile)
		npcSession.ReleaseActionGeneration(objectID, owner, actionGeneration)
		r.registry.mutex.Unlock()
		if restoreErr != nil {
			return nil, fmt.Errorf("enemyPursuitCancelSpeed: %w", restoreErr)
		}
		if profile.AbilityName == "NomadSpecialOneCharge" || isPickyGambit ||
			r.supportSpell != nil || profile.Family == zonenpc.ActionResurrect {
			stopPackets, stopErr := npcraknet.StopAtPose(
				objectID, enemy.Plan.Position, enemy.Facing,
			)
			if stopErr != nil {
				return nil, fmt.Errorf("enemyPursuitCancelStop: %w", stopErr)
			}
			return append(stopPackets, restorePackets...), nil
		}
		return nil, nil
	}
	facingTargetPosition := targetPosition
	// GhostlyBoltFlee is the Rezzer's fixed retreat point, not a chase of
	// the hero retained as its combat target.
	if profile.AbilityName == "StealthAttack" || profile.AbilityName == "Flee" ||
		profile.AbilityName == "SupportFlee" || profile.AbilityName == "SupportFleeFacing" ||
		profile.AbilityName == "GhostlyBoltFlee" ||
		profile.AbilityName == "NoctGhostCharge" ||
		profile.AbilityName == "NocturnaSpecialDriftCharge" || profile.AbilityName == "NomadSpacetimeAgent_Blink" || profile.AbilityName == "PositionFirePet" || profile.AbilityName == "Burrow" {
		targetPosition = publishedGoal
	}
	speed := profile.MovementSpeed
	// Slasher point moves (0x01) tracked the class walk speed in #264.
	if isCorridorActive && profile.AbilityName == "ScaldronBasicNestle_Melee" && profile.NonCombatMovementSpeed > 0 {
		speed = min(speed, profile.NonCombatMovementSpeed)
	}
	slowMovementScale := r.registry.movementScaleLocked(peerSession, enemy, advancedAt)
	movementSpeed := speed * slowMovementScale
	// ModifierCreated only presents the debuff. Native locomotion reads
	// attribute 48, so mirror the authoritative slow and restore it on expiry.
	// Preserve the noun's base combat speed and its permanent movement bonus.
	if profile.Family != zonenpc.ActionCharge || isFearSpeedActive || enemy.IsFearSpeedPublished() {
		slowPacket, slowErr := marshalNPCSlowMovement(npcSession, enemy.Plan, slowMovementScale, isFearSpeedActive)
		if slowErr != nil {
			npcSession.ReleaseActionGeneration(objectID, owner, actionGeneration)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("pursuitSlow: %w", slowErr)
		}
		if slowPacket != nil {
			r.registry.queueChannelPresentationLocked(peerSession.zone, [][]byte{slowPacket})
			peerSession = r.registry.sessions[sessionKey]
		}
	}
	if enemy.IsShieldActive && (profile.AbilityName == "NomadShielderBash" || profile.AbilityName == "NomadShielderGrenade") {
		// A target can move out of range after the stance check. Let the
		// shield monitor end the stance and restart the action after recovery.
		shieldErr := npcSession.EndShield(objectID)
		if shieldErr != nil {
			npcSession.ReleaseActionGeneration(objectID, owner, actionGeneration)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("pursuitShieldEnd: %w", shieldErr)
		}
		if peerSession.campaignNPCShielderShields[objectID] != nil {
			r.registry.mutex.Unlock()
			return nil, nil
		}
	}
	isRootBlocking := npcSession.RootRemaining(objectID, advancedAt) > 0
	if isRootBlocking && enemy.IsCorruptorAttackAllowedInVines(profile.Family, advancedAt) &&
		zonegeometry.Distance(enemy.Plan.Position, targetPosition) < stopDistance {
		isRootBlocking = false
	}
	isMovementDisabled := movementSpeed <= 0 ||
		(enemy.IsShieldActive && profile.Family == zonenpc.ActionNomadDrone) ||
		peerSession.campaignNPCShielderShieldSetups[objectID] ||
		peerSession.campaignNPCShielderShields[objectID] != nil ||
		npcSession.StunRemaining(objectID, advancedAt) > 0 ||
		npcSession.SleepRemaining(objectID, advancedAt) > 0 || isRootBlocking
	if isMovementDisabled {
		if isLandingExpired {
			r.registry.sessions[sessionKey] = peerSession
			r.registry.mutex.Unlock()
			return r.landing.charge.haltNomadLanding(timestamp+uint64(elapsed/time.Millisecond), enemy.Plan.Position, enemy.Facing)
		}
		// Modifiers do not cancel the client's already-issued locomotion goal.
		// Stop once at the retained server pose, then keep polling so early
		// dispels and overlapping holds use the current authoritative status.
		var pausePackets [][]byte
		if !isMovementPaused && !enemy.IsJumping() {
			var pauseErr error
			pausePackets, pauseErr = npcraknet.MovementPause(
				objectID, enemy.Plan.Position, enemy.Facing,
			)
			if pauseErr != nil {
				npcSession.ReleaseActionGeneration(objectID, owner, actionGeneration)
				r.registry.mutex.Unlock()
				return nil, fmt.Errorf("enemyPursuitPause: %w", pauseErr)
			}
		}
		r.registry.mutex.Unlock()
		nextTimestamp := timestamp +
			uint64(elapsed/time.Millisecond)
		err := r.scheduleActionCorrection(
			packet, sessionKey, generation, actionGeneration, objectID,
			targetObjectID, nextTimestamp, publishedGoal,
			lastPublicationTimestamp, profile, onArrival, advancedAt, true,
			false, route,
		)
		if err != nil {
			npcSession.ReleaseActionGeneration(objectID, owner, actionGeneration)
			return nil, fmt.Errorf("enemyPursuitPauseReschedule: %w", err)
		}
		return pausePackets, nil
	}
	step, err := npcSession.AdvancePursuit(
		peerSession.zone.Navigation(), objectID, targetPosition, stopDistance,
		movementSpeed, enemy.Plan.ActorFootprintRadius(),
		elapsed, route,
	)
	if err != nil {
		npcSession.ReleaseActionGeneration(objectID, owner, actionGeneration)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("enemyPursuitAdvance: %w", err)
	}
	if r.landing != nil && (step.IsBlocked || isLandingExpired && !step.IsInRange) {
		r.registry.sessions[sessionKey] = peerSession
		r.registry.mutex.Unlock()
		return r.landing.charge.haltNomadLanding(timestamp+uint64(elapsed/time.Millisecond), step.Position, enemy.Facing)
	}
	if step.IsBlocked {
		if isSpacetimeBlink {
			r.registry.mutex.Unlock()
			return finishSpacetimeBlinkMovement(enemy, timestamp+uint64(elapsed/time.Millisecond), onArrival)
		}
		restorePackets, restoreErr := chargeCancelSpeed(objectID, enemy, profile)
		isRetry := !isSecondaryFamily && profile.Family != zonenpc.ActionCharge
		if isRetry && targetObjectID == 0 && !isAttributeDrivenRetreat && profile.AbilityName != "Flee" &&
			!enemy.Plan.IsFixture && !enemy.Plan.NPCProfile.IsPlayerPet && !isSummonMovementReserved(enemy) &&
			!enemy.IsScenarioControlled() && onArrival != nil && peerSession.zone.NPCRandom() != nil {
			choice, isSelected := npcSession.SelectTargetTooFar(objectID, owner, actionGeneration, advancedAt)
			if isSelected && choice.Behavior == "nBehavior_Follow" {
				run, isStarted := npcSession.BeginTargetTooFar(zonenpc.TargetTooFarRequest{
					ObjectID: objectID, TargetObjectID: resolvedTargetObjectID, Owner: owner,
					ActionGeneration: actionGeneration, Choice: choice, Now: advancedAt,
				})
				if isStarted {
					follow := &campaignFollowStrafeRun{
						runtime: r, packet: packet.Autonomous(), sessionKey: sessionKey, generation: generation,
						npcSession: npcSession, run: run, profile: profile, onArrival: onArrival,
						timestamp: timestamp + uint64(elapsed/time.Millisecond), movementAt: advancedAt,
					}
					r.registry.sessions[sessionKey] = peerSession
					return follow.startSidestepLocked(peerSession, enemy)
				}
			}
		}
		isReleased := npcSession.ReleaseBlockedPursuit(objectID, owner, actionGeneration, advancedAt.Add(500*time.Millisecond))
		if !isReleased {
			r.registry.mutex.Unlock()
			return nil, nil
		}
		if profile.AbilityName == "NoctGhostCharge" || profile.AbilityName == "NocturnaSpecialDriftCharge" {
			npcSession.ClearChargeProtection(objectID)
		}
		r.registry.sessions[sessionKey] = peerSession
		r.registry.mutex.Unlock()
		if restoreErr != nil {
			return nil, fmt.Errorf("enemyBlockedSpeed: %w", restoreErr)
		}
		if r.logger != nil {
			r.logger.Printf("RakNet NPC pursuit blocked object=%d noun=%q target=%d reason=%q",
				objectID, enemy.Plan.NounName, resolvedTargetObjectID, step.NavigationFallbackReason)
		}
		r.registry.recordDiagnosticDecision(gameplayDiagnosticDecision{
			occurredAt: advancedAt, kind: "npc_pursuit", traceID: packet.TraceID,
			remote: sessionKey, transportGeneration: peerSession.transportGeneration,
			zoneGeneration: generation, objectID: objectID, outcome: "navigation_blocked",
			reason: fmt.Sprintf("target=%d source=%v goal=%v: %s", resolvedTargetObjectID,
				step.Position, targetPosition, step.NavigationFallbackReason),
		})
		if isRetry && isMovementPaused {
			return restorePackets, nil
		}
		packets, stopErr := npcraknet.StopAtPose(objectID, step.Position, enemy.Facing)
		if stopErr != nil {
			return nil, fmt.Errorf("enemyBlockedStop: %w", stopErr)
		}
		return append(packets, restorePackets...), nil
	}
	// Ordinary pursuit publishes 0x41 with a live target ID. Projectile
	// pursuit, fleeing, and pass-through charges retain movement-derived heading.
	if profile.Family != zonenpc.ActionProjectile && profile.AbilityName != "Flee" &&
		profile.AbilityName != "SupportFlee" &&
		profile.AbilityName != "NocturnaSpecialDriftCharge" && profile.AbilityName != "NoctGhostCharge" {
		isFacingCommitted := npcSession.CommitFacing(zonenpc.AttackPlan{
			SourceObjectID: objectID, TargetObjectID: resolvedTargetObjectID,
			ActionGeneration: actionGeneration, SourcePosition: step.Position,
			TargetPosition: facingTargetPosition,
		})
		if !isFacingCommitted {
			r.registry.mutex.Unlock()
			return nil, nil
		}
	}
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()

	nextTimestamp := timestamp +
		uint64(elapsed/time.Millisecond)
	// Enter fixed-point corridor movement once, then update its goal without
	// resetting native locomotion on every waypoint. Native 539810 replaces
	// both goal vectors while preserving the mode installed by 5393D0.
	stepPackets := make([][]byte, 0, 4)
	isBoomerDetour := profile.AbilityName == "BoomerCharge" &&
		(isCorridorActive || zonegeometry.DistanceSquared(step.Waypoint, targetPosition) > profile.Range*profile.Range)
	isCorridorPursuit := step.IsWaypointKnown &&
		(!isSecondaryFamily || profile.AbilityName == "RezMelee" || isDrainerMelee) &&
		(profile.Family != zonenpc.ActionCharge || isBoomerDetour) && profile.AbilityName != "StealthAttack" &&
		profile.AbilityName != "Flee"
	partialGoal := step.Waypoint
	isWaypointChanged := zonegeometry.DistanceSquared(publishedGoal, partialGoal) > 0.0001
	if isCorridorPursuit && profile.Family != zonenpc.ActionCharge && !isSecondaryFamily &&
		!isAttributeDrivenRetreat && !isSpacetimeBlink && movementSpeed > 0 {
		// Build 103 9E9770 looks ahead 0.75 seconds. Keep the next corner
		// as a hard limit so the client cannot cut through a wall.
		delta := step.Waypoint.Sub(step.Position)
		distance := delta.Length()
		lookahead := movementSpeed * 0.75
		if distance > lookahead {
			partialGoal = step.Position.Add(delta.Scale(lookahead / distance))
			isWaypointChanged = zonegeometry.DistanceSquared(publishedGoal, partialGoal) > 1
		}
		isWaypointChanged = isWaypointChanged || timestamp >= lastPublicationTimestamp+1000
	}
	if isCorridorPursuit && !step.IsInRange &&
		(!isCorridorActive || isMovementPaused || isWaypointChanged) {
		if !isCorridorActive || isMovementPaused {
			if isMovementPaused {
				// Preserve combat-entry presentation (including dormant ranged
				// actors' blackboard) before installing the validated waypoint.
				startPackets, startErr := npcraknet.Pursuit(zonenpc.FirstActionPlan{
					ObjectID: objectID, TargetObjectID: resolvedTargetObjectID,
					SourcePosition: step.Position, TargetPosition: targetPosition,
					Profile: profile, IsPursuitNeeded: true,
				})
				if startErr != nil {
					npcSession.ReleaseActionGeneration(objectID, owner, actionGeneration)
					return nil, fmt.Errorf("enemyWaypointEntry: %w", startErr)
				}
				stepPackets = append(stepPackets, startPackets...)
			}
			waypointPackets, waypointErr := npcraknet.PursuitWaypoint(objectID, partialGoal)
			if waypointErr != nil {
				npcSession.ReleaseActionGeneration(objectID, owner, actionGeneration)
				return nil, fmt.Errorf("enemyWaypointStart: %w", waypointErr)
			}
			stepPackets = append(stepPackets, waypointPackets...)
			isCorridorActive = true
		} else {
			// Build 103 can stall at a turn while still accepting goal updates.
			// Bound Invincitron's drift without restarting its mover.
			interval := uint64(campaignPursuitRedirectInterval / time.Millisecond)
			if enemy.Plan.IsCaptain && profile.Family == zonenpc.ActionNomadDrone &&
				timestamp/interval > lastPublicationTimestamp/interval {
				positionPacket, positionErr := npcraknet.Position(objectID, step.Position)
				if positionErr != nil {
					npcSession.ReleaseActionGeneration(objectID, owner, actionGeneration)
					return nil, fmt.Errorf("enemyWaypointPosition: %w", positionErr)
				}
				stepPackets = append(stepPackets, positionPacket)
			}
			waypointPacket, waypointErr := npcraknet.MovementGoalUpdate(objectID, partialGoal)
			if waypointErr != nil {
				npcSession.ReleaseActionGeneration(objectID, owner, actionGeneration)
				return nil, fmt.Errorf("enemyWaypointUpdate: %w", waypointErr)
			}
			stepPackets = append(stepPackets, waypointPacket)
		}
		publishedGoal = partialGoal
		lastPublicationTimestamp = timestamp
	}
	if !isCorridorPursuit && isMovementPaused && !step.IsInRange {
		// A goal-only update cannot restart the stopped native mover. Reissue
		// the complete pursuit command even if the target has not moved.
		var resumePackets [][]byte
		var resumeErr error
		if profile.AbilityName == "SupportFleeFacing" {
			resumePackets, resumeErr = npcraknet.BoundedStrafe(objectID, step.Position, targetPosition,
				resolvedTargetObjectID, facingTargetPosition, profile.Range)
		} else if isSpacetimeBlink {
			resumePackets, resumeErr = npcraknet.PursuitWaypoint(objectID, targetPosition)
		} else {
			resumePackets, resumeErr = npcraknet.Pursuit(zonenpc.FirstActionPlan{
				ObjectID: objectID, TargetObjectID: resolvedTargetObjectID,
				SourcePosition: step.Position, TargetPosition: targetPosition,
				Profile: profile, IsPursuitNeeded: true,
			})
		}
		if resumeErr != nil {
			npcSession.ReleaseActionGeneration(objectID, owner, actionGeneration)
			return nil, fmt.Errorf("enemyPursuitResume: %w", resumeErr)
		}
		stepPackets = append(stepPackets, resumePackets...)
		publishedGoal = targetPosition
		lastPublicationTimestamp = timestamp
		isCorridorActive = false
	}
	sincePublication := timestamp - lastPublicationTimestamp
	redirectInterval := uint64(campaignPursuitRedirectInterval / time.Millisecond)
	isGoalChanged := zonegeometry.DistanceSquared(
		publishedGoal, targetPosition,
	) >= campaignPursuitRedirectDistance*campaignPursuitRedirectDistance
	isRedirectDue := !isCorridorPursuit && isGoalChanged && sincePublication >= redirectInterval
	if step.IsNavigationFallback && isRedirectDue && r.logger != nil {
		r.logger.Printf(
			"RakNet NPC navigation fallback object=%d target=%d position=(%g,%g,%g) goal=(%g,%g,%g) reason=%q",
			objectID, resolvedTargetObjectID,
			step.Position.X, step.Position.Y, step.Position.Z,
			targetPosition.X, targetPosition.Y, targetPosition.Z,
			step.NavigationFallbackReason,
		)
	}
	if isRedirectDue {
		var redirectPackets [][]byte
		var redirectErr error
		if profile.AbilityName == "BoomerCharge" || profile.AbilityName == "VerdanthBasicPicky" ||
			profile.AbilityName == "CryosBasicCharge" {
			// The charge already installed its target and stopping distance.
			// Native 5393D0/539900 reset mover progress on every complete
			// command/reflection. Preserve that progress while following a
			// moving hero: 539810 updates both goals without resetting it.
			var goalPacket []byte
			goalPacket, redirectErr = npcraknet.MovementGoalUpdate(objectID, targetPosition)
			if redirectErr == nil {
				redirectPackets = append(redirectPackets, goalPacket)
			}
		} else if profile.AbilityName == "SupportFleeFacing" {
			redirectPackets, redirectErr = npcraknet.BoundedStrafe(objectID, step.Position, targetPosition,
				resolvedTargetObjectID, facingTargetPosition, profile.Range)
		} else if profile.Family == zonenpc.ActionProjectile {
			redirectPackets, redirectErr = npcraknet.ProjectilePursuitRedirect(
				objectID, step.Position, resolvedTargetObjectID, targetPosition,
				profile.Range,
			)
		} else {
			redirectPackets, redirectErr = npcraknet.PursuitRedirect(
				objectID, step.Position, resolvedTargetObjectID, targetPosition,
				profile.Range,
			)
		}
		if redirectErr != nil {
			npcSession.ReleaseActionGeneration(objectID, owner, actionGeneration)
			return nil, fmt.Errorf("enemyPursuitRedirect: %w", redirectErr)
		}
		stepPackets = append(stepPackets, redirectPackets...)
		publishedGoal = targetPosition
		lastPublicationTimestamp = timestamp
		isCorridorActive = false
	}
	if step.IsInRange {
		var stopPackets [][]byte
		var stopErr error
		switch profile.AbilityName {
		case "NoctGhostCharge", "NocturnaSpecialDriftCharge", "VerdanthBasicPicky", "CryosBasicCharge", "Flee":
			// These moves already run on the client. Finish with the native
			// stop command so the accepted endpoint isn't presented as a teleport.
			stopPacket, marshalErr := raknet.MarshalApplication(raknet.ObjectPlayerMoveMessage{
				ObjectID: objectID, GoalFlags: 0x20, GoalPosition: raknet.Vector3(step.Position),
			})
			stopErr = marshalErr
			if stopErr == nil {
				stopPackets = [][]byte{stopPacket}
			}
		default:
			stopPackets, stopErr = npcraknet.ActionMovementStop(objectID, step.Position, profile)
		}
		if stopErr != nil {
			npcSession.ReleaseActionGeneration(objectID, owner, actionGeneration)
			return nil, fmt.Errorf("enemyPursuitStop: %w", stopErr)
		}
		// Packet preparation runs outside the registry lock. Recheck the
		// original reservation before handing off to a fresh attack producer;
		// an old pursuit must not attach itself to a replacement action.
		r.registry.mutex.RLock()
		latest, isLatestFound := r.registry.sessions[sessionKey]
		isArrivalCurrent := isLatestFound && latest.zone == peerSession.zone &&
			latest.binding.UserID == owner.UserID &&
			latest.isCampaignNPCSourceGenerationActive(generation, objectID, actionGeneration)
		r.registry.mutex.RUnlock()
		if !isArrivalCurrent {
			return nil, nil
		}
		attackPackets, attackErr := onArrival(nextTimestamp)
		if attackErr != nil {
			npcSession.ReleaseActionGeneration(objectID, owner, actionGeneration)
			return nil, fmt.Errorf("enemyPursuitAttack: %w", attackErr)
		}
		// Peer publication uses these exact arrival and cast packets.
		stepPackets = append(stepPackets, stopPackets...)
		return append(stepPackets, attackPackets...), nil
	}
	err = r.scheduleActionCorrection(
		packet, sessionKey, generation, actionGeneration, objectID,
		targetObjectID, nextTimestamp,
		publishedGoal, lastPublicationTimestamp,
		profile, onArrival, advancedAt, false, isCorridorActive, route,
	)
	if err != nil {
		npcSession.ReleaseActionGeneration(objectID, owner, actionGeneration)
		return nil, fmt.Errorf("enemyPursuitReschedule: %w", err)
	}
	return stepPackets, nil
}
