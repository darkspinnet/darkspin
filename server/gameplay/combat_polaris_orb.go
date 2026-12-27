package gameplay

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sporenet"
	"github.com/darkspinnet/darkspin/server/util"
	zonedifficulty "github.com/darkspinnet/darkspin/server/zone/difficulty"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zoneloot "github.com/darkspinnet/darkspin/server/zone/loot"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
	zoneprojection "github.com/darkspinnet/darkspin/server/zone/projection"
)

type campaignNPCGravityOrb struct {
	objectID uint32
	position game.Vec3
	plan     zonenpc.SpawnPlan
}

type campaignNPCGravityOrbRun struct {
	isSpawned        bool
	sourceID         uint32
	actionGeneration uint64
	firstOrbID       uint32
	spawnTimestamp   uint64
	expiresAt        time.Time
	targetObjectID   uint32
	sourcePosition   game.Vec3
	profile          zonenpc.GravityOrbProfile
	orbPlan          zonenpc.SpawnPlan
	orbs             []campaignNPCGravityOrb
	cancel           raknet.CancelSchedule
}

func (e gameplayPeerSession) isPolarisOrbReady(sourceID uint32, actionGeneration uint64, timestamp uint64) bool {
	if timestamp < e.campaignNPCPolarisStates[sourceID].nextOrbTimestamp {
		return false
	}
	for _, run := range e.campaignNPCGravityOrbs {
		if run.sourceID == sourceID && run.actionGeneration == actionGeneration && !run.isSpawned {
			return false
		}
	}
	return true
}

type campaignNPCGravityOrbSchedule struct {
	runtime          campaignNPCActionRuntime
	packet           raknet.Packet
	sessionKey       string
	generation       uint64
	sourceID         uint32
	actionGeneration uint64
	timestamp        uint64
	nextDelay        time.Duration
	isCorruptor      bool
	run              *campaignNPCGravityOrbRun
}

type campaignNPCGravityOrbPullStep struct {
	schedule campaignNPCGravityOrbSchedule
}

func (e campaignNPCGravityOrbPullStep) produce() ([][]byte, error) {
	return e.schedule.pullProjectiles()
}

func (e campaignNPCGravityOrbSchedule) isCurrent(
	peerSession gameplayPeerSession, isFound bool,
) bool {
	return isFound && peerSession.generation == e.generation &&
		peerSession.campaignNPCGravityOrbs[e.run.firstOrbID] == e.run
}

func (e campaignNPCGravityOrbSchedule) fail(
	step string, err error,
) ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isUnspawned := e.isCurrent(peerSession, isFound) && !e.run.isSpawned
	if isUnspawned {
		delete(peerSession.campaignNPCGravityOrbs, e.run.firstOrbID)
		e.run.cancel = nil
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	}
	e.runtime.registry.mutex.Unlock()
	if isUnspawned {
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.sourceID, e.actionGeneration)
	}
	return nil, fmt.Errorf("%s: %w", step, err)
}

