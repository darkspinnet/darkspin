package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonenavigation "github.com/darkspinnet/darkspin/server/zone/navigation"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

func planCampaignNPCZelemBlink(
	enemy zonenpc.Snapshot, targetObjectID uint32,
	targetPosition game.Vec3, targetFootprintRadius float32,
) (zonenpc.AttackPlan, error) {
	profile, isFound := zonenpc.ActionProfileForPlan(enemy.Plan)
	if !isFound || profile.Family != zonenpc.ActionZelemRanged ||
		profile.TeleportNormalDistance <= 0 {
		return zonenpc.AttackPlan{}, errors.New("enemy blink unsupported")
	}
	if enemy.IsDefeated || enemy.HitPoint <= 0 || targetObjectID == 0 ||
		enemy.TargetObjectID != targetObjectID {
		return zonenpc.AttackPlan{},
			errors.New("enemy blink target unavailable")
	}
	stopDistance, err := zoneaction.NPCStopDistance(
		profile.Range, enemy.Plan.NPCProfile.FootprintRadius,
		targetFootprintRadius,
	)
	if err != nil {
		return zonenpc.AttackPlan{},
			fmt.Errorf("enemyBlinkRange: %w", err)
	}
	profile.Range = stopDistance
	if zoneability.Distance(enemy.Plan.Position, targetPosition) >=
		profile.Range {
		return zonenpc.AttackPlan{},
			errors.New("enemy blink target out of range")
	}
	return zonenpc.AttackPlan{
		SourceObjectID: enemy.Plan.ObjectID, TargetObjectID: targetObjectID,
		ActionGeneration: enemy.ActionGeneration,
		SourcePosition:   enemy.Plan.Position, TargetPosition: targetPosition,
		Profile: profile,
	}, nil
}

type campaignZelemBlinkSchedule struct {
	startedAt  time.Time
	runtime    campaignNPCActionRuntime
	packet     raknet.Packet
	sessionKey string
	generation uint64
	objectID   uint32
	timestamp  uint64
	plan       zonenpc.AttackPlan
}

type campaignBarracudaShotCooldown struct {
	startedAt time.Time
	schedule  campaignNPCProjectileSchedule
}

func (e campaignBarracudaShotCooldown) pay() ([][]byte, error) {
	schedule := e.schedule
	runtime := schedule.runtime
	runtime.registry.mutex.RLock()
	defer runtime.registry.mutex.RUnlock()
	member, isFound := runtime.registry.sessions[schedule.sessionKey]
	now := runtime.now()
	if !isFound ||
		!member.isCampaignNPCSourceGenerationActive(schedule.generation, schedule.sourceObjectID, schedule.plan.ActionGeneration) ||
		!member.isCampaignNPCActionActiveAt(schedule.generation, schedule.sourceObjectID, now) {
		return nil, nil
	}
	member.zone.NPCs().PayBarracudaCooldown(schedule.plan, e.startedAt)
	return nil, nil
}

func (e campaignZelemBlinkSchedule) resume(
	timestamp uint64,
) ([][]byte, error) {
	packets, err := e.runtime.produceZelemBlink(
		e.packet, e.sessionKey, e.generation, e.objectID, timestamp,
	)
	if err != nil {
		return nil, fmt.Errorf("barracudaResume: %w", err)
	}
	return packets, nil
}

func (e campaignZelemBlinkSchedule) isCurrent() bool {
	e.runtime.registry.mutex.RLock()
	defer e.runtime.registry.mutex.RUnlock()
	current, isFound := e.runtime.registry.sessions[e.sessionKey]
	return isFound && current.isCampaignNPCSourceGenerationActive(
		e.generation, e.objectID, e.plan.ActionGeneration,
	)
}

func (e campaignZelemBlinkSchedule) retry() ([][]byte, error) {
	if !e.isCurrent() {
		return nil, nil
	}
	packets, err := e.resume(e.timestamp)
	if err != nil {
		return e.fail("barracudaRetry", err)
	}
	return packets, nil
}

func (e campaignZelemBlinkSchedule) wait(delay time.Duration) ([][]byte, error) {
	e.timestamp += uint64(delay / time.Millisecond)
	cancel, err := scheduleNPCProducers(e.runtime.registry, e.packet, []raknet.ScheduledPacketProducer{{
		Delay: delay, Produce: e.retry,
	}})
	if err != nil {
		return e.fail("barracudaWait", err)
	}
	if cancel == nil {
		return e.fail("barracudaWaitCancel", errors.New("gambit wait cancellation unavailable"))
	}
	return nil, nil
}

