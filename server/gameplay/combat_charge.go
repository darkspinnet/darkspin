package gameplay

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	basenavigation "github.com/darkspinnet/darkspin/server/navigation"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sporenet"
	zone "github.com/darkspinnet/darkspin/server/zone"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

type campaignChargeSchedule struct {
	runtime            campaignNPCActionRuntime
	packet             raknet.Packet
	sessionKey         string
	generation         uint64
	objectID           uint32
	timestamp          uint64
	plan               zonenpc.AttackPlan
	destination        game.Vec3
	isDestinationFound bool
	isLanding          bool
	effects            *campaignChargeEffect
}

func (e campaignChargeSchedule) fail(
	step string, err error,
) ([][]byte, error) {
	e.effects.stop()
	restorePackets, restoreErr := e.restoreMovementState()
	if restoreErr != nil {
		err = errors.Join(err, fmt.Errorf("chargeRestore: %w", restoreErr))
	}
	if len(restorePackets) > 0 {
		e.runtime.registry.mutex.Lock()
		member, isFound := e.runtime.registry.sessions[e.sessionKey]
		if isFound && member.generation == e.generation {
			e.runtime.registry.queueChargePacketsLocked(member.zone, restorePackets)
		}
		e.runtime.registry.mutex.Unlock()
	}
	e.runtime.clearNPCChargeProtection(
		e.sessionKey, e.generation, e.objectID,
	)
	e.runtime.releaseAction(e.sessionKey, e.generation, e.objectID)
	return nil, fmt.Errorf("%s: %w", step, err)
}

func (e campaignChargeSchedule) restoreMovementState() ([][]byte, error) {
	if e.plan.Profile.AbilityName != "BoomerCharge" &&
		e.plan.Profile.AbilityName != "DartingAttack" &&
		e.plan.Profile.AbilityName != "CryosBasicCharge" &&
		e.plan.Profile.AbilityName != "NoctGhostCharge" &&
		e.plan.Profile.AbilityName != "NocturnaSpecialDriftCharge" &&
		e.plan.Profile.AbilityName != "VerdanthBasicPicky" &&
		e.plan.Profile.AbilityName != "ScaldronBoss_ShadowCharge" &&
		e.plan.Profile.AbilityName != "NomadSpecialOneCharge" {
		return nil, nil
	}
	e.runtime.registry.mutex.RLock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !isFound || member.generation != e.generation || member.zone == nil {
		e.runtime.registry.mutex.RUnlock()
		return nil, nil
	}
	enemy, isEnemyFound := member.zone.NPCs().NPC(e.objectID)
	e.runtime.registry.mutex.RUnlock()
	if !isEnemyFound || (e.plan.ActionGeneration != 0 && enemy.ActionGeneration != e.plan.ActionGeneration) {
		return nil, nil
	}
	if e.plan.Profile.AbilityName == "NomadSpecialOneCharge" ||
		e.plan.Profile.AbilityName == "ScaldronBoss_ShadowCharge" ||
		e.plan.Profile.AbilityName == "DartingAttack" ||
		e.plan.Profile.AbilityName == "VerdanthBasicPicky" {
		packets, err := npcraknet.ChargeMovementSpeed(
			e.objectID, zonenpc.EffectiveMovementSpeedBuff(enemy.Plan),
		)
		if err != nil {
			return nil, fmt.Errorf("nomadSpeedRestore: %w", err)
		}
		return packets, nil
	}
	packets, err := npcraknet.ChargeMovementState(
		e.objectID, zonenpc.EffectiveMovementSpeedBuff(enemy.Plan), e.plan.Profile.StealthType, false,
	)
	if err != nil {
		return nil, fmt.Errorf("chargeMovementRestore: %w", err)
	}
	return packets, nil
}

type campaignGhostProtectionExpiryStep struct {
	runtime    campaignNPCActionRuntime
	sessionKey string
	generation uint64
	objectID   uint32
	expiresAt  time.Time
}

func (e campaignGhostProtectionExpiryStep) produce() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	if isFound && peerSession.generation == e.generation && peerSession.zone != nil {
		peerSession.zone.NPCs().ExpireChargeProtection(e.objectID, e.expiresAt)
	}
	e.runtime.registry.mutex.RUnlock()
	return nil, nil
}