func (e campaignNPCGravityOrbSchedule) spawn() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound) &&
		peerSession.isCampaignNPCSourceGenerationActive(
			e.generation, e.sourceID, e.actionGeneration,
		)
	if !isCurrent || e.run.isSpawned {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	source, isSourceFound := peerSession.zone.NPCs().NPC(e.sourceID)
	if !isSourceFound || source.IsDefeated {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	if !e.isCorruptor {
		// The summon pays at the end of windup. Build 103 subtracts the
		// elapsed cast time when setting the manual cooldown deadline.
		peerSession.payPolarisCooldown(e.sourceID, e.run.profile.Cast.AbilityName, e.timestamp, e.run.profile.Cast.Cooldown)
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	}
	plans, targetObjectID, err := e.planSummonedOrbsLocked(peerSession, source.Plan.Position)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return e.fail("enemyGravityOrbPlacement", err)
	}
	if len(plans) == 0 {
		// No child exists to poll, but the original cast still owns recovery.
		delete(peerSession.campaignNPCGravityOrbs, e.run.firstOrbID)
		e.runtime.registry.sessions[e.sessionKey] = peerSession
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	plans, err = peerSession.zone.NPCs().Admit(plans, targetObjectID)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return e.fail("enemyGravityOrbAdd", err)
	}
	spawnedAt := e.runtime.now()
	for _, plan := range plans {
		// Build 103 modifier 830 makes the orb intangible until its activation.
		err = peerSession.zone.NPCs().ApplyIntangible(plan.ObjectID, spawnedAt.Add(e.run.profile.ActivationDelay))
		if err != nil {
			rollbackErr := peerSession.zone.NPCs().RollbackAdd(plans)
			e.runtime.registry.mutex.Unlock()
			return e.fail("enemyGravityOrbProtection", errors.Join(err, rollbackErr))
		}
		err = peerSession.zone.NPCs().SetNavigationCollision(plan.ObjectID, false)
		if err != nil {
			rollbackErr := peerSession.zone.NPCs().RollbackAdd(plans)
			e.runtime.registry.mutex.Unlock()
			return e.fail("enemyGravityOrbPhysics", errors.Join(err, rollbackErr))
		}
	}
	packets, err := e.summonPackets(plans, targetObjectID)
	if err != nil {
		rollbackErr := peerSession.zone.NPCs().RollbackAdd(plans)
		e.runtime.registry.mutex.Unlock()
		return e.fail("enemyGravityOrbMarshal", errors.Join(err, rollbackErr))
	}
	err = peerSession.zone.PublishNPCSpawn(zoneprojection.NPCSpawn{
		Plans: plans, TargetObjectID: targetObjectID,
	}, peerSession.binding.UserID, e.generation)
	if err != nil {
		rollbackErr := peerSession.zone.NPCs().RollbackAdd(plans)
		e.runtime.registry.mutex.Unlock()
		return e.fail("enemyGravityOrbPublish", errors.Join(err, rollbackErr))
	}
	e.run.orbs = make([]campaignNPCGravityOrb, 0, len(plans))
	for _, plan := range plans {
		e.run.orbs = append(e.run.orbs, campaignNPCGravityOrb{
			objectID: plan.ObjectID, position: plan.Position, plan: plan,
		})
	}
	e.run.isSpawned = true
	e.run.expiresAt = spawnedAt.Add(e.run.profile.Lifetime)
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	return packets, nil
}

func (e campaignNPCGravityOrbSchedule) summonPackets(plans []zonenpc.SpawnPlan, targetObjectID uint32) ([][]byte, error) {
	packets := make([][]byte, 0, len(plans)*7)
	for _, plan := range plans {
		orbPackets, err := npcraknet.TargetedSpawn(
			plan, targetObjectID,
		)
		if err != nil {
			return nil, fmt.Errorf("orbCreate: %w", err)
		}
		effectPacket, err := npcraknet.GravityOrbAttachedEffect(
			e.run.profile.StartupEffectName, plan.ObjectID,
		)
		if err != nil {
			return nil, fmt.Errorf("orbStartup: %w", err)
		}
		packets = append(packets, orbPackets...)
		packets = append(packets, effectPacket)
	}
	return packets, nil
}

