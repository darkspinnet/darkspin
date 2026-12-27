package gameplay

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/sporenet"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zonenavigation "github.com/darkspinnet/darkspin/server/zone/navigation"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

const (
	arcturusLaunchProtectionDelay = time.Second
	arcturusLaunchHitDelay        = 9200 * time.Millisecond
	// Build 103 launch chunk 569 lands at 9 s, then waits the 1.083 s landing animation.
	arcturusLaunchDuration = 10083 * time.Millisecond
)

type campaignArcturusLaunch struct {
	runtime          campaignNPCActionRuntime
	packet           raknet.Packet
	sessionKey       string
	generation       uint64
	objectID         uint32
	actionGeneration uint64
	timestamp        uint64
	state            *campaignArcturusState
	startedAt        time.Time
	protectedUntil   time.Time
}

type campaignArcturusLaunchStep struct {
	run   *campaignArcturusLaunch
	phase int
}

func (e *gameplaySessionRegistry) retargetArcturusLaunchLocked(member *gameplayPeerSession, sourceID, targetID uint32) {
	if member.zone == nil || sourceID == 0 || targetID == 0 || sourceID == targetID {
		return
	}
	// Chunk 569 samples fresh player slots during flight. Releasing the old target would cancel the landing.
	for _, controller := range e.sessions {
		if controller.zone != member.zone {
			continue
		}
		for objectID, state := range controller.campaignArcturusStates {
			if state == nil || state.zone != member.zone || state.launch == nil ||
				state.launch.generation != controller.generation {
				continue
			}
			member.zone.NPCs().RetargetArcturusLaunch(objectID, state.launch.actionGeneration, sourceID, targetID,
				zonenpc.ActionOwner{UserID: member.binding.UserID, PeerGeneration: member.generation})
		}
	}
}

func (e campaignNPCActionRuntime) produceArcturusLaunch(packet raknet.Packet, sessionKey string,
	generation uint64, objectID uint32, timestamp uint64,
) ([][]byte, bool, error) {
	e.registry.mutex.Lock()
	current, isFound := e.registry.sessions[sessionKey]
	if !isFound || !current.isCampaignNPCSourceActive(generation, objectID) {
		e.registry.mutex.Unlock()
		return nil, false, nil
	}
	state := current.campaignArcturusStates[objectID]
	if state == nil || state.zone != current.zone {
		e.registry.mutex.Unlock()
		return nil, false, nil
	}
	if state.launch != nil {
		if current.isCampaignNPCSourceGenerationActive(generation, objectID, state.launch.actionGeneration) {
			e.registry.mutex.Unlock()
			return nil, true, nil
		}
		current.zone.NPCs().ClearIntangible(objectID, state.launch.protectedUntil)
		state.nextLaunch = state.launch.timestamp + 30000
		state.launch = nil
	}
	if timestamp < state.nextLaunch {
		e.registry.mutex.Unlock()
		return nil, false, nil
	}
	boss, isBossFound := current.zone.NPCs().NPC(objectID)
	if !isBossFound || boss.IsDefeated || current.zone.NPCs().StunRemaining(objectID, e.now()) > 0 {
		e.registry.mutex.Unlock()
		return nil, false, nil
	}
	if packet.ScheduleFunc == nil || (packet.ScheduleGroupResult == nil && packet.ScheduleGroup == nil) {
		e.registry.mutex.Unlock()
		return nil, true, errors.New("arcturus launch scheduler unavailable")
	}
	// The client runs one agent-owned ability at a time. Retire the previous
	// cast's delayed animation/hit callbacks before publishing the launch pose.
	var isSuperseded bool
	boss, isSuperseded = current.zone.NPCs().SupersedeAction(objectID, boss.ActionGeneration)
	if !isSuperseded {
		e.registry.mutex.Unlock()
		return nil, true, nil
	}
	startedAt := e.now()
	run := &campaignArcturusLaunch{runtime: e, packet: packet.Autonomous(),
		sessionKey: sessionKey, generation: generation, objectID: objectID,
		actionGeneration: boss.ActionGeneration,
		timestamp:        timestamp, state: state, startedAt: startedAt, protectedUntil: startedAt.Add(arcturusLaunchDuration)}
	state.launch = run
	e.registry.mutex.Unlock()
	animation, err := npcraknet.AnimationState(objectID, "ctd_boss_tc_attack1_launch", timestamp)
	if err != nil {
		run.abort()
		return nil, true, fmt.Errorf("arcturusLaunchAnimation: %w", err)
	}
	startPackets, err := npcraknet.StopAtPose(objectID, boss.Plan.Position, boss.Facing)
	if err != nil {
		run.abort()
		return nil, true, fmt.Errorf("arcturusLaunchStop: %w", err)
	}
	producers := make([]raknet.ScheduledPacketProducer, 0, 17)
	for phase := 0; phase < 17; phase++ {
		// Build-103 launch animation owns the airborne presentation. Its Lua
		// does not hide the actor; do not suppress its native model/render state.
		if phase == 1 {
			continue
		}
		delay := arcturusLaunchProtectionDelay
		switch {
		case phase >= 2 && phase <= 13:
			delay = 1500*time.Millisecond + time.Duration(phase-2)*500*time.Millisecond
		case phase == 14:
			delay = 9000 * time.Millisecond
		case phase == 15:
			delay = arcturusLaunchHitDelay
		case phase == 16:
			delay = arcturusLaunchDuration
		}
		step := campaignArcturusLaunchStep{run: run, phase: phase}
		producers = append(producers, raknet.ScheduledPacketProducer{Delay: delay, Produce: step.produce})
	}
	sortScheduledPacketProducersByDelay(producers)
	cancel, err := scheduleNPCProducers(e.registry, run.packet, producers)
	if err == nil && cancel == nil {
		err = errors.New("nil cancellation")
	}
	if err != nil {
		run.abort()
		return nil, true, fmt.Errorf("arcturusLaunchSchedule: %w", err)
	}
	return append(startPackets, animation), true, nil
}