func (e campaignChargeSchedule) move() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	if isFound && e.plan.Profile.AbilityName == "VerdanthBasicPicky" &&
		peerSession.isCampaignNPCSourceGenerationActive(e.generation, e.objectID, e.plan.ActionGeneration) {
		source, isSourceFound := peerSession.zone.NPCs().NPC(e.objectID)
		target, isTargetFound := peerSession.campaignNPCTarget(e.generation, e.plan.TargetObjectID)
		if !isSourceFound || !isTargetFound || target.HitPoint <= 0 || !source.IsGambitTargetAllowed(target.ObjectID, e.runtime.now()) {
			e.runtime.registry.mutex.RUnlock()
			e.effects.stop()
			e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.objectID, e.plan.ActionGeneration)
			return nil, nil
		}
	}
	isCurrent := isFound && peerSession.isCampaignNPCAttackActiveAt(
		e.generation, e.objectID, e.plan.TargetObjectID, e.runtime.now(),
	)
	isCurrent = isCurrent && peerSession.isCampaignNPCSourceGenerationActive(
		e.generation, e.objectID, e.plan.ActionGeneration,
	)
	if !isCurrent {
		e.runtime.registry.mutex.RUnlock()
		e.effects.stop()
		if e.isLanding {
			packets, err := e.restoreMovementState()
			if err != nil {
				return e.fail("nomadLandingCancelRestore", err)
			}
			e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.objectID, e.plan.ActionGeneration)
			return packets, nil
		}
		// A stun, sleep, fear or lost target ends the charge without a successor.
		// Release this exact action, or idle recovery skips the enemy for good.
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.objectID, e.plan.ActionGeneration)
		return nil, nil
	}
	enemy, isEnemyFound := peerSession.zone.NPCs().NPC(e.objectID)
	target, isTargetFound := peerSession.campaignNPCTarget(
		e.generation, e.plan.TargetObjectID,
	)
	e.runtime.registry.mutex.RUnlock()
	if !isEnemyFound || !isTargetFound {
		e.effects.stop()
		if e.isLanding && isEnemyFound {
			packets, err := e.restoreMovementState()
			if err != nil {
				return e.fail("nomadLandingRestore", err)
			}
			e.runtime.releaseAction(e.sessionKey, e.generation, e.objectID)
			return packets, nil
		}
		e.runtime.releaseAction(e.sessionKey, e.generation, e.objectID)
		return nil, nil
	}
	if e.plan.Profile.AbilityName == "BoomerCharge" && !e.payBoomerChargeCooldown() {
		e.effects.stop()
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.objectID, e.plan.ActionGeneration)
		return nil, nil
	}
	movementProfile := e.plan.Profile
	movementProfile.Range = movementProfile.ForcedMovementStopDistance
	if movementProfile.AbilityName == "NomadSpecialOneCharge" && !e.isLanding {
		// The authored charge approaches to distanceBeforeLanding=4 before
		// playing the land animation and closing the remaining gap.
		movementProfile.Range = 4
	}
	movementProfile.MovementSpeed *= 1 + movementProfile.MovementSpeedBuff
	movementProfile.MovementSpeed += movementProfile.ForcedMovementSpeed
	if movementProfile.AbilityName == "BoomerCharge" ||
		movementProfile.AbilityName == "DartingAttack" ||
		movementProfile.AbilityName == "NomadSpecialOneCharge" ||
		movementProfile.AbilityName == "VerdanthBasicPicky" ||
		movementProfile.AbilityName == "CryosBasicCharge" ||
		movementProfile.AbilityName == "NocturnaSpecialDriftCharge" {
		// These charge scripts add speedIncrease to attribute 48, which native
		// locomotion applies as a multiplier, not as flat world units/second.
		// Build-103 chunks657/574 apply the same contract to Cryos Rush.
		baseSpeed := enemy.Plan.NPCProfile.BaseCombatSpeed
		if baseSpeed <= 0 {
			baseSpeed = 3
			if movementProfile.AbilityName == "NomadSpecialOneCharge" {
				baseSpeed = 4
			} else if movementProfile.AbilityName == "VerdanthBasicPicky" {
				baseSpeed = 4.5
			} else if movementProfile.AbilityName == "DartingAttack" {
				baseSpeed = e.plan.Profile.MovementSpeed / max(0.05, 1+zonenpc.EffectiveMovementSpeedBuff(enemy.Plan))
			} else if movementProfile.AbilityName == "CryosBasicCharge" {
				baseSpeed = e.plan.Profile.MovementSpeed
			} else if movementProfile.AbilityName == "NocturnaSpecialDriftCharge" {
				baseSpeed = 5
			}
		}
		movementProfile.MovementSpeed = baseSpeed *
			(1 + zonenpc.EffectiveMovementSpeedBuff(enemy.Plan) + movementProfile.ForcedMovementSpeed)
	}
	isGhostCharge := movementProfile.AbilityName == "NoctGhostCharge"
	isProtectedCharge := isGhostCharge || movementProfile.AbilityName == "NocturnaSpecialDriftCharge"
	ghostMovementBuff := float32(0)
	if isGhostCharge {
		// Chunk 342 adds rank 40/60/80 to attribute 48 after the class
		// baseline cap. The final LabsTuning table has no cap for this stat.
		baseBuff := zonenpc.EffectiveMovementSpeedBuff(enemy.Plan)
		ghostMovementBuff = baseBuff + e.plan.Profile.MovementSpeedBuff
		baseSpeed := enemy.Plan.NPCProfile.BaseCombatSpeed
		if baseSpeed <= 0 && 1+baseBuff > 0 {
			baseSpeed = e.plan.Profile.MovementSpeed / (1 + baseBuff)
		}
		// Build 103 advanced about 0.8 m in three frames despite attribute 48 being +60.
		movementProfile.MovementSpeed = min(baseSpeed*(1+ghostMovementBuff), 16)
	} else if isProtectedCharge {
		// The Drifter advanced about 0.7 m in two frames before the position correction.
		movementProfile.MovementSpeed = min(movementProfile.MovementSpeed, 20)
	}
	if isProtectedCharge {
		expiresAt := e.runtime.now().Add(8 * time.Second)
		err := peerSession.zone.NPCs().ApplyChargeProtection(
			e.objectID, expiresAt,
		)
		if err != nil {
			return e.fail("enemyGhostProtection", err)
		}
		expiry := campaignGhostProtectionExpiryStep{
			runtime: e.runtime, sessionKey: e.sessionKey,
			generation: e.generation, objectID: e.objectID,
			expiresAt: expiresAt,
		}
		cancel, scheduleErr := scheduleNPCProducers(e.runtime.registry, e.packet,
			[]raknet.ScheduledPacketProducer{{
				Delay: 8 * time.Second, Produce: expiry.produce,
			}},
		)
		if scheduleErr == nil && cancel == nil {
			scheduleErr = errors.New("nil cancellation")
		}
		if scheduleErr != nil {
			peerSession.zone.NPCs().ClearChargeProtection(e.objectID)
			return e.fail("enemyGhostProtectionSchedule", scheduleErr)
		}
	}
	action := zonenpc.FirstActionPlan{}
	var err error
	if isGhostCharge || movementProfile.AbilityName == "NocturnaSpecialDriftCharge" {
		if !e.isDestinationFound {
			return e.followup(e.timestamp + uint64(e.plan.Profile.HitDelay/time.Millisecond))
		}
		action = zonenpc.FirstActionPlan{
			ObjectID: enemy.Plan.ObjectID, TargetObjectID: target.ObjectID,
			SourcePosition: enemy.Plan.Position, TargetPosition: e.destination,
			Profile:         movementProfile,
			IsPursuitNeeded: isGhostCharge || zonegeometry.Distance(enemy.Plan.Position, e.destination) > movementProfile.Range,
		}
	} else if isTemplateContactCharge(movementProfile.AbilityName) {
		movementProfile.Range = 2 * max(
			enemy.Plan.NPCProfile.FootprintRadius, float32(0),
		)
		action = zonenpc.FirstActionPlan{
			ObjectID: enemy.Plan.ObjectID, TargetObjectID: target.ObjectID,
			SourcePosition: enemy.Plan.Position, TargetPosition: target.Position,
			Profile: movementProfile,
			IsPursuitNeeded: zonegeometry.Distance(
				enemy.Plan.Position, target.Position,
			) > movementProfile.Range,
		}
	} else {
		action, err = campaignNPCActionWithProfile(
			enemy.Plan, target.ObjectID, target.Position, movementProfile,
			target.ActorFootprintRadius,
		)
	}
	if err != nil {
		if isGhostCharge {
			peerSession.zone.NPCs().ClearChargeProtection(e.objectID)
		}
		return e.fail("enemyChargeMovePlan", err)
	}
	movementTimestamp := e.timestamp + uint64(e.plan.Profile.HitDelay/time.Millisecond)
	if e.isLanding {
		movementTimestamp = e.timestamp
	}
	if !action.IsPursuitNeeded {
		if movementProfile.AbilityName == "NomadSpecialOneCharge" && !e.isLanding {
			return e.land(movementTimestamp)
		}
		return e.followup(movementTimestamp)
	}
	packets, err := npcraknet.Pursuit(action)
	if err != nil {
		if isGhostCharge {
			peerSession.zone.NPCs().ClearChargeProtection(e.objectID)
		}
		return e.fail("enemyChargeMoveMarshal", err)
	}
	if movementProfile.AbilityName == "NomadSpecialOneCharge" ||
		movementProfile.AbilityName == "DartingAttack" ||
		movementProfile.AbilityName == "VerdanthBasicPicky" {
		// These scripts add their ranked speed to MovementSpeedBuff during the approach.
		statePackets, stateErr := npcraknet.ChargeMovementSpeed(
			e.objectID, zonenpc.EffectiveMovementSpeedBuff(enemy.Plan)+
				movementProfile.ForcedMovementSpeed,
		)
		if stateErr != nil {
			return e.fail("nomadSpeedMarshal", stateErr)
		}
		packets = append(statePackets, packets...)
	}
	if movementProfile.AbilityName == "NocturnaSpecialDriftCharge" ||
		movementProfile.AbilityName == "NoctGhostCharge" ||
		movementProfile.AbilityName == "CryosBasicCharge" ||
		movementProfile.AbilityName == "BoomerCharge" {
		movementSpeedBuff := zonenpc.EffectiveMovementSpeedBuff(enemy.Plan) +
			movementProfile.ForcedMovementSpeed
		if isGhostCharge {
			movementSpeedBuff = ghostMovementBuff
		}
		statePackets, stateErr := npcraknet.ChargeMovementState(
			e.objectID, movementSpeedBuff, 0, true,
		)
		if stateErr != nil {
			return e.fail("enemyDriftMovementState", stateErr)
		}
		packets = append(statePackets, packets...)
	}
	if movementProfile.AbilityName == "ScaldronBoss_ShadowCharge" {
		// Abilities/0xF6F64C82.lua adds MovementSpeedBuff=30 around
		// MoveTowardObject. The server already simulates that multiplier;
		// the native mover must receive it before the pursuit command.
		speedPackets, speedErr := npcraknet.ChargeMovementSpeed(
			e.objectID, zonenpc.EffectiveMovementSpeedBuff(enemy.Plan)+e.plan.Profile.MovementSpeedBuff,
		)
		if speedErr != nil {
			return e.fail("shadowChargeSpeed", speedErr)
		}
		packets = append(speedPackets, packets...)
	}
	if e.isLanding && movementProfile.AbilityName == "NomadSpecialOneCharge" {
		err = e.scheduleNomadLanding(action)
	} else if movementProfile.AbilityName == "VerdanthBasicPicky" {
		err = e.runtime.pursuit.scheduleTarget(e.packet, e.sessionKey, e.generation, e.objectID,
			e.plan.TargetObjectID, movementTimestamp, action.TargetPosition, action.Profile, e.arrive)
	} else {
		err = e.runtime.pursuit.schedule(e.packet, e.sessionKey, e.generation, e.objectID,
			movementTimestamp, action.TargetPosition, action.Profile, e.arrive)
	}
	if err != nil {
		if isGhostCharge {
			peerSession.zone.NPCs().ClearChargeProtection(e.objectID)
		}
		return e.fail("enemyChargeMoveSchedule", err)
	}
	if e.isLanding || e.plan.Profile.LoopAnimationName == "" {
		return packets, nil
	}
	loopPacket, err := npcraknet.AnimationState(
		e.objectID, e.plan.Profile.LoopAnimationName,
		movementTimestamp,
	)
	if err != nil {
		e.runtime.logger.Printf(
			"RakNet campaign NPC charge loop presentation omitted object=%d: %v",
			e.objectID, err,
		)
		return packets, nil
	}
	// Set locomotion first so its default pose cannot replace the charge loop.
	return append(packets, loopPacket), nil
}

func (e campaignChargeSchedule) arrive(timestamp uint64) ([][]byte, error) {
	if e.plan.Profile.AbilityName == "NomadSpecialOneCharge" && !e.isLanding {
		return e.land(timestamp)
	}
	return e.followup(timestamp)
}

func (e campaignChargeSchedule) land(timestamp uint64) ([][]byte, error) {
	landing := e
	landing.timestamp = timestamp
	landing.isLanding = true
	landingPackets, err := landing.move()
	if err != nil {
		return nil, fmt.Errorf("nomadLandingMove: %w", err)
	}
	animationPacket, err := npcraknet.ChargeRelax(
		e.objectID, e.plan.Profile.EndAnimationName, timestamp,
	)
	if err != nil {
		e.runtime.logger.Printf(
			"RakNet campaign NPC nomad landing presentation omitted object=%d: %v",
			e.objectID, err,
		)
		return landingPackets, nil
	}
	return append([][]byte{animationPacket}, landingPackets...), nil
}

func chargeCancelSpeed(
	objectID uint32, enemy zonenpc.Snapshot, profile zonenpc.ActionProfile,
) ([][]byte, error) {
	if profile.AbilityName == "NoctGhostCharge" ||
		profile.AbilityName == "CryosBasicCharge" ||
		profile.AbilityName == "NocturnaSpecialDriftCharge" || profile.AbilityName == "BoomerCharge" {
		packets, err := npcraknet.ChargeMovementState(
			objectID, zonenpc.EffectiveMovementSpeedBuff(enemy.Plan), profile.StealthType, false,
		)
		if err != nil {
			return nil, fmt.Errorf("chargeCancelState: %w", err)
		}
		return packets, nil
	}
	if profile.AbilityName != "NomadSpecialOneCharge" &&
		profile.AbilityName != "ScaldronBoss_ShadowCharge" &&
		profile.AbilityName != "DartingAttack" &&
		profile.AbilityName != "VerdanthBasicPicky" {
		return nil, nil
	}
	packets, err := npcraknet.ChargeMovementSpeed(
		objectID, zonenpc.EffectiveMovementSpeedBuff(enemy.Plan),
	)
	if err != nil {
		return nil, fmt.Errorf("nomadCancelSpeed: %w", err)
	}
	return packets, nil
}