func (e campaignNPCGravityOrbSchedule) effect(assetName string, isActivating bool) ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound) && e.run.isSpawned
	if !isCurrent {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	npcSession := peerSession.zone.NPCs()
	field := zonenpc.GravityField{
		ExpiresAt: e.run.expiresAt, Radius: e.run.profile.Radius,
		Force: -e.run.profile.ProjectilePullDistance, ForceForMover: -e.run.profile.PlayerPullDistance,
	}
	_, isOwnerLive := npcSession.LiveNPC(e.run.sourceID)
	if isActivating && isOwnerLive {
		field.FeedOwnerObjectID = e.run.sourceID
		field.FeedUntil = e.run.expiresAt.Add(e.run.profile.InstabilityDelay - e.run.profile.Lifetime)
	}
	packets := make([][]byte, 0, len(e.run.orbs)*4)
	for _, orb := range e.run.orbs {
		if !isActivating && npcSession.StopGravityOrbFeed(orb.objectID) {
			beamRemoval, err := npcraknet.GravityOrbFeedRemoval(orb.objectID)
			if err != nil {
				e.runtime.registry.mutex.Unlock()
				return e.fail("enemyGravityFeedRemove", err)
			}
			packets = append(packets, beamRemoval)
		}
		_, isOrbLive := npcSession.LiveNPC(orb.objectID)
		if !isOrbLive {
			continue
		}
		removePacket, err := npcraknet.GravityOrbEffectRemoval(orb.objectID)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return e.fail("enemyGravityOrbEffectRemove", err)
		}
		packet, err := npcraknet.GravityOrbAttachedEffect(
			assetName, orb.objectID,
		)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return e.fail("enemyGravityOrbEffect", err)
		}
		packets = append(packets, removePacket, packet)
		if isActivating {
			isCollidable := orb.plan.NPCProfile.IsTargetable
			collisionPacket, err := raknet.MarshalApplication(raknet.ObjectCollisionUpdateMessage{
				ObjectID: orb.objectID, IsCollisionEnabled: isCollidable,
			})
			if err != nil {
				e.runtime.registry.mutex.Unlock()
				return e.fail("enemyGravityOrbCollisionPacket", err)
			}
			err = npcSession.SetNavigationCollision(orb.objectID, isCollidable)
			if err != nil {
				e.runtime.registry.mutex.Unlock()
				return e.fail("enemyGravityOrbCollision", err)
			}
			fieldPackets, err := marshalGravityFieldPresentation(orb.objectID, field)
			if err != nil {
				e.runtime.registry.mutex.Unlock()
				return e.fail("enemyGravityOrbActivate", err)
			}
			packets = append(packets, collisionPacket)
			packets = append(packets, fieldPackets...)
			npcSession.SetGravityField(orb.objectID, field)
		}
	}
	e.runtime.registry.mutex.Unlock()
	return packets, nil
}

func (e campaignNPCGravityOrbSchedule) stable() ([][]byte, error) {
	return e.effect(e.run.profile.StableEffectName, true)
}

func (e campaignNPCGravityOrbSchedule) unstable() ([][]byte, error) {
	return e.effect(e.run.profile.UnstableEffectName, false)
}

func (e campaignNPCGravityOrbSchedule) pullProjectiles() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !e.isCurrent(peerSession, isFound) || !e.run.isSpawned ||
		peerSession.zone == nil {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	packets := make([][]byte, 0)
	now := e.runtime.now()
	npc := peerSession.zone.NPCs()
	for _, orb := range e.run.orbs {
		actor, isOrbLive := npc.LiveNPC(orb.objectID)
		if !isOrbLive {
			continue
		}
		added, err := e.runtime.pullProjectilesLocked(peerSession.zone, actor, orb.position,
			e.run.profile.Radius, e.run.profile.ProjectilePullDistance, now)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return e.fail("orbGravity", err)
		}
		packets = append(packets, added...)
	}
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	return packets, nil
}

func (e campaignNPCGravityOrbSchedule) expire() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !e.isCurrent(peerSession, isFound) {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	delete(peerSession.campaignNPCGravityOrbs, e.run.firstOrbID)
	e.run.cancel = nil
	isSpawned := e.run.isSpawned
	packets := make([][]byte, 0, len(e.run.orbs)*4)
	statDelta := sporenet.PlayerStatDelta{}
	if isSpawned {
		objectIDs := make([]uint32, 0, len(e.run.orbs))
		for _, orb := range e.run.orbs {
			objectIDs = append(objectIDs, orb.objectID)
			if peerSession.zone.NPCs().StopGravityOrbFeed(orb.objectID) {
				beamRemoval, err := npcraknet.GravityOrbFeedRemoval(orb.objectID)
				if err != nil {
					e.runtime.registry.mutex.Unlock()
					return packets, fmt.Errorf("enemyGravityFeedExpire: %w", err)
				}
				packets = append(packets, beamRemoval)
			}
			peerSession.zone.NPCs().SetGravityField(orb.objectID, zonenpc.GravityField{})
			source, isOrbLive := peerSession.zone.NPCs().LiveNPC(orb.objectID)
			if !isOrbLive {
				continue
			}
			orbPackets, orbStatDelta, err := e.explodeLocked(&peerSession, source)
			packets = append(packets, orbPackets...)
			statDelta.PVEDamageTaken += orbStatDelta.PVEDamageTaken
			if err != nil && e.runtime.logger != nil {
				e.runtime.logger.Printf("Gravity orb explosion object=%d: %v", orb.objectID, err)
			}
			deletePacket, err := npcraknet.GravityOrbDelete(orb.objectID)
			if err != nil {
				e.runtime.registry.mutex.Unlock()
				return nil, fmt.Errorf("enemyGravityOrbDelete: %w", err)
			}
			packets = append(packets, deletePacket)
		}
		err := peerSession.zone.NPCs().Despawn(objectIDs)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("enemyGravityOrbDespawn: %w", err)
		}
	}
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	if statDelta.PVEDamageTaken > 0 {
		err := e.runtime.stats.Record(context.Background(), peerSession.binding, statDelta)
		if err != nil && e.runtime.logger != nil {
			e.runtime.logger.Printf("Gravity orb damage stats user=%d: %v", peerSession.binding.UserID, err)
		}
	}
	return packets, nil
}