func (e *campaignArcturusLaunch) abort() {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	current, isFound := e.runtime.registry.sessions[e.sessionKey]
	if isFound && current.generation == e.generation && current.zone == e.state.zone &&
		current.campaignArcturusStates[e.objectID] == e.state && e.state.launch == e {
		e.state.launch = nil
		current.zone.NPCs().ClearIntangible(e.objectID, e.protectedUntil)
		// SupersedeAction retired the previous cast before launch preparation.
		// Failed preparation owns no next producer; release only that new cast
		// so the encounter loop can reacquire it without touching a replacement.
		current.zone.NPCs().ReleaseActionGeneration(e.objectID, zonenpc.ActionOwner{
			UserID: current.binding.UserID, PeerGeneration: e.generation,
		}, e.actionGeneration)
	}
}

func (e campaignArcturusLaunchStep) produce() ([][]byte, error) {
	run := e.run
	run.runtime.registry.mutex.Lock()
	current, isFound := run.runtime.registry.sessions[run.sessionKey]
	if !isFound || current.generation != run.generation || current.isZoneTerminal() ||
		current.zone != run.state.zone || current.campaignArcturusStates[run.objectID] != run.state || run.state.launch != run {
		run.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	boss, isBossFound := current.zone.NPCs().NPC(run.objectID)
	if !isBossFound {
		run.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	if !boss.IsActionStarted || boss.ActionGeneration != run.actionGeneration ||
		boss.ActionOwner != (zonenpc.ActionOwner{UserID: current.binding.UserID, PeerGeneration: run.generation}) {
		run.runtime.registry.mutex.Unlock()
		// Landing and combat resume belong to this exclusive launch, not a
		// newer action. Abort removes only its state and exact protection lease.
		run.abort()
		return nil, nil
	}
	isAlive := !boss.IsDefeated && boss.HitPoint > 0
	if !isAlive {
		// A delayed landing must never reveal a dead boss or replace its death
		// pose. Death owns visibility, corpse fading and removal from here.
		run.state.launch = nil
		current.zone.NPCs().ClearIntangible(run.objectID, run.protectedUntil)
		run.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	packets := make([][]byte, 0)
	var err error
	switch {
	case e.phase == 0:
		purge, cleanseErr := run.runtime.registry.purgeCampaignNPCDebuffsLocked(current, run.objectID, run.runtime.modifierPool)
		packets = append(packets, purge.packets...)
		current = run.runtime.registry.sessions[run.sessionKey]
		if cleanseErr != nil {
			run.runtime.logger.Printf("Arcturus launch cleanse incomplete source=%d: %v", run.objectID, cleanseErr)
		}
		err = current.zone.NPCs().ApplyIntangible(run.objectID, run.protectedUntil)
	case e.phase >= 2 && e.phase <= 13:
		packets, err = run.dropMissile(&current, boss, run.timestamp+1500+uint64(e.phase-2)*500)
	case e.phase == 14:
		if run.state.turret != nil {
			turret, isTurretFound := current.zone.NPCs().NPC(run.state.turret.objectID)
			if !isTurretFound || turret.IsDefeated {
				run.state.turret = nil
			}
		}
		if zonenpc.ArcturusRank(boss.Plan.NounName) > 1 && run.state.turret == nil {
			// Chunk 569 invokes TurretCheck after its missile phase, just
			// before landing. A dead turret is not recreated by passive ticks.
			owner := campaignArcturusSpawnStep{runtime: run.runtime, packet: run.packet,
				sessionKey: run.sessionKey, generation: run.generation, objectID: run.objectID,
				timestamp: run.timestamp + 9000, state: run.state}
			turretPackets, turretErr := owner.startTurret(&current, boss)
			if turretErr != nil {
				run.runtime.logger.Printf("Arcturus landing turret omitted source=%d: %v", run.objectID, turretErr)
			}
			packets = append(packets, turretPackets...)
		}
		position := run.state.center
		err = current.zone.NPCs().SetPosition(run.objectID, position)
		if err == nil {
			var packet []byte
			packet, err = raknet.MarshalApplication(raknet.ObjectPositionUpdateMessage{ObjectID: run.objectID,
				PositionX: position.X, PositionY: position.Y, PositionZ: position.Z})
			packets = append(packets, packet)
		}
		if err == nil {
			var packet []byte
			packet, err = npcraknet.RestorePose(run.objectID, position, boss.Facing)
			packets = append(packets, packet)
			if err == nil {
				packet, err = npcraknet.AnimationState(run.objectID, "ctd_boss_tc_attack1_land", run.timestamp+9000)
				packets = append(packets, packet)
			}
		}
	case e.phase == 15:
		rankOffset := float32(max(0, zonenpc.ArcturusRank(boss.Plan.NounName)-1)) * 10
		profile := zonenpc.ActionProfile{AbilityName: "CitadelBossLaunch", Family: zonenpc.ActionCone,
			MinimumDamage: 20 + rankOffset, MaximumDamage: 30 + rankOffset, Radius: 1 + boss.Plan.NPCProfile.FootprintRadius,
			// Build-103 Launch chunk 569 requests Deploy_Knockback (modifier 484).
			ModifierName: "Deploy_Knockback", ForcedMovementReactionName: "react_knockback",
			ForcedMovementDistance: 4, ForcedMovementSpeed: 12,
			DescriptorMask: 64, DamageSource: 0, DamageType: 0, IsDamageProfileKnown: true}
		packets, err = run.areaDamage(&current, boss, boss.Plan.Position, profile, run.timestamp+uint64(arcturusLaunchHitDelay/time.Millisecond))
	case e.phase == 16:
		current.zone.NPCs().ClearIntangible(run.objectID, run.protectedUntil)
		run.state.launch = nil
		run.state.nextLaunch = run.timestamp + 30000
	}
	run.runtime.registry.sessions[run.sessionKey] = current
	run.runtime.registry.mutex.Unlock()
	if err != nil {
		// Keep the already-scheduled reveal and combat-resume steps alive even
		// if one missile or presentation update cannot be produced.
		run.runtime.logger.Printf("Arcturus launch phase omitted source=%d phase=%d: %v", run.objectID, e.phase, err)
		return packets, nil
	}
	if e.phase == 16 {
		return run.runtime.produceEnemyCone(run.packet, run.sessionKey, run.generation, run.objectID,
			run.timestamp+uint64(arcturusLaunchDuration/time.Millisecond))
	}
	return packets, nil
}

type campaignArcturusMissile struct {
	launch             *campaignArcturusLaunch
	zone               *zone.Zone
	startedAt          time.Time
	flightDelay        time.Duration
	direction          sim.Position
	projectile         *abilityraknet.ProjectileRun
	position           game.Vec3
	timestamp          uint64
	shadowObjectID     uint32
	projectileObjectID uint32
	retirement         *campaignProjectileRetirement
}

func (e *campaignArcturusLaunch) dropMissile(current *gameplayPeerSession, boss zonenpc.Snapshot, timestamp uint64) ([][]byte, error) {
	targets := make([]zone.NPCTarget, 0)
	for _, target := range current.zone.LiveNPCTargets() {
		if target.IsHero {
			targets = append(targets, target)
		}
	}
	if len(targets) == 0 {
		return nil, nil
	}
	// Native Lua samples one of five player slots; empty slots scatter a
	// missile around the boss instead of making every drop target a hero.
	selected := int(current.zone.NPCRandom().Float64() * 5)
	target := targets[0]
	position := boss.Plan.Position
	if selected < len(targets) {
		target = targets[selected]
		position = target.Position
	} else {
		angle := current.zone.NPCRandom().Float64() * 2 * math.Pi
		distance := current.zone.NPCRandom().Float64() * 12
		position.X += float32(math.Cos(angle) * distance)
		position.Y += float32(math.Sin(angle) * distance)
	}
	projected, isProjected, err := zonenavigation.ProjectPosition(current.zone.Navigation(), position, 0.5)
	if err != nil {
		return nil, fmt.Errorf("missileGround: %w", err)
	}
	if isProjected {
		position = projected
	}
	if current.zone.Navigation() != nil && !isProjected {
		return nil, nil
	}
	objectID, err := current.reserveCampaignProjectileIDs(2, 2000)
	if err != nil {
		return nil, fmt.Errorf("missileReserve: %w", err)
	}
	shadowObjectID := objectID + 1
	shadowPacket, err := raknet.MarshalApplication(raknet.ObjectCreateMessage{
		ObjectID: shadowObjectID, Noun: util.HashID("TabulaRasa.Noun"),
		PositionX: position.X, PositionY: position.Y, PositionZ: position.Z,
		Scale: 1, OwnerID: boss.Plan.ObjectID, IsCollisionEnabled: false,
	})
	if err != nil {
		return nil, fmt.Errorf("missileShadowCreate: %w", err)
	}
	shadowEffect, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
		Slot: 1, ObjectID: shadowObjectID, IsForceAttached: true,
		Asset: util.HashID("citadel_boss_missile_shadow.ServerEventDef"),
	})
	if err != nil {
		return nil, fmt.Errorf("missileShadowEffect: %w", err)
	}
	origin := position
	const fallHeight = 30
	// Build 103 chunk 444 offsets the spawn and normalizes (-0.01, -0.01, -1).
	origin.X += 0.01
	origin.Y += 0.01
	origin.Z += fallHeight
	axis := game.Vec3{X: -0.01, Y: -0.01, Z: -1}
	direction := sim.Position(axis.Scale(1 / axis.Length()))
	rank := zonenpc.EffectiveNPCRank(boss.Plan)
	speed := [...]float32{15, 20, 25}[rank-1]
	fallDelay := time.Duration(float64(fallHeight) / float64(-direction.Z*speed) * float64(time.Second))
	ability := sim.AbilityDefinition{Name: "CitadelBossMissile", Kind: sim.AbilityKindProjectile,
		ProjectileNoun: "Ability_Fireball.Noun", TrailEffectName: "citadel_boss_missile.ServerEventDef",
		ImpactEffectName: "citadel_boss_missile_impact.ServerEventDef", Speed: speed, Distance: 31,
		Cooldown: time.Second, ReleaseDelay: fallDelay + 100*time.Millisecond, Range: 40, MinimumDamage: 12, MaximumDamage: 18}
	projectile, packets, err := abilityraknet.NewProjectileRun(abilityraknet.ProjectileInput{
		StartedAt: e.runtime.now(), Ability: ability, ActorObjectID: boss.Plan.ObjectID, TargetObjectID: target.ObjectID,
		ProjectileObjectID: objectID, ActorPosition: sim.Position(origin), TargetPosition: sim.Position(position),
		ImpactPosition: sim.Position(position), ActorFacing: direction, CollisionDelay: fallDelay,
		LaunchPose:  &sim.ProjectileLaunchPose{Position: sim.Position(origin), Direction: direction},
		IsDirectHit: true, IsCollisionExternallyDriven: true, Damage: 1, TargetHitPoint: target.HitPoint,
		SourceTime:             timestamp,
		IsActivationSuppressed: true, IsTurnSuppressed: true, IsCooldownSuppressed: true, IsReleaseSuppressed: true})
	if err != nil {
		return nil, fmt.Errorf("missileRun: %w", err)
	}
	shotPackets, err := projectile.Advance(context.Background(), 0)
	if err != nil {
		projectile.Stop()
		return nil, fmt.Errorf("missileLaunch: %w", err)
	}
	step := campaignArcturusMissile{launch: e, zone: current.zone, startedAt: e.runtime.now(), direction: direction, projectile: projectile, position: position, timestamp: timestamp,
		shadowObjectID: shadowObjectID, projectileObjectID: objectID,
		retirement: &campaignProjectileRetirement{originalZone: current.zone, generation: e.generation, objectID: objectID, run: projectile},
	}
	cleanupPackets, cleanupErr := step.cleanupPackets()
	if cleanupErr != nil {
		projectile.Stop()
		return nil, fmt.Errorf("missileCleanupPrepare: %w", cleanupErr)
	}
	step.retirement.extraPackets = cleanupPackets[:2]
	step.retirement.arcturusMissile = &step
	err = current.trackCampaignNPCProjectile(objectID, projectile)
	if err != nil {
		projectile.Stop()
		return nil, fmt.Errorf("missileTrack: %w", err)
	}
	err = scheduleNPCProducer(e.runtime.registry, e.packet, 50*time.Millisecond, step.pollTracked)
	if err != nil {
		current.untrackCampaignNPCProjectile(objectID, projectile)
		projectile.Stop()
		return nil, fmt.Errorf("missileSchedule: %w", err)
	}
	packets = append(packets, shadowPacket, shadowEffect)
	packets = append(packets, shotPackets...)
	e.runtime.registry.sessions[e.sessionKey] = *current
	e.runtime.registry.queueCampaignProjectilePublicationLocked(step.retirement, e.sessionKey, packets)
	e.runtime.registry.admitCampaignProjectilePublicationLocked(step.retirement, e.sessionKey)
	*current = e.runtime.registry.sessions[e.sessionKey]
	return nil, nil
}

func (e campaignArcturusMissile) impact() ([][]byte, error) {
	run := e.launch
	run.runtime.registry.mutex.Lock()
	defer run.runtime.registry.mutex.Unlock()
	return e.impactLocked()
}

func (e campaignArcturusMissile) impactLocked() ([][]byte, error) {
	run := e.launch
	current, isFound := run.runtime.registry.sessions[run.sessionKey]
	if e.retirement != nil && (e.retirement.isRetired || e.retirement.isRetirementPending) {
		return nil, nil
	}
	if !isFound || current.generation != run.generation || current.zone != e.zone {
		e.projectile.Stop()
		return nil, nil
	}
	if current.isZoneTerminal() || current.campaignNPCProjectiles[e.projectileObjectID] != e.projectile {
		e.projectile.Stop()
		return e.cleanupPackets()
	}
	current.untrackCampaignNPCProjectile(e.projectileObjectID, e.projectile)
	run.runtime.registry.sessions[run.sessionKey] = current
	// Build cleanup independently of the simulator result so an impact error
	// cannot strand either the falling object or its ground marker.
	cleanupPackets, err := e.cleanupPackets()
	if err != nil {
		e.projectile.Stop()
		return nil, fmt.Errorf("missileCleanup: %w", err)
	}
	packets, resolveErr := e.projectile.ResolveCollision(context.Background(), e.flightDelay, true, false, 0,
		0, false, sim.Position(e.position), e.direction)
	e.projectile.Stop()
	if resolveErr != nil {
		run.runtime.logger.Printf("Arcturus missile impact omitted projectile=%d: %v", e.projectileObjectID, resolveErr)
		return cleanupPackets, nil
	}
	// Successful resolution already deletes the projectile. Only the shadow
	// needs explicit removal in that case.
	packets = append(packets, cleanupPackets[:2]...)
	boss, isBossFound := current.zone.NPCs().NPC(run.objectID)
	if !isBossFound || boss.IsDefeated {
		return packets, nil
	}
	profile := zonenpc.ActionProfile{AbilityName: "CitadelBossMissile", Family: zonenpc.ActionCone,
		MinimumDamage: 12, MaximumDamage: 18, DamageCoefficient: 0.05, Radius: 4,
		ImpactEffectName: "citadel_boss_missile_hit.ServerEventDef",
		DescriptorMask:   9352, DamageSource: 1, DamageType: 0, IsDamageProfileKnown: true}
	hitPackets, err := run.areaDamage(&current, boss, e.position, profile, e.timestamp)
	run.runtime.registry.sessions[run.sessionKey] = current
	if err != nil {
		return packets, fmt.Errorf("missileDamage: %w", err)
	}
	return append(packets, hitPackets...), nil
}

func (e *campaignArcturusLaunch) areaDamage(current *gameplayPeerSession, boss zonenpc.Snapshot,
	position game.Vec3, profile zonenpc.ActionProfile, timestamp uint64,
) ([][]byte, error) {
	packets := make([][]byte, 0)
	statDelta := sporenet.PlayerStatDelta{}
	for _, target := range current.zone.LiveNPCTargets() {
		updated, err := e.runtime.pursuit.advanceTargetPoseAtLocked(*current, target.ObjectID, e.runtime.now())
		if err != nil {
			return nil, fmt.Errorf("arcturusAreaPose: %w", err)
		}
		*current = updated
	}
	for _, target := range current.zone.LiveNPCTargets() {
		if target.Position.Sub(position).Length() > profile.Radius+target.FootprintRadius {
			continue
		}
		plan, err := zonenpc.PlanAreaAttackWithProfile(boss, target.ObjectID, target.Position, profile)
		if err != nil {
			return nil, fmt.Errorf("arcturusAreaPlan: %w", err)
		}
		plan.SourcePosition = position
		result, err := zonenpc.CommitAttack(current.zone.NPCRandom(), plan, boss.EffectiveCriticalRating(), e.runtime.program.Critical)
		if err != nil {
			return nil, fmt.Errorf("arcturusAreaRoll: %w", err)
		}
		hitPackets, targetStatDelta, isApplied, err := e.runtime.applyEnemyAreaAttackDamage(current, e.generation, plan, result, timestamp)
		if err != nil {
			return nil, fmt.Errorf("arcturusAreaHit: %w", err)
		}
		if isApplied {
			statDelta.PVEDamageTaken += targetStatDelta.PVEDamageTaken
		}
		packets = append(packets, hitPackets...)
		if !isApplied {
			continue
		}
		if profile.ImpactEffectName != "" {
			effectPacket, err := npcraknet.AttackImpact(plan)
			if err != nil {
				return packets, fmt.Errorf("arcturusHitEffect: %w", err)
			}
			packets = append(packets, effectPacket)
		}
		if profile.ForcedMovementDistance > 0 {
			liveTarget, isTargetFound := current.zone.NPCTarget(target.ObjectID)
			if !isTargetFound || liveTarget.HitPoint <= 0 || liveTarget.HitPoint >= target.HitPoint {
				continue
			}
			movementPackets, err := e.runtime.applyEnemyForcedMovement(current, plan, liveTarget, timestamp)
			if err != nil {
				return packets, fmt.Errorf("arcturusKnockback: %w", err)
			}
			packets = append(packets, movementPackets...)
		}
	}
	if statDelta != (sporenet.PlayerStatDelta{}) {
		err := e.runtime.stats.Record(context.Background(), current.binding, statDelta)
		if err != nil {
			e.runtime.logger.Printf("Arcturus area statistics omitted: %v", err)
		}
	}
	return packets, nil
}

func (e campaignArcturusMissile) cleanupPackets() ([][]byte, error) {
	shadowStop, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
		ObjectID: e.shadowObjectID, Slot: 1, IsRemovalRequested: true, IsHardStop: true,
	})
	if err != nil {
		return nil, fmt.Errorf("shadowStop: %w", err)
	}
	shadowDelete, err := raknet.MarshalApplication(raknet.ObjectDeleteMessage{ObjectID: []uint32{e.shadowObjectID}})
	if err != nil {
		return nil, fmt.Errorf("shadowDelete: %w", err)
	}
	projectileDelete, err := raknet.MarshalApplication(raknet.ObjectDeleteMessage{ObjectID: []uint32{e.projectileObjectID}})
	if err != nil {
		return nil, fmt.Errorf("projectileDelete: %w", err)
	}
	return [][]byte{shadowStop, shadowDelete, projectileDelete}, nil
}