func isTemplateContactCharge(abilityName string) bool {
	return abilityName == "DartingAttack" || abilityName == "CryosBasicCharge" ||
		abilityName == "ScaldronBoss_ShadowCharge"
}

func noctGhostChargeDestination(
	source game.Vec3, target game.Vec3,
	sourceFootprintRadius float32, targetFootprintRadius float32,
) game.Vec3 {
	deltaX := target.X - source.X
	deltaY := target.Y - source.Y
	deltaZ := target.Z - source.Z
	centerDistance := float32(math.Sqrt(float64(
		deltaX*deltaX + deltaY*deltaY + deltaZ*deltaZ,
	)))
	if centerDistance <= 0 || sourceFootprintRadius < 0 ||
		targetFootprintRadius < 0 {
		return target
	}
	surfaceDistance := max(
		float32(0), centerDistance-sourceFootprintRadius-targetFootprintRadius,
	)
	travelDistance := surfaceDistance + 2*targetFootprintRadius +
		5*sourceFootprintRadius
	scale := travelDistance / centerDistance
	return game.Vec3{
		X: source.X + deltaX*scale,
		Y: source.Y + deltaY*scale,
		Z: source.Z + deltaZ*scale,
	}
}

func noctGhostChargeMovementDestination(
	mesh *basenavigation.Mesh, enemy zonenpc.Snapshot, target game.Vec3, targetFootprintRadius float32,
) (game.Vec3, bool, error) {
	source := enemy.Plan.Position
	desired := noctGhostChargeDestination(
		source, target, enemy.Plan.ActorFootprintRadius(), targetFootprintRadius,
	)
	radius := enemy.NavigationRadius()
	if mesh != nil {
		layer, isFound := mesh.ActorLayer(radius, enemy.Navigation)
		if !isFound {
			return source, false, nil
		}
		delta := desired.Sub(source)
		length := float32(math.Hypot(float64(delta.X), float64(delta.Y)))
		// A straight charge can cross terrain seams even when the pathfinder chooses a bend.
		probe, err := mesh.Probe(basenavigation.Vec3(source), basenavigation.Vec3(delta), length, layer)
		if err == nil {
			return game.Vec3(probe.Position), probe.Distance > 0.1, nil
		}
		if !errors.Is(err, basenavigation.ErrProjectionUnavailable) {
			return source, false, fmt.Errorf("chargeProbe: %w", err)
		}
	}
	destination, isDestinationFound, err := navigationClippedMovementDestination(
		mesh, source, desired, radius, enemy.Navigation,
	)
	if err != nil {
		return game.Vec3{}, false, fmt.Errorf("ghostDestinationClip: %w", err)
	}
	return destination, isDestinationFound, nil
}

func navigationClippedMovementDestination(
	mesh *basenavigation.Mesh, source game.Vec3, desired game.Vec3,
	footprintRadius float32, actors ...basenavigation.ActorNavigation,
) (game.Vec3, bool, error) {
	if mesh == nil {
		return desired, true, nil
	}
	destination, isFound, err := zoneaction.NPCDirectMovementDestination(
		mesh, source, desired, footprintRadius, actors...,
	)
	if err != nil {
		return game.Vec3{}, false, fmt.Errorf("chargeDirect: %w", err)
	}
	if isFound {
		return destination, true, nil
	}
	minimumPortion := float32(0)
	maximumPortion := float32(1)
	delta := desired.Sub(source)
	destination = source
	for range 12 {
		portion := (minimumPortion + maximumPortion) * 0.5
		candidate := source.Add(delta.Scale(portion))
		projected, isProjected, projectionErr :=
			zoneaction.NPCDirectMovementDestination(
				mesh, source, candidate, footprintRadius, actors...,
			)
		if projectionErr != nil {
			return game.Vec3{}, false,
				fmt.Errorf("chargeProjection: %w", projectionErr)
		}
		if !isProjected {
			maximumPortion = portion
			continue
		}
		destination = projected
		minimumPortion = portion
	}
	return destination, zonegeometry.Distance(source, destination) > 0.1, nil
}

func (e campaignChargeSchedule) followup(timestamp uint64) ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && member.isCampaignNPCSourceGenerationActive(
		e.generation, e.objectID, e.plan.ActionGeneration,
	)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		e.effects.stop()
		return nil, nil
	}
	if e.plan.Profile.AbilityName == "BoomerCharge" {
		return e.finishBoomerCharge(timestamp)
	}
	e.effects.finishAfter(e.plan.Profile.EndAnimationDelay)
	var restoredStatePackets [][]byte
	if e.plan.Profile.AbilityName == "NocturnaSpecialDriftCharge" ||
		e.plan.Profile.AbilityName == "DartingAttack" ||
		e.plan.Profile.AbilityName == "CryosBasicCharge" ||
		e.plan.Profile.AbilityName == "NoctGhostCharge" ||
		e.plan.Profile.AbilityName == "ScaldronBoss_ShadowCharge" ||
		e.plan.Profile.AbilityName == "NomadSpecialOneCharge" {
		var stateErr error
		restoredStatePackets, stateErr = e.restoreMovementState()
		if stateErr != nil {
			return e.fail("enemyDriftRestoreState", stateErr)
		}
	}
	if e.plan.Profile.AbilityName == "VerdanthBasicPicky" {
		return e.runtime.produceVerdanthBasicPickyLanding(
			e.packet, e.sessionKey, e.generation, e.objectID, timestamp, e.plan,
		)
	}
	if isTemplateContactCharge(e.plan.Profile.AbilityName) {
		contactPackets, contactErr := e.runtime.produceChargeContactHit(
			e.packet, e.sessionKey, e.generation, e.objectID, timestamp, e.plan,
		)
		if contactErr != nil {
			e.effects.stop()
			return nil, fmt.Errorf("chargeContact: %w", contactErr)
		}
		return append(restoredStatePackets, contactPackets...), nil
	}
	var relaxPacket []byte
	var err error
	if e.plan.Profile.AbilityName != "NomadSpecialOneCharge" {
		relaxPacket, err = npcraknet.ChargeRelax(
			e.objectID, e.plan.Profile.EndAnimationName, timestamp,
		)
		if err != nil {
			e.runtime.logger.Printf(
				"RakNet campaign NPC charge relax presentation omitted object=%d: %v",
				e.objectID, err,
			)
			relaxPacket = nil
		}
	}
	followupTimestamp := timestamp +
		uint64(e.plan.Profile.EndAnimationDelay/time.Millisecond)
	var followupPackets [][]byte
	switch e.plan.Profile.AbilityName {
	case "NomadSpecialOneCharge":
		followupPackets, err = e.runtime.produceNomadChargeAttack(
			e.packet, e.sessionKey, e.generation, e.objectID, followupTimestamp,
		)
	case "NocturnaSpecialDriftCharge":
		followupPackets, err = e.runtime.produceChargeSegmentCollision(
			e.packet, e.sessionKey, e.generation, e.objectID, timestamp, e.plan,
		)
	case "NoctGhostCharge":
		followupPackets, err = e.runtime.produceChargeSegmentCollision(
			e.packet, e.sessionKey, e.generation, e.objectID, timestamp, e.plan,
		)
	default:
		err = fmt.Errorf("unsupported ability %q", e.plan.Profile.AbilityName)
	}
	if err != nil {
		return e.fail("enemyChargeFollowup", err)
	}
	if e.plan.Profile.AbilityName == "NoctGhostCharge" {
		followupPackets = append(restoredStatePackets, followupPackets...)
		cleanupPackets, cleanupErr := e.runtime.finishNoctGhostCharge(
			e.sessionKey, e.generation, e.objectID, e.plan,
		)
		if cleanupErr != nil {
			e.runtime.logger.Printf(
				"RakNet campaign NPC ghost charge cleanup presentation omitted object=%d: %v",
				e.objectID, cleanupErr,
			)
		}
		followupPackets = append(followupPackets, cleanupPackets...)
		if relaxPacket != nil {
			followupPackets = append(followupPackets, relaxPacket)
		}
		return followupPackets, nil
	}
	if e.plan.Profile.AbilityName == "NocturnaSpecialDriftCharge" {
		e.runtime.clearNPCChargeProtection(e.sessionKey, e.generation, e.objectID)
		if relaxPacket != nil {
			followupPackets = append(followupPackets, relaxPacket)
		}
		return append(followupPackets, restoredStatePackets...), nil
	}
	if e.plan.Profile.AbilityName == "NomadSpecialOneCharge" {
		return append(restoredStatePackets, followupPackets...), nil
	}
	if relaxPacket == nil {
		return followupPackets, nil
	}
	return append([][]byte{relaxPacket}, followupPackets...), nil
}

func (r campaignNPCActionRuntime) clearNPCChargeProtection(
	sessionKey string, generation uint64, objectID uint32,
) {
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	if isFound && peerSession.generation == generation && peerSession.zone != nil {
		peerSession.zone.NPCs().ClearChargeProtection(objectID)
	}
	r.registry.mutex.RUnlock()
}