func (e campaignNPCGravityOrbSchedule) explodeLocked(
	member *gameplayPeerSession, source zonenpc.Snapshot,
) ([][]byte, sporenet.PlayerStatDelta, error) {
	statDelta := sporenet.PlayerStatDelta{}
	fieldPacket, err := marshalGravityField(source.Plan.ObjectID, zonenpc.GravityField{})
	if err != nil {
		return nil, statDelta, fmt.Errorf("enemyGravityOrbDeactivate: %w", err)
	}
	removePacket, err := npcraknet.GravityOrbEffectRemoval(source.Plan.ObjectID)
	if err != nil {
		return nil, statDelta, fmt.Errorf("enemyGravityOrbEffectRemove: %w", err)
	}
	effectPacket, err := raknet.MarshalApplication(raknet.ServerEventMessage{
		ObjectID: source.Plan.ObjectID, Asset: util.HashID("gravity_orb_explode.ServerEventDef"),
	})
	if err != nil {
		return nil, statDelta, fmt.Errorf("enemyGravityOrbExplosion: %w", err)
	}
	packets := [][]byte{fieldPacket, removePacket, effectPacket}
	profile := zonenpc.GravityOrbExplosionProfile(e.run.profile)
	timestamp := e.run.spawnTimestamp + uint64(e.run.profile.Lifetime/time.Millisecond)
	for _, target := range member.zone.LiveNPCTargets() {
		if target.HitPoint <= 0 || !zonegeometry.ContainsSphereStrict(source.Plan.Position, target.Position, profile.Radius+member.zone.NPCTargetSpatialRadius(target)) {
			continue
		}
		plan, err := zonenpc.PlanAreaAttackWithProfile(source, target.ObjectID, target.Position, profile)
		if err != nil {
			return packets, statDelta, fmt.Errorf("enemyGravityOrbPlan: %w", err)
		}
		result, err := zonenpc.CommitAttack(member.zone.NPCRandom(), plan,
			source.EffectiveCriticalRating(), e.runtime.program.Critical)
		if err != nil {
			return packets, statDelta, fmt.Errorf("enemyGravityOrbDamageRoll: %w", err)
		}
		hitPackets, hitStatDelta, isApplied, err := e.runtime.applyEnemyAreaAttackDamage(member,
			e.generation, plan, result, timestamp)
		packets = append(packets, hitPackets...)
		statDelta.PVEDamageTaken += hitStatDelta.PVEDamageTaken
		if err != nil {
			return packets, statDelta, fmt.Errorf("enemyGravityOrbDamage: %w", err)
		}
		if !isApplied {
			continue
		}
		liveTarget, isLive := member.zone.NPCTarget(target.ObjectID)
		if !isLive || liveTarget.HitPoint <= 0 || liveTarget.HitPoint >= target.HitPoint {
			continue
		}
		movementPackets, err := e.runtime.applyEnemyForcedMovement(member, plan, liveTarget, timestamp)
		if err != nil {
			return packets, statDelta, fmt.Errorf("enemyGravityOrbKnockback: %w", err)
		}
		packets = append(packets, movementPackets...)
	}
	return packets, statDelta, nil
}