func (e campaignZelemBlinkSchedule) afterHit() ([][]byte, error) {
	e.timestamp += uint64(e.plan.Profile.HitDelay / time.Millisecond)
	return e.retry()
}

func (e campaignZelemBlinkSchedule) fail(step string, err error) ([][]byte, error) {
	e.runtime.releaseActionGeneration(e.sessionKey, e.generation,
		e.objectID, e.plan.ActionGeneration)
	return nil, fmt.Errorf("%s: %w", step, err)
}

func (e campaignZelemBlinkSchedule) hit() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	current, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && current.isCampaignNPCSourceGenerationActive(
		e.generation, e.objectID, e.plan.ActionGeneration,
	)
	if !isCurrent {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	if !current.isCampaignNPCActionActiveAt(e.generation, e.objectID, e.runtime.now()) {
		e.runtime.registry.mutex.Unlock()
		return e.afterHit()
	}
	current.zone.NPCs().PayBarracudaCooldown(e.plan, e.startedAt)
	var err error
	current, err = e.runtime.pursuit.advanceTargetPoseLocked(current, e.plan.TargetObjectID)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return e.fail("barracudaTargetPose", err)
	}
	e.runtime.registry.sessions[e.sessionKey] = current
	currentNPC, isNPCFound := current.zone.NPCs().NPC(e.objectID)
	target, isTargetFound := current.campaignNPCTarget(
		e.generation, currentNPC.TargetObjectID,
	)
	if !isNPCFound || !isTargetFound {
		e.runtime.registry.mutex.Unlock()
		e.runtime.releaseAction(e.sessionKey, e.generation, e.objectID)
		return nil, nil
	}
	plan, err := planCampaignNPCZelemBlink(
		currentNPC, target.ObjectID, target.Position, target.FootprintRadius,
	)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return e.afterHit()
	}
	destination, isDestinationFound, err := zonenavigation.RandomTargetTeleportDestination(
		current.zone.Navigation(), current.zone.NPCRandom(), currentNPC.Plan.Position,
		zonenavigation.RandomTeleportRequest{
			SourcePosition:  target.Position,
			FootprintRadius: currentNPC.NavigationRadius(),
			MinimumDistance: plan.Profile.TeleportMinimumDistance,
			NormalDistance:  plan.Profile.TeleportNormalDistance,
			MaximumDistance: plan.Profile.TeleportMaximumDistance,
		},
	)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return e.fail("barracudaLanding", err)
	}
	if !isDestinationFound {
		e.runtime.registry.mutex.Unlock()
		e.runtime.logger.Printf("RakNet Barracuda blink skipped source=%d target=%d reason=no reachable landing", e.objectID, target.ObjectID)
		return e.afterHit()
	}
	err = current.zone.NPCs().SetPosition(e.objectID, destination)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return e.fail("barracudaPosition", err)
	}
	current.zone.NPCs().ResetBarracudaShotCooldown(e.plan)
	shotProfile := zonenpc.ZelemRangedShotProfile()
	shotProfile.AbilityRank = 1 // Build 103 chunk 622 omits the seventh RequestAbility argument.
	shotProfile = zonenpc.ApplyAffixTiming(shotProfile, currentNPC.Plan)
	shotProfile.AnimationName = "zlm_minn_sp_1_attack1"
	e.runtime.registry.sessions[e.sessionKey] = current
	e.runtime.registry.mutex.Unlock()
	e.runtime.logger.Printf("RakNet Barracuda blink completed source=%d target=%d destination=%.3f,%.3f,%.3f; resuming ranged attack", e.objectID, target.ObjectID, destination.X, destination.Y, destination.Z)
	timestamp := e.timestamp + uint64(plan.Profile.HitDelay/time.Millisecond)
	packets, err := npcraknet.Blink(plan, destination, timestamp)
	if err != nil {
		return e.fail("barracudaTeleport", err)
	}
	shotPackets, err := e.runtime.produceZelemShotWithProfile(
		e.packet, e.sessionKey, e.generation, e.objectID, timestamp, shotProfile,
	)
	if err != nil {
		return e.fail("enemyZelemShot", err)
	}
	return append(packets, shotPackets...), nil
}