func (r campaignNPCActionRuntime) finishNoctGhostCharge(
	sessionKey string, generation uint64, objectID uint32,
	chargePlan zonenpc.AttackPlan,
) ([][]byte, error) {
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		peerSession.zone != nil
	if !isCurrent {
		r.registry.mutex.RUnlock()
		return nil, nil
	}
	enemy, isEnemyFound := peerSession.zone.NPCs().NPC(objectID)
	r.registry.mutex.RUnlock()
	if !isEnemyFound || enemy.IsDefeated {
		return nil, nil
	}
	position, isProjected, err := zoneaction.NPCProjectPosition(
		peerSession.zone.Navigation(), enemy.Plan.Position,
		enemy.NavigationRadius(), enemy.Navigation,
	)
	if err != nil {
		peerSession.zone.NPCs().ClearChargeProtection(objectID)
		return nil, fmt.Errorf("ghostProject: %w", err)
	}
	if !isProjected {
		position = enemy.Plan.Position
	}
	facing := enemy.Facing.Scale(-1)
	if facing.Length() <= 0 {
		facing = chargePlan.SourcePosition.Sub(position)
	}
	if facing.Length() <= 0 {
		peerSession.zone.NPCs().ClearChargeProtection(objectID)
		return nil, errors.New("ghost facing unavailable")
	}
	err = peerSession.zone.NPCs().SetPosition(objectID, position)
	if err != nil {
		peerSession.zone.NPCs().ClearChargeProtection(objectID)
		return nil, fmt.Errorf("ghostPosition: %w", err)
	}
	err = peerSession.zone.NPCs().FacePosition(objectID, position.Add(facing))
	if err != nil {
		peerSession.zone.NPCs().ClearChargeProtection(objectID)
		return nil, fmt.Errorf("ghostFacing: %w", err)
	}
	peerSession.zone.NPCs().ClearChargeProtection(objectID)
	packets, err := npcraknet.ChargeCleanup(objectID, position, facing)
	if err != nil {
		return nil, fmt.Errorf("ghostMarshal: %w", err)
	}
	return packets, nil
}

type campaignEnemyChargeNextStep struct {
	runtime          campaignNPCActionRuntime
	packet           raknet.Packet
	sessionKey       string
	generation       uint64
	actionGeneration uint64
	objectID         uint32
	timestamp        uint64
}

func (e campaignEnemyChargeNextStep) resume(timestamp uint64) ([][]byte, error) {
	packets, err := e.runtime.produceEnemyCharge(
		e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
	)
	if err != nil {
		e.runtime.releaseAction(e.sessionKey, e.generation, e.objectID)
		return nil, fmt.Errorf("enemyChargeResume: %w", err)
	}
	return packets, nil
}

func (e campaignEnemyChargeNextStep) produce() ([][]byte, error) {
	if e.actionGeneration != 0 {
		e.runtime.registry.mutex.RLock()
		member, isFound := e.runtime.registry.sessions[e.sessionKey]
		isCurrent := isFound && member.isCampaignNPCSourceGenerationActive(e.generation, e.objectID, e.actionGeneration)
		e.runtime.registry.mutex.RUnlock()
		if !isCurrent || e.runtime.finishScenarioNPCManualAction(e.sessionKey, e.generation, e.objectID, e.actionGeneration) {
			return nil, nil
		}
	}
	packets, err := e.runtime.produceEnemyCharge(
		e.packet, e.sessionKey, e.generation, e.objectID, e.timestamp,
	)
	if err != nil {
		e.runtime.releaseAction(e.sessionKey, e.generation, e.objectID)
		return nil, fmt.Errorf("enemyChargeNext: %w", err)
	}
	return packets, nil
}

func (r campaignNPCActionRuntime) produceChargeContactHit(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64, chargePlan zonenpc.AttackPlan,
) ([][]byte, error) {
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceActive(
		generation, objectID,
	)
	readyTimestamp := peerSession.campaignNPCChargeReadiness[objectID]
	var source zonenpc.Snapshot
	if isCurrent {
		source, isCurrent = peerSession.zone.NPCs().NPC(objectID)
	}
	r.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	hitProfile := chargePlan.Profile
	hitProfile.Family = zonenpc.ActionMelee
	hitProfile.Range = hitProfile.ForcedMovementStopDistance
	if isTemplateContactCharge(hitProfile.AbilityName) {
		// AdjustedPursuitRange(2.5) is exactly the authored surface hit gap of 2.
		hitProfile.Range = 2.5
	}
	hitProfile.HitDelay = 0
	hitProfile.ReleaseDelay = 0
	request := campaignNPCAttackRequest{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, timestamp: timestamp,
		kind: campaignNPCAttackMelee,
	}
	hitPlan := chargePlan
	hitPlan.Profile = hitProfile
	schedule := campaignNPCAttackSchedule{request: request, plan: hitPlan}
	packets, err := schedule.hit()
	if err != nil {
		return nil, fmt.Errorf("enemyDartingHit: %w", err)
	}
	if chargePlan.Profile.AbilityName == "ScaldronBoss_ShadowCharge" {
		next := campaignNPCFirstActionStep{
			runtime: r, packet: packet, sessionKey: sessionKey, generation: generation,
			objectID: objectID, actionGeneration: chargePlan.ActionGeneration, timestamp: timestamp,
		}
		nextPackets, nextErr := next.produce()
		if nextErr != nil {
			return nil, fmt.Errorf("chargeNext: %w", nextErr)
		}
		return append(packets, nextPackets...), nil
	}
	nextTimestamp := max(timestamp, readyTimestamp)
	isDarting := chargePlan.Profile.AbilityName == "DartingAttack"
	if isDarting {
		stopPackets, stopErr := npcraknet.StopAtPose(objectID, source.Plan.Position, source.Facing)
		if stopErr != nil {
			return nil, fmt.Errorf("dartingStop: %w", stopErr)
		}
		packets = append(packets, stopPackets...)
		nextTimestamp = timestamp + 250
	}
	if chargePlan.Profile.AbilityName == "CryosBasicCharge" {
		relaxPacket, relaxErr := npcraknet.ChargeRelax(
			objectID, chargePlan.Profile.EndAnimationName, timestamp,
		)
		if relaxErr != nil {
			return nil, fmt.Errorf("enemyChargeContactRelax: %w", relaxErr)
		}
		packets = append(packets, relaxPacket)
		// Build 103 chunk 657 inherits template 574's delayAfterHit, independent of relaxAnimTime.
		nextTimestamp = timestamp + 250
	}
	if !isDarting && r.finishScenarioNPCManualAction(sessionKey, generation, objectID,
		chargePlan.ActionGeneration) {
		return packets, nil
	}
	next := campaignEnemyChargeNextStep{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, actionGeneration: chargePlan.ActionGeneration,
		objectID: objectID, timestamp: nextTimestamp,
	}
	cancel, err := scheduleNPCProducers(r.registry, packet, []raknet.ScheduledPacketProducer{{
		Delay:   time.Duration(nextTimestamp-timestamp) * time.Millisecond,
		Produce: next.produce,
	}})
	if err == nil && cancel == nil {
		err = errors.New("nil cancellation")
	}
	if err != nil {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, fmt.Errorf("enemyChargeContactNextSchedule: %w", err)
	}
	return packets, nil
}

func campaignChargeSegmentTargets(
	targets []zone.NPCTarget, start game.Vec3, end game.Vec3,
	triggerRadius float32,
) []zone.NPCTarget {
	if triggerRadius <= 0 {
		return nil
	}
	result := make([]zone.NPCTarget, 0, len(targets))
	for _, target := range targets {
		if target.ObjectID == 0 || target.HitPoint <= 0 ||
			!zonegeometry.SegmentIntersectsSphere(
				start, end, target.Position,
				triggerRadius+target.ActorFootprintRadius,
			) {
			continue
		}
		result = append(result, target)
	}
	return result
}

type campaignNocturnaDriftNextSchedule struct {
	runtime          campaignNPCActionRuntime
	packet           raknet.Packet
	sessionKey       string
	generation       uint64
	actionGeneration uint64
	objectID         uint32
	timestamp        uint64
}

func (e campaignNocturnaDriftNextSchedule) produce() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && member.isCampaignNPCSourceGenerationActive(
		e.generation, e.objectID, e.actionGeneration,
	)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	if e.runtime.finishScenarioNPCManualAction(e.sessionKey, e.generation,
		e.objectID, e.actionGeneration) {
		return nil, nil
	}
	return e.runtime.produceEnemyCharge(
		e.packet, e.sessionKey, e.generation, e.objectID, e.timestamp,
	)
}