func (e campaignNPCGravityOrbSchedule) next() ([][]byte, error) {
	timestamp := e.timestamp + uint64(e.nextDelay/time.Millisecond)
	if e.isCorruptor {
		step := campaignNPCFirstActionStep{
			runtime: e.runtime, packet: e.packet, sessionKey: e.sessionKey,
			generation: e.generation, objectID: e.sourceID,
			actionGeneration: e.actionGeneration, timestamp: timestamp,
		}
		return step.produce()
	}
	packets, err := e.runtime.producePolarisPhaseTransition(
		e.packet, e.sessionKey, e.generation, e.sourceID, e.actionGeneration, timestamp,
	)
	if err != nil {
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.sourceID, e.actionGeneration)
		return nil, fmt.Errorf("enemyGravityOrbNext: %w", err)
	}
	return packets, nil
}

func (r campaignNPCActionRuntime) producePolarisGravityOrb(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, error) {
	return r.producePolarisGravityOrbAt(packet, sessionKey, generation, objectID, timestamp, 0)
}

func (r campaignNPCActionRuntime) producePolarisGravityOrbAt(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64, targetObjectID uint32,
) ([][]byte, error) {
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.isCampaignNPCSourceActive(generation, objectID)
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	npc, isNPCFound := peerSession.zone.NPCs().NPC(objectID)
	if targetObjectID == 0 {
		targetObjectID = npc.TargetObjectID
	}
	target, isTargetFound := peerSession.campaignNPCAttackTarget(
		generation, objectID, targetObjectID,
	)
	if !isNPCFound || npc.IsDefeated || !isTargetFound {
		r.registry.mutex.Unlock()
		r.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	profile, isProfileFound := zonenpc.ZelemGravityOrbProfile(npc.Plan.NounName)
	isCorruptor := false
	if !isProfileFound {
		profile, isProfileFound = zonenpc.ScaldronBossGravityOrbProfile(
			npc.Plan.NounName,
		)
		isCorruptor = isProfileFound
	}
	if !isProfileFound {
		r.registry.mutex.Unlock()
		r.releaseAction(sessionKey, generation, objectID)
		return nil, errors.New("enemy Polaris gravity orb profile unavailable")
	}
	if !isCorruptor && !peerSession.isPolarisOrbReady(objectID, npc.ActionGeneration, timestamp) {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	firstObjectID, err := peerSession.zone.ReserveObjectIDs(1)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("enemyGravityOrbReserve: %w", err)
	}
	orbProfile, profileErr := zonedifficulty.ProjectOwnedSummon(peerSession.zone.DirectorDefinition(), profile.NounName)
	if profileErr != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("orbClass: %w", profileErr)
	}
	footprintRadius, footprintErr := r.program.FootprintRadius(profile.NounName)
	if footprintErr != nil || footprintRadius <= 0 {
		footprintRadius = 0.5
	}
	orbProfile.FootprintRadius = footprintRadius
	isOrbDropAuthored := orbProfile.IsClassKnown && len(orbProfile.DropTypes) != 0 &&
		zoneloot.IsNPCDropAllowed(orbProfile.DropTypes, zoneloot.NPCDropOrb)
	orbPlan := zonenpc.SpawnPlan{
		OwnerObjectID: objectID, NounName: profile.NounName, NPCProfile: orbProfile,
		// Combat defeat can use the authored class drop. Expiry still despawns
		// directly and never enters the NPC death reward route.
		IsFixture: true, IsLootSuppressed: !isOrbDropAuthored, IsExperienceSuppressed: true, IsEncounterAuxiliary: true,
	}
	profile = profile.WithPassiveRank(zonenpc.EffectivePassiveRank(orbPlan))
	run := &campaignNPCGravityOrbRun{
		sourceID: objectID, actionGeneration: npc.ActionGeneration, firstOrbID: firstObjectID,
		spawnTimestamp: timestamp + uint64(profile.Cast.HitDelay/time.Millisecond),
		targetObjectID: target.ObjectID, sourcePosition: npc.Plan.Position,
		profile: profile, orbPlan: orbPlan,
	}
	if peerSession.campaignNPCGravityOrbs == nil {
		peerSession.campaignNPCGravityOrbs = make(map[uint32]*campaignNPCGravityOrbRun)
	}
	peerSession.campaignNPCGravityOrbs[firstObjectID] = run
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()

	plan := zonenpc.AttackPlan{
		SourceObjectID: objectID, TargetObjectID: target.ObjectID,
		ActionGeneration: npc.ActionGeneration,
		SourcePosition:   npc.Plan.Position, TargetPosition: target.Position,
		Profile: profile.Cast,
	}
	startPackets, err := r.startNPCAttack(sessionKey, generation, plan, timestamp)
	if err != nil {
		r.discardGravityOrbRun(sessionKey, generation, run)
		return nil, fmt.Errorf("enemyGravityOrbStart: %w", err)
	}
	if len(startPackets) == 0 {
		r.discardGravityOrbRun(sessionKey, generation, run)
		return nil, nil
	}
	schedule := campaignNPCGravityOrbSchedule{
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, sourceID: objectID,
		actionGeneration: npc.ActionGeneration, timestamp: timestamp,
		nextDelay:   profile.Cast.ReleaseDelay,
		isCorruptor: isCorruptor, run: run,
	}
	spawnDelay := profile.Cast.HitDelay
	producers := []raknet.ScheduledPacketProducer{
		{Delay: spawnDelay, Produce: schedule.spawn},
		{Delay: spawnDelay + profile.ActivationDelay, Produce: schedule.stable},
		{Delay: spawnDelay + profile.InstabilityDelay, Produce: schedule.unstable},
		{Delay: spawnDelay + profile.Lifetime, Produce: schedule.expire},
		{Delay: schedule.nextDelay, Produce: schedule.next},
	}
	firstPullDelay := spawnDelay + profile.ActivationDelay + projectileGravityInterval
	orbEndDelay := spawnDelay + profile.Lifetime
	for delay := firstPullDelay; delay < orbEndDelay; delay += projectileGravityInterval {
		step := campaignNPCGravityOrbPullStep{schedule: schedule}
		producers = append(producers, raknet.ScheduledPacketProducer{
			Delay: delay, Produce: step.produce,
		})
	}
	if !isCorruptor {
		firstTick := spawnDelay + profile.ActivationDelay + profile.LifecyclePollPeriod
		lastTick := spawnDelay + profile.InstabilityDelay
		for delay := firstTick; delay <= lastTick && delay < orbEndDelay; delay += profile.CooldownModifyPeriod {
			step := polarisOrbCooldownStep{schedule: schedule, timestamp: timestamp + uint64(delay/time.Millisecond)}
			producers = append(producers, raknet.ScheduledPacketProducer{Delay: delay, Produce: step.produce})
		}
	}
	sortScheduledPacketProducersByDelay(producers)
	cancel, err := scheduleNPCProducers(r.registry, packet, producers)
	if err == nil && cancel == nil {
		err = errors.New("nil cancellation")
	}
	if err != nil {
		r.discardGravityOrbRun(sessionKey, generation, run)
		r.releaseAction(sessionKey, generation, objectID)
		return nil, fmt.Errorf("enemyGravityOrbSchedule: %w", err)
	}
	r.registry.mutex.Lock()
	current, isFound := r.registry.sessions[sessionKey]
	isCurrent = schedule.isCurrent(current, isFound)
	if isCurrent {
		run.cancel = cancel
	}
	r.registry.mutex.Unlock()
	if !isCurrent {
		cancel()
		return nil, nil
	}
	return startPackets, nil
}

func (r campaignNPCActionRuntime) discardGravityOrbRun(
	sessionKey string, generation uint64, run *campaignNPCGravityOrbRun,
) {
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	if isFound && peerSession.generation == generation && peerSession.campaignNPCGravityOrbs[run.firstOrbID] == run {
		delete(peerSession.campaignNPCGravityOrbs, run.firstOrbID)
		r.registry.sessions[sessionKey] = peerSession
	}
	r.registry.mutex.Unlock()
}