func (e campaignNPCActionRuntime) produceZelemBlink(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, error) {
	resume := campaignZelemBlinkSchedule{
		runtime: e, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, timestamp: timestamp,
	}
	isDeferred, err := e.pursuit.deferAction(
		packet, sessionKey, generation, objectID, timestamp,
		resume.resume,
	)
	if err != nil {
		return nil, fmt.Errorf("enemyZelemBlinkStun: %w", err)
	}
	if isDeferred {
		return nil, nil
	}
	e.registry.mutex.Lock()
	peerSession, isFound := e.registry.sessions[sessionKey]
	isCurrent := isFound &&
		peerSession.isCampaignNPCSourceActive(generation, objectID)
	if !isCurrent {
		e.registry.mutex.Unlock()
		return nil, nil
	}
	enemy, isEnemyFound := peerSession.zone.NPCs().NPC(objectID)
	if !isEnemyFound || enemy.IsDefeated {
		e.registry.mutex.Unlock()
		e.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	peerSession, err = e.pursuit.advanceTargetPoseLocked(peerSession, enemy.TargetObjectID)
	if err != nil {
		e.registry.mutex.Unlock()
		e.releaseActionGeneration(sessionKey, generation, objectID, enemy.ActionGeneration)
		return nil, fmt.Errorf("barracudaTargetPose: %w", err)
	}
	e.registry.sessions[sessionKey] = peerSession
	target, isTargetFound := peerSession.campaignNPCTarget(
		generation, enemy.TargetObjectID,
	)
	e.registry.mutex.Unlock()
	if !isTargetFound {
		e.releaseAction(sessionKey, generation, objectID)
		return nil, nil
	}
	resume.plan.ActionGeneration = enemy.ActionGeneration
	now := e.now()
	shotProfile := zonenpc.ApplyAffixTiming(zonenpc.ZelemRangedShotProfile(), enemy.Plan)
	_, shotPlanErr := zonenpc.PlanAttackWithProfile(
		enemy, target.ObjectID, target.Position, shotProfile, target.ActorFootprintRadius,
	)
	isShotReady := !now.Before(enemy.BarracudaShotReadyAt)
	blinkPlan, blinkErr := planCampaignNPCZelemBlink(
		enemy, target.ObjectID, target.Position, target.FootprintRadius,
	)
	isBlinkUsable := blinkErr == nil && !now.Before(enemy.BarracudaBlinkReadyAt)
	if isShotReady && (shotPlanErr == nil || !isBlinkUsable) {
		packets, shotErr := e.produceZelemShot(
			packet, sessionKey, generation, objectID, timestamp,
		)
		if shotErr != nil {
			e.releaseActionGeneration(sessionKey, generation, objectID, enemy.ActionGeneration)
			return nil, fmt.Errorf("barracudaFallbackShot: %w", shotErr)
		}
		return packets, nil
	}
	if !isBlinkUsable {
		readyAt := enemy.BarracudaShotReadyAt
		if blinkErr == nil && enemy.BarracudaBlinkReadyAt.Before(readyAt) {
			readyAt = enemy.BarracudaBlinkReadyAt
		}
		return resume.wait(readyAt.Sub(now))
	}
	startPackets, err := e.startNPCAttack(sessionKey, generation, blinkPlan, timestamp)
	if err != nil {
		e.releaseActionGeneration(sessionKey, generation, objectID, blinkPlan.ActionGeneration)
		return nil, fmt.Errorf("enemyZelemBlinkStart: %w", err)
	}
	if len(startPackets) == 0 {
		return nil, nil
	}
	schedule := campaignZelemBlinkSchedule{
		runtime: e, packet: packet, sessionKey: sessionKey,
		generation: generation, objectID: objectID, timestamp: timestamp,
		plan: blinkPlan, startedAt: now,
	}
	hitProducer := raknet.ScheduledPacketProducer{
		Delay: blinkPlan.Profile.HitDelay, Produce: schedule.hit,
	}
	// The hit hands ownership to the ranged attack chain. A second timer here
	// races that chain and can replace every shot with another blink.
	cancel, scheduleErr := scheduleNPCProducers(e.registry, packet,
		[]raknet.ScheduledPacketProducer{hitProducer},
	)
	if scheduleErr != nil {
		return schedule.fail("barracudaSchedule", scheduleErr)
	}
	if cancel == nil {
		return schedule.fail("barracudaCancel", errors.New("blink cancellation unavailable"))
	}
	return startPackets, nil
}