func (r campaignNPCActionRuntime) produceChargeSegmentCollision(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64, chargePlan zonenpc.AttackPlan,
) ([][]byte, error) {
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceActive(generation, objectID)
	if !isCurrent {
		r.registry.mutex.RUnlock()
		return nil, nil
	}
	enemy, isEnemyFound := peerSession.zone.NPCs().NPC(objectID)
	readyTimestamp := peerSession.campaignNPCChargeReadiness[objectID]
	r.registry.mutex.RUnlock()
	if !isEnemyFound {
		return nil, nil
	}
	profile, isProfileFound := zonenpc.ActionProfileForPlan(enemy.Plan)
	if !isProfileFound ||
		(profile.AbilityName != "NocturnaSpecialDriftCharge" &&
			profile.AbilityName != "NoctGhostCharge") {
		return nil, nil
	}
	nextTimestamp := max(
		readyTimestamp,
		timestamp+uint64(profile.EndAnimationDelay/time.Millisecond),
	)
	if profile.AbilityName == "NoctGhostCharge" {
		// The phase can choose its independent pose after charge recovery.
		nextTimestamp = timestamp + uint64(profile.EndAnimationDelay/time.Millisecond)
	}
	nextDelay := time.Duration(nextTimestamp-timestamp) * time.Millisecond
	next := campaignNocturnaDriftNextSchedule{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, timestamp: nextTimestamp,
		actionGeneration: chargePlan.ActionGeneration,
	}
	poseEnd := campaignChargePoseEnd{
		runtime: r, sessionKey: sessionKey, generation: generation,
		objectID: objectID, actionGeneration: chargePlan.ActionGeneration,
		readyTimestamp: readyTimestamp,
		timestamp:      timestamp + uint64(profile.EndAnimationDelay/time.Millisecond),
	}
	cancel, err := scheduleNPCProducers(r.registry, packet, []raknet.ScheduledPacketProducer{
		{Delay: profile.EndAnimationDelay, Produce: poseEnd.produce},
		{Delay: nextDelay, Produce: next.produce},
	})
	if err == nil && cancel == nil {
		err = errors.New("nil cancellation")
	}
	if err != nil {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, fmt.Errorf("enemyDriftNextSchedule: %w", err)
	}
	r.registry.mutex.Lock()
	peerSession, isFound = r.registry.sessions[sessionKey]
	isCurrent = isFound && peerSession.isCampaignNPCAttackGenerationActiveAt(
		generation, objectID, chargePlan.TargetObjectID, chargePlan.ActionGeneration, r.now(),
	)
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	enemy, isEnemyFound = peerSession.zone.NPCs().NPC(objectID)
	if !isEnemyFound || peerSession.zone.NPCRandom() == nil {
		r.registry.mutex.Unlock()
		cancel()
		if !isEnemyFound {
			return nil, nil
		}
		return nil, errors.New("enemy drift random unavailable")
	}
	var packets [][]byte
	if profile.AbilityName == "NocturnaSpecialDriftCharge" && nextDelay > profile.EndAnimationDelay {
		var isWindowSet bool
		packets, isWindowSet, err = prepareNPCIdleWindow(peerSession.zone.NPCs(), enemy,
			r.now(), profile.EndAnimationDelay, nextDelay)
		if err != nil || !isWindowSet {
			r.registry.mutex.Unlock()
			cancel()
			if err != nil {
				return nil, fmt.Errorf("driftCooldownWander: %w", err)
			}
			return nil, nil
		}
	}
	targets := campaignChargeSegmentTargets(
		peerSession.zone.LiveNPCTargets(), chargePlan.SourcePosition,
		enemy.Plan.Position, enemy.Plan.ActorFootprintRadius(),
	)
	modifierPlan := make([]zonenpc.AttackPlan, 0, len(targets))
	statDelta := sporenet.PlayerStatDelta{}
	drifterHealing := float32(0)
	for _, target := range targets {
		plan, planErr := zonenpc.PlanAreaAttackWithProfile(
			enemy, target.ObjectID, target.Position, profile,
		)
		if planErr != nil {
			continue
		}
		if plan.Profile.ImpactEffectName != "" {
			impactPacket, marshalErr := npcraknet.DirectedPositionedEffect(
				plan.Profile.ImpactEffectName, enemy.Plan.Position, enemy.Facing,
			)
			if marshalErr != nil {
				r.registry.mutex.Unlock()
				cancel()
				return nil, fmt.Errorf("enemyDriftImpact: %w", marshalErr)
			}
			packets = append(packets, impactPacket)
		}
		result, commitErr := zonenpc.CommitAttack(
			peerSession.zone.NPCRandom(), plan,
			enemy.EffectiveCriticalRating(), r.program.Critical,
		)
		if commitErr != nil {
			r.registry.mutex.Unlock()
			cancel()
			return nil, fmt.Errorf("enemyDriftCommit: %w", commitErr)
		}
		hitPackets, targetStatDelta, isApplied, damageErr :=
			r.applyEnemyAreaAttackDamage(
				&peerSession, generation, plan, result, timestamp,
			)
		if damageErr != nil {
			r.registry.mutex.Unlock()
			cancel()
			return nil, fmt.Errorf("enemyDriftDamage: %w", damageErr)
		}
		packets = append(packets, hitPackets...)
		statDelta.PVEDamageTaken += targetStatDelta.PVEDamageTaken
		if isApplied && zonenpc.HasDrifterAura(enemy.Plan) {
			drifterHealing += drifterAcceptedDamage(peerSession.zone, target) * zonenpc.NocturnaSpecialDriftAuraProfile(enemy.Plan).LifeSteal
		}
		if isApplied && profile.ModifierName != "" &&
			profile.ModifierDuration > 0 {
			modifierPlan = append(modifierPlan, plan)
		}
	}
	healPackets, healErr := healDrifter(peerSession.zone, enemy.Plan.ObjectID, drifterHealing)
	if healErr != nil {
		r.logger.Printf("Drifter charge healing omitted source=%d: %v", enemy.Plan.ObjectID, healErr)
	}
	packets = append(packets, healPackets...)
	binding := peerSession.binding
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()
	err = r.stats.Record(context.Background(), binding, statDelta)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("enemyDriftStats: %w", err)
	}
	for _, plan := range modifierPlan {
		modifierPackets, modifierErr := r.applyCampaignNPCTimedModifier(
			packet, sessionKey, generation, plan, timestamp,
		)
		if modifierErr != nil {
			cancel()
			return nil, fmt.Errorf("enemyDriftSilence: %w", modifierErr)
		}
		packets = append(packets, modifierPackets...)
	}
	return packets, nil
}

func (r campaignNPCActionRuntime) produceEnemyCharge(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, error) {
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceActive(generation, objectID)
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	if peerSession.campaignNPCChargeReadiness == nil {
		peerSession.campaignNPCChargeReadiness = make(map[uint32]uint64)
	}
	enemy, isEnemyFound := peerSession.zone.NPCs().NPC(objectID)
	profile, isProfileFound := zonenpc.ActionProfileForPlan(enemy.Plan)
	target, isTargetFound := peerSession.campaignNPCTarget(generation, enemy.TargetObjectID)
	isPicky := isEnemyFound && isProfileFound && profile.AbilityName == "VerdanthBasicPicky"
	if isPicky {
		isChargeReady := timestamp >= peerSession.campaignNPCChargeReadiness[objectID]
		isChargeSelected := isTargetFound && isChargeReady && zonenpc.ShouldVerdanthBasicPickyCharge(
			campaignNPCSurfaceDistance(enemy.Plan, target.Position, target.ActorFootprintRadius),
		)
		if enemy.IsScenarioAIEnabled() {
			selected, isCharge, selectionErr := r.selectPickyTargetLocked(&peerSession, enemy, isChargeReady)
			if selectionErr != nil {
				r.registry.mutex.Unlock()
				r.releaseActionGeneration(sessionKey, generation, objectID, enemy.ActionGeneration)
				return nil, fmt.Errorf("enemyPickySelect: %w", selectionErr)
			}
			target, isTargetFound, isChargeSelected = selected, selected.ObjectID != 0, isCharge
		}
		if !isTargetFound || target.HitPoint <= 0 {
			r.registry.mutex.Unlock()
			r.releaseActionGeneration(sessionKey, generation, objectID, enemy.ActionGeneration)
			return nil, nil
		}
		if !isChargeSelected {
			r.registry.mutex.Unlock()
			return r.produceVerdanthBasicPickyAttack(packet, sessionKey, generation, objectID, timestamp, false, target.ObjectID)
		}
	}
	if isEnemyFound && isTargetFound && isProfileFound && profile.AbilityName == "BoomerCharge" {
		sampled, sampleErr := r.registry.sampleNPCTargetLocked(peerSession.zone, target, r.now())
		if sampleErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("boomerChargeTarget: %w", sampleErr)
		}
		target = sampled
		distance := campaignNPCSurfaceDistance(enemy.Plan, target.Position, target.ActorFootprintRadius)
		isChargeReady := timestamp >= peerSession.campaignNPCChargeReadiness[objectID]
		if !peerSession.zone.NPCs().SelectBoomerCharge(objectID, distance, isChargeReady) {
			r.registry.mutex.Unlock()
			return r.produceBoomerSmash(packet, sessionKey, generation, objectID, timestamp)
		}
	}
	// Build 103 NomadSpecialOne.Phase admits charge at least distance 10;
	// its independent cleave remains available while charge is cooling down.
	if isEnemyFound && isTargetFound && isProfileFound && profile.AbilityName == "NomadSpecialOneCharge" {
		surfaceDistance := campaignNPCSurfaceDistance(enemy.Plan, target.Position, target.ActorFootprintRadius)
		if surfaceDistance < 10 || peerSession.campaignNPCChargeReadiness[objectID] > timestamp {
			r.registry.mutex.Unlock()
			return r.produceNomadCleave(packet, sessionKey, generation, objectID, timestamp)
		}
	}
	readyTimestamp := peerSession.campaignNPCChargeReadiness[objectID]
	var idlePackets [][]byte
	if isEnemyFound && isTargetFound && isProfileFound &&
		(profile.AbilityName == "NoctGhostCharge" || (profile.AbilityName == "NocturnaSpecialDriftCharge" && readyTimestamp <= timestamp)) {
		if profile.AbilityName == "NoctGhostCharge" && readyTimestamp > timestamp {
			r.registry.mutex.Unlock()
			packets, poseErr := r.produceNoctGhostChargerPose(packet, sessionKey, generation, objectID, timestamp, readyTimestamp)
			if poseErr != nil {
				return packets, fmt.Errorf("ghostChargeFallback: %w", poseErr)
			}
			return packets, nil
		}
		var isWindowSet bool
		var idleErr error
		idlePackets, isWindowSet, idleErr = prepareNPCIdleWindow(peerSession.zone.NPCs(), enemy, r.now(), 0, 0)
		if idleErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("chargeIdle: %w", idleErr)
		}
		if !isWindowSet {
			r.registry.mutex.Unlock()
			return nil, nil
		}
	}
	if isEnemyFound && isTargetFound && isProfileFound && profile.AbilityName == "CryosBasicCharge" {
		sampledTarget, sampleErr := r.registry.sampleNPCTargetLocked(peerSession.zone, target, r.now())
		if sampleErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("grendelChargeTarget: %w", sampleErr)
		}
		target = sampledTarget
		surfaceDistance := campaignNPCSurfaceDistance(enemy.Plan, target.Position, target.ActorFootprintRadius)
		if readyTimestamp > timestamp || zonenpc.ShouldCryosBasicChargeHeadbutt(surfaceDistance) {
			r.registry.mutex.Unlock()
			packets, headbuttErr := r.produceCryosBasicChargeHeadbutt(packet, sessionKey, generation, objectID, timestamp)
			if headbuttErr != nil {
				return packets, fmt.Errorf("grendelHeadbutt: %w", headbuttErr)
			}
			return packets, nil
		}
	}
	chargePursuit := zonenpc.FirstActionPlan{}
	isChargePursuit := false
	if isEnemyFound && isTargetFound && isProfileFound &&
		profile.Family == zonenpc.ActionCharge {
		var actionErr error
		chargePursuit, actionErr = campaignNPCActionWithProfile(
			enemy.Plan, target.ObjectID, target.Position, profile,
			target.ActorFootprintRadius,
		)
		if actionErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("enemyChargePursuitPlan: %w", actionErr)
		}
		isChargePursuit = chargePursuit.IsPursuitNeeded
	}
	if isChargePursuit {
		r.registry.mutex.Unlock()
		packets, marshalErr := npcraknet.Pursuit(chargePursuit)
		if marshalErr != nil {
			return nil, fmt.Errorf("enemyChargePursuitMarshal: %w", marshalErr)
		}
		step := campaignEnemyChargeNextStep{
			runtime: r, packet: packet, sessionKey: sessionKey,
			generation: generation, objectID: objectID,
		}
		var scheduleErr error
		if isPicky {
			scheduleErr = r.pursuit.scheduleTarget(packet, sessionKey, generation, objectID,
				target.ObjectID, timestamp, chargePursuit.TargetPosition, chargePursuit.Profile, step.resume)
		} else {
			scheduleErr = r.pursuit.schedule(packet, sessionKey, generation, objectID,
				timestamp, chargePursuit.TargetPosition, chargePursuit.Profile, step.resume)
		}
		if scheduleErr != nil {
			return nil, fmt.Errorf("enemyChargePursuitSchedule: %w", scheduleErr)
		}
		return append(idlePackets, packets...), nil
	}
	if readyTimestamp > timestamp && profile.AbilityName != "ScaldronBoss_ShadowCharge" {
		r.registry.mutex.Unlock()
		if isProfileFound && profile.AbilityName == "DartingAttack" {
			return r.produceVerdanthBasicSkeetCircle(packet, sessionKey, generation, objectID, timestamp)
		}
		// Retargeting or pursuit can resume before the previous charge's
		// cooldown expires. Keep a continuation while the action is owned;
		// otherwise the NPC stays claimed with no attack left to run.
		return r.scheduleEnemyChargeRetry(
			packet, sessionKey, generation, objectID, enemy.ActionGeneration, timestamp, readyTimestamp,
		)
	}
	if isProfileFound && profile.AbilityName == "DartingAttack" {
		if peerSession.zone.NPCRandom() == nil {
			r.registry.mutex.Unlock()
			return nil, errors.New("enemy darting phase random unavailable")
		}
		isDartingSelected := peerSession.zone.NPCRandom().Float64() < 0.5
		if !isDartingSelected {
			r.registry.sessions[sessionKey] = peerSession
			r.registry.mutex.Unlock()
			return r.produceVerdanthBasicSkeetCircle(
				packet, sessionKey, generation, objectID, timestamp,
			)
		}
	}
	if isEnemyFound && isTargetFound && isProfileFound &&
		profile.Family == zonenpc.ActionCharge && profile.AbilityName != "BoomerCharge" {
		peerSession.campaignNPCChargeReadiness[objectID] = timestamp +
			uint64(profile.Cooldown/time.Millisecond)
		r.registry.sessions[sessionKey] = peerSession
	}
	r.registry.mutex.Unlock()
	if !isEnemyFound || !isTargetFound || !isProfileFound ||
		profile.Family != zonenpc.ActionCharge {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	plan := zonenpc.AttackPlan{
		SourceObjectID: objectID, TargetObjectID: target.ObjectID,
		SourcePosition: enemy.Plan.Position, TargetPosition: target.Position,
		ActionGeneration: enemy.ActionGeneration, Profile: profile,
	}
	if !peerSession.zone.NPCs().CommitFacing(plan) {
		return nil, nil
	}
	packets, err := npcraknet.ChargeStart(plan, timestamp)
	if err != nil {
		return nil, fmt.Errorf("enemyChargeStart: %w", err)
	}
	if !peerSession.zone.NPCs().CommitCorruptorAction(plan, timestamp) {
		return nil, nil
	}
	schedule := campaignChargeSchedule{
		runtime: r, packet: packet, sessionKey: sessionKey, generation: generation,
		objectID: objectID, timestamp: timestamp, plan: plan,
	}
	// Build 103 chunks 342 and 359 clip the endpoint before the startup wait.
	switch profile.AbilityName {
	case "NoctGhostCharge", "NocturnaSpecialDriftCharge":
		schedule.destination, schedule.isDestinationFound, err = noctGhostChargeMovementDestination(
			peerSession.zone.Navigation(), enemy, plan.TargetPosition, target.ActorFootprintRadius)
	}
	if err != nil {
		return schedule.fail("chargeDestination", err)
	}
	schedule.effects, err = schedule.startEffect()
	if err != nil {
		r.releaseActionGeneration(sessionKey, generation, objectID, plan.ActionGeneration)
		return nil, fmt.Errorf("enemyChargeEffect: %w", err)
	}
	cancel, err := scheduleNPCProducers(r.registry, packet, []raknet.ScheduledPacketProducer{{
		Delay: profile.HitDelay, Produce: schedule.move,
	}})
	if err == nil && cancel == nil {
		err = errors.New("nil cancellation")
	}
	if err != nil {
		schedule.effects.stop()
		r.releaseAction(sessionKey, generation, objectID)
		return nil, fmt.Errorf("enemyChargeSchedule: %w", err)
	}
	return append(idlePackets, packets...), nil
}

type campaignPickyLandingStep struct {
	runtime    campaignNPCActionRuntime
	packet     raknet.Packet
	sessionKey string
	generation uint64
	objectID   uint32
	charge     campaignChargeSchedule
}

func (e campaignPickyLandingStep) attack(timestamp uint64) ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && member.isCampaignNPCSourceGenerationActive(e.generation, e.objectID, e.charge.plan.ActionGeneration)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	restorePackets, restoreErr := e.charge.restoreMovementState()
	if restoreErr != nil {
		return e.charge.fail("pickySpeedRestore", restoreErr)
	}
	attackPackets, attackErr := e.runtime.produceVerdanthBasicPickyAttack(
		e.packet, e.sessionKey, e.generation, e.objectID, timestamp, true, e.charge.plan.TargetObjectID,
	)
	if attackErr != nil {
		return e.charge.fail("pickyLandingAttack", attackErr)
	}
	return append(restorePackets, attackPackets...), nil
}

func (r campaignNPCActionRuntime) produceVerdanthBasicPickyLanding(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64, chargePlan zonenpc.AttackPlan,
) ([][]byte, error) {
	charge := campaignChargeSchedule{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, plan: chargePlan,
	}
	landPacket, err := npcraknet.AnimationState(
		objectID, chargePlan.Profile.EndAnimationName, timestamp,
	)
	if err != nil {
		return charge.fail("enemyPickyLand", err)
	}
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceGenerationActive(
		generation, objectID, chargePlan.ActionGeneration,
	)
	if !isCurrent {
		r.registry.mutex.RUnlock()
		return nil, nil
	}
	enemy, isEnemyFound := peerSession.zone.NPCs().NPC(objectID)
	target, isTargetFound := peerSession.campaignNPCTarget(
		generation, chargePlan.TargetObjectID,
	)
	r.registry.mutex.RUnlock()
	if !isEnemyFound || !isTargetFound {
		return charge.fail("pickyLandingTarget", errors.New("target unavailable"))
	}
	movementProfile := chargePlan.Profile
	movementProfile.Range = 0.75
	baseSpeed := enemy.Plan.NPCProfile.BaseCombatSpeed
	if baseSpeed <= 0 {
		baseSpeed = movementProfile.MovementSpeed
	}
	movementProfile.MovementSpeed = baseSpeed *
		(1 + zonenpc.EffectiveMovementSpeedBuff(enemy.Plan) + movementProfile.ForcedMovementSpeed)
	action, err := campaignNPCActionWithProfile(
		enemy.Plan, target.ObjectID, target.Position, movementProfile,
		target.ActorFootprintRadius,
	)
	if err != nil {
		return charge.fail("pickyApproachPlan", err)
	}
	step := campaignPickyLandingStep{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID,
		charge: charge,
	}
	if !action.IsPursuitNeeded {
		attackPackets, attackErr := step.attack(timestamp)
		if attackErr != nil {
			return nil, fmt.Errorf("pickyCloseAttack: %w", attackErr)
		}
		return append([][]byte{landPacket}, attackPackets...), nil
	}
	pursuitPackets, err := npcraknet.Pursuit(action)
	if err != nil {
		return charge.fail("pickyApproachMarshal", err)
	}
	speedPackets, speedErr := npcraknet.ChargeMovementSpeed(
		objectID, zonenpc.EffectiveMovementSpeedBuff(enemy.Plan)+movementProfile.ForcedMovementSpeed,
	)
	if speedErr != nil {
		return charge.fail("pickyApproachSpeed", speedErr)
	}
	err = r.pursuit.scheduleTarget(
		packet, sessionKey, generation, objectID, target.ObjectID, timestamp,
		action.TargetPosition, action.Profile, step.attack,
	)
	if err != nil {
		return charge.fail("pickyApproachSchedule", err)
	}
	packets := append([][]byte{landPacket}, speedPackets...)
	return append(packets, pursuitPackets...), nil
}

func (r campaignNPCActionRuntime) produceVerdanthBasicPickyAttack(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64, isCharging bool, targetObjectID uint32,
) ([][]byte, error) {
	kind := campaignNPCAttackPickyMelee
	profile := zonenpc.VerdanthBasicPickyMeleeProfile()
	if isCharging {
		kind = campaignNPCAttackPickyCharging
		profile = zonenpc.VerdanthBasicPickyChargingAttackProfile()
	}
	request := campaignNPCAttackRequest{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, timestamp: timestamp,
		kind: kind, targetObjectID: targetObjectID,
	}
	isDeferred, err := r.pursuit.deferAction(
		packet, sessionKey, generation, objectID, timestamp, request.resume,
	)
	if err != nil {
		return nil, fmt.Errorf("enemyPickyAttackStun: %w", err)
	}
	if isDeferred {
		return nil, nil
	}
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceActive(
		generation, objectID,
	)
	if !isCurrent {
		r.registry.mutex.RUnlock()
		return nil, nil
	}
	enemy, isEnemyFound := peerSession.zone.NPCs().NPC(objectID)
	target, isTargetFound := peerSession.campaignNPCTarget(
		generation, targetObjectID,
	)
	if !isEnemyFound || !isTargetFound || target.HitPoint <= 0 || !enemy.IsGambitTargetAllowed(targetObjectID, r.now()) {
		r.registry.mutex.RUnlock()
		if isEnemyFound {
			r.releaseActionGeneration(sessionKey, generation, objectID, enemy.ActionGeneration)
		}
		return nil, nil
	}
	target, err = r.registry.sampleNPCTargetLocked(peerSession.zone, target, r.now())
	r.registry.mutex.RUnlock()
	if err != nil {
		r.releaseActionGeneration(sessionKey, generation, objectID, enemy.ActionGeneration)
		return nil, fmt.Errorf("enemyPickyTargetSample: %w", err)
	}
	enemy.TargetObjectID = targetObjectID
	profile = zonenpc.ApplyAffixTiming(profile, enemy.Plan)
	plan, err := zonenpc.PlanAttackWithProfile(
		enemy, target.ObjectID, target.Position, profile, target.ActorFootprintRadius,
	)
	if err != nil {
		action, actionErr := campaignNPCActionWithProfile(
			enemy.Plan, target.ObjectID, target.Position, profile,
			target.ActorFootprintRadius,
		)
		if actionErr != nil {
			return nil, fmt.Errorf("enemyPickyAttackPursuitPlan: %w", actionErr)
		}
		pursuitPackets, marshalErr := npcraknet.Pursuit(action)
		if marshalErr != nil {
			return nil, fmt.Errorf("enemyPickyAttackPursuitMarshal: %w", marshalErr)
		}
		scheduleErr := r.pursuit.scheduleTarget(
			packet, sessionKey, generation, objectID, targetObjectID, timestamp,
			action.TargetPosition, action.Profile, request.resume,
		)
		if scheduleErr != nil {
			return nil, fmt.Errorf("enemyPickyAttackPursuitSchedule: %w", scheduleErr)
		}
		return pursuitPackets, nil
	}
	packets, err := r.startNPCAttack(sessionKey, generation, plan, timestamp)
	if err != nil {
		return nil, fmt.Errorf("enemyPickyAttackStart: %w", err)
	}
	timeline, err := zonenpc.TimelineForAttack(plan)
	if err != nil {
		return nil, fmt.Errorf("enemyPickyAttackTimeline: %w", err)
	}
	schedule := campaignNPCAttackSchedule{request: request, plan: plan}
	next := campaignChargeMeleeNextStep{campaignEnemyChargeNextStep: campaignEnemyChargeNextStep{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID,
		timestamp: timestamp + uint64(timeline.NextDelay/time.Millisecond),
	}, actionGeneration: plan.ActionGeneration}
	_, scheduleErr := scheduleNPCProducers(r.registry, packet, []raknet.ScheduledPacketProducer{
		{Delay: timeline.HitDelay, Produce: schedule.hit},
		{Delay: timeline.NextDelay, Produce: next.produce},
	})
	if scheduleErr != nil {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, fmt.Errorf("enemyPickyAttackSchedule: %w", scheduleErr)
	}
	return packets, nil
}

func (r campaignNPCActionRuntime) scheduleEnemyChargeRetry(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, actionGeneration, timestamp, readyTimestamp uint64,
) ([][]byte, error) {
	if readyTimestamp <= timestamp {
		return r.produceEnemyCharge(
			packet, sessionKey, generation, objectID, timestamp,
		)
	}
	next := campaignEnemyChargeNextStep{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, timestamp: readyTimestamp, actionGeneration: actionGeneration,
	}
	cancel, err := scheduleNPCProducers(r.registry, packet, []raknet.ScheduledPacketProducer{{
		Delay:   time.Duration(readyTimestamp-timestamp) * time.Millisecond,
		Produce: next.produce,
	}})
	if err == nil && cancel == nil {
		err = errors.New("nil cancellation")
	}
	if err != nil {
		r.releaseActionGeneration(sessionKey, generation, objectID, actionGeneration)
		return nil, fmt.Errorf("enemyChargeRetrySchedule: %w", err)
	}
	return nil, nil
}

func (r campaignNPCActionRuntime) produceCryosBasicChargeHeadbutt(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, error) {
	request := campaignNPCAttackRequest{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, timestamp: timestamp,
		kind: campaignNPCAttackCryosChargeHeadbutt,
	}
	isDeferred, err := r.pursuit.deferAction(
		packet, sessionKey, generation, objectID, timestamp, request.resume,
	)
	if err != nil {
		return nil, fmt.Errorf("enemyHeadbuttStun: %w", err)
	}
	if isDeferred {
		return nil, nil
	}
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceActive(
		generation, objectID,
	)
	if !isCurrent {
		r.registry.mutex.RUnlock()
		return nil, nil
	}
	enemy, isEnemyFound := peerSession.zone.NPCs().NPC(objectID)
	target, isTargetFound := peerSession.campaignNPCTarget(
		generation, enemy.TargetObjectID,
	)
	if !isEnemyFound || !isTargetFound {
		r.registry.mutex.RUnlock()
		r.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	startedAt := r.now()
	target, err = r.registry.sampleNPCTargetLocked(peerSession.zone, target, startedAt)
	if err != nil {
		r.registry.mutex.RUnlock()
		return nil, fmt.Errorf("grendelHeadbuttTarget: %w", err)
	}
	if startedAt.Before(enemy.GrendelHeadbuttReadyAt()) {
		retryAt := enemy.GrendelHeadbuttReadyAt()
		surfaceDistance := campaignNPCSurfaceDistance(enemy.Plan, target.Position, target.ActorFootprintRadius)
		if !zonenpc.ShouldCryosBasicChargeHeadbutt(surfaceDistance) {
			chargeReadyTimestamp := peerSession.campaignNPCChargeReadiness[objectID]
			chargeReadyAt := startedAt
			if chargeReadyTimestamp > timestamp {
				chargeReadyAt = startedAt.Add(time.Duration(chargeReadyTimestamp-timestamp) * time.Millisecond)
			}
			if chargeReadyAt.Before(retryAt) {
				retryAt = chargeReadyAt
			}
		}
		r.registry.mutex.RUnlock()
		err = request.retryGrendelPhase(enemy.ActionGeneration, retryAt.Sub(startedAt))
		if err != nil {
			return nil, fmt.Errorf("grendelHeadbuttWait: %w", err)
		}
		return nil, nil
	}
	r.registry.mutex.RUnlock()
	chargeProfile, isProfileFound := zonenpc.ActionProfileForPlan(enemy.Plan)
	if !isProfileFound || chargeProfile.AbilityName != "CryosBasicCharge" {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	headbuttCooldown := [...]time.Duration{2 * time.Second, 1750 * time.Millisecond, 1500 * time.Millisecond}[zonenpc.EffectiveNPCRank(enemy.Plan)-1]
	profile := zonenpc.CryosBasicChargeHeadbuttProfile(
		headbuttCooldown, chargeProfile.MovementSpeed,
		chargeProfile.NonCombatMovementSpeed,
	)
	profile = zonenpc.ApplyAffixTiming(profile, enemy.Plan)
	plan, err := zonenpc.PlanAttackWithProfile(
		enemy, target.ObjectID, target.Position, profile, target.ActorFootprintRadius,
	)
	if err != nil {
		action, actionErr := campaignNPCActionWithProfile(
			enemy.Plan, target.ObjectID, target.Position, profile,
			target.ActorFootprintRadius,
		)
		if actionErr != nil {
			return nil, fmt.Errorf("enemyHeadbuttPursuitPlan: %w", actionErr)
		}
		packets, marshalErr := npcraknet.Pursuit(action)
		if marshalErr != nil {
			return nil, fmt.Errorf("enemyHeadbuttPursuitMarshal: %w", marshalErr)
		}
		scheduleErr := r.pursuit.schedule(
			packet, sessionKey, generation, objectID, timestamp,
			action.TargetPosition, profile, request.resume,
		)
		if scheduleErr != nil {
			return nil, fmt.Errorf("enemyHeadbuttPursuitSchedule: %w", scheduleErr)
		}
		return packets, nil
	}
	packets, err := r.startNPCAttack(sessionKey, generation, plan, timestamp)
	if err != nil {
		return nil, fmt.Errorf("enemyHeadbuttStart: %w", err)
	}
	if len(packets) == 0 {
		return nil, nil
	}
	timeline, err := zonenpc.TimelineForAttack(plan)
	if err != nil {
		return nil, fmt.Errorf("enemyHeadbuttTimeline: %w", err)
	}
	schedule := campaignNPCAttackSchedule{request: request, plan: plan, startedAt: startedAt}
	_, scheduleErr := scheduleNPCProducers(r.registry, packet, []raknet.ScheduledPacketProducer{
		{Delay: timeline.HitDelay, Produce: schedule.hit},
		{Delay: timeline.NextDelay, Produce: schedule.next},
	})
	if scheduleErr != nil {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, fmt.Errorf("enemyHeadbuttSchedule: %w", scheduleErr)
	}
	return packets, nil
}

type campaignChargeMeleeNextStep struct {
	campaignEnemyChargeNextStep
	actionGeneration uint64
}

func (e campaignChargeMeleeNextStep) produce() ([][]byte, error) {
	if !e.runtime.isActionCurrent(e.sessionKey, e.generation, e.objectID, e.actionGeneration) ||
		e.runtime.finishScenarioNPCManualAction(e.sessionKey, e.generation,
			e.objectID, e.actionGeneration) {
		return nil, nil
	}
	return e.campaignEnemyChargeNextStep.produce()
}

type campaignNomadChargeAttackSchedule struct {
	attack    campaignNPCAttackSchedule
	nextDelay time.Duration
}

func (e campaignNomadChargeAttackSchedule) next() ([][]byte, error) {
	req := e.attack.request
	if !req.runtime.isActionCurrent(req.sessionKey, req.generation, req.objectID, e.attack.plan.ActionGeneration) ||
		req.runtime.finishScenarioNPCManualAction(req.sessionKey, req.generation,
			req.objectID, e.attack.plan.ActionGeneration) {
		return nil, nil
	}
	timestamp := req.timestamp + uint64(e.nextDelay/time.Millisecond)
	packets, err := req.runtime.produceEnemyCharge(
		req.packet, req.sessionKey, req.generation, req.objectID, timestamp,
	)
	if err != nil {
		req.runtime.releaseAction(req.sessionKey, req.generation, req.objectID)
		return nil, fmt.Errorf("enemyChargeAttackNext: %w", err)
	}
	return packets, nil
}

func (r campaignNPCActionRuntime) produceNomadChargeAttack(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, error) {
	request := campaignNPCAttackRequest{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, timestamp: timestamp,
		kind: campaignNPCAttackChargeFollowup,
	}
	isDeferred, err := r.pursuit.deferAction(
		packet, sessionKey, generation, objectID, timestamp, request.resume,
	)
	if err != nil {
		return nil, fmt.Errorf("enemyChargeAttackStun: %w", err)
	}
	if isDeferred {
		return nil, nil
	}
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceActive(generation, objectID)
	if !isCurrent {
		r.registry.mutex.RUnlock()
		return nil, nil
	}
	enemy, isEnemyFound := peerSession.zone.NPCs().NPC(objectID)
	target, isTargetFound := peerSession.campaignNPCTarget(
		generation, enemy.TargetObjectID,
	)
	chargeReadyTimestamp := peerSession.campaignNPCChargeReadiness[objectID]
	r.registry.mutex.RUnlock()
	if !isEnemyFound || !isTargetFound {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	profile := zonenpc.NomadSpecialOneChargingAttackProfile()
	profile = zonenpc.ApplyAffixTiming(profile, enemy.Plan)
	plan, err := zonenpc.PlanAttackWithProfile(
		enemy, target.ObjectID, target.Position, profile, target.ActorFootprintRadius,
	)
	if err != nil {
		if !errors.Is(err, zonenpc.ErrControlTargetOutOfRange) {
			r.releaseActionGeneration(sessionKey, generation, objectID, enemy.ActionGeneration)
			return nil, fmt.Errorf("chargeAttackPlan: %w", err)
		}
		charge := campaignChargeSchedule{runtime: r, packet: packet, sessionKey: sessionKey,
			generation: generation, objectID: objectID, timestamp: timestamp,
			plan: zonenpc.AttackPlan{ActionGeneration: enemy.ActionGeneration}}
		return charge.haltNomadLanding(timestamp, enemy.Plan.Position, enemy.Facing)
	}
	packets, err := r.startNPCAttack(sessionKey, generation, plan, timestamp)
	if err != nil {
		return nil, fmt.Errorf("enemyChargeAttackStart: %w", err)
	}
	timeline, err := zonenpc.TimelineForAttack(plan)
	if err != nil {
		return nil, fmt.Errorf("enemyChargeAttackTimeline: %w", err)
	}
	nextDelay := timeline.NextDelay
	if chargeReadyTimestamp > timestamp {
		readyDelay := time.Duration(chargeReadyTimestamp-timestamp) * time.Millisecond
		nextDelay = min(nextDelay, readyDelay)
	}
	schedule := campaignNomadChargeAttackSchedule{
		attack:    campaignNPCAttackSchedule{request: request, plan: plan},
		nextDelay: nextDelay,
	}
	_, scheduleErr := scheduleNPCProducers(r.registry, packet, []raknet.ScheduledPacketProducer{
		{Delay: timeline.HitDelay, Produce: schedule.attack.hit},
		{Delay: nextDelay, Produce: schedule.next},
	})
	if scheduleErr != nil {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, fmt.Errorf("enemyChargeAttackSchedule: %w", scheduleErr)
	}
	return packets, nil
}

func (r campaignNPCActionRuntime) produceBoomerSmash(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, error) {
	r.registry.mutex.RLock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceActive(generation, objectID)
	if !isCurrent {
		r.registry.mutex.RUnlock()
		return nil, nil
	}
	enemy, isEnemyFound := peerSession.zone.NPCs().NPC(objectID)
	target, isTargetFound := peerSession.campaignNPCTarget(generation, enemy.TargetObjectID)
	if isTargetFound {
		sampled, sampleErr := r.registry.sampleNPCTargetLocked(peerSession.zone, target, r.now())
		if sampleErr != nil {
			r.registry.mutex.RUnlock()
			return nil, fmt.Errorf("boomerSmashTarget: %w", sampleErr)
		}
		target = sampled
	}
	r.registry.mutex.RUnlock()
	if !isEnemyFound || !isTargetFound {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	profile := zonenpc.RankedActionProfile(zonenpc.BoomerSmashProfile(), enemy.Plan)
	profile = zonenpc.ApplyAffixTiming(profile, enemy.Plan)
	if movementProfile, isFound := zonenpc.ActionProfileForPlan(enemy.Plan); isFound {
		profile.MovementSpeed = movementProfile.MovementSpeed
	}
	plan, err := zonenpc.PlanAttackWithProfile(
		enemy, target.ObjectID, target.Position, profile, target.ActorFootprintRadius,
	)
	if err != nil {
		if !errors.Is(err, zonenpc.ErrControlTargetOutOfRange) {
			return nil, fmt.Errorf("enemySmashPlan: %w", err)
		}
		action, actionErr := campaignNPCActionWithProfile(
			enemy.Plan, target.ObjectID, target.Position, profile,
			target.ActorFootprintRadius,
		)
		if actionErr != nil {
			return nil, fmt.Errorf("enemySmashPursuitPlan: %w", actionErr)
		}
		packets, marshalErr := npcraknet.Pursuit(action)
		if marshalErr != nil {
			return nil, fmt.Errorf("enemySmashPursuitMarshal: %w", marshalErr)
		}
		request := campaignNPCAttackRequest{
			runtime: r, packet: packet, sessionKey: sessionKey,
			generation: generation, objectID: objectID, timestamp: timestamp,
			kind: campaignNPCAttackBoomerSmash,
		}
		scheduleErr := r.pursuit.schedule(
			packet, sessionKey, generation, objectID, timestamp,
			action.TargetPosition, profile, request.resume,
		)
		if scheduleErr != nil {
			return nil, fmt.Errorf("enemySmashPursuitSchedule: %w", scheduleErr)
		}
		return packets, nil
	}
	packets, err := r.startNPCAttack(sessionKey, generation, plan, timestamp)
	if err != nil {
		return nil, fmt.Errorf("enemySmashStart: %w", err)
	}
	timeline, err := zonenpc.TimelineForAttack(plan)
	if err != nil {
		return nil, fmt.Errorf("enemySmashTimeline: %w", err)
	}
	request := campaignNPCAttackRequest{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, timestamp: timestamp,
		kind: campaignNPCAttackBoomerSmash,
	}
	schedule := campaignNPCAttackSchedule{request: request, plan: plan}
	_, scheduleErr := scheduleNPCProducers(r.registry, packet, []raknet.ScheduledPacketProducer{
		{Delay: timeline.HitDelay, Produce: schedule.hit},
		{Delay: timeline.NextDelay, Produce: schedule.next},
	})
	if scheduleErr != nil {
		r.releaseAction(sessionKey, generation, objectID)
		return nil, fmt.Errorf("enemySmashSchedule: %w", scheduleErr)
	}
	return packets, nil
}
