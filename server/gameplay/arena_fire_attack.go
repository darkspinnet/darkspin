package gameplay

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

type arenaFirePetAttackStep struct {
	run            *fireTempestActiveRun
	pet            *arenaCombatPetRun
	plan           zonecompanion.Attack
	projectile     *abilityraknet.ProjectileRun
	ability        sim.AbilityDefinition
	flight         *sim.ProjectileFlight
	ghostContacts  ghostFormProjectileContacts
	launchPosition game.Vec3
	damage         float32
	critical       sim.CriticalProfile
	projectileID   uint32
	sourceTime     uint64
	launchDelay    time.Duration
	impactDelay    time.Duration
}

func (r campaignDamageRuntime) startArenaFireTempestPetAttack(
	packet raknet.Packet, sessionKey string, generation uint64, sourceTime uint64,
) ([][]byte, error) {
	r.registry.mutex.Lock()
	member, isFound := r.registry.sessions[sessionKey]
	run := member.fireTempestActive
	if !isFound || member.generation != generation || run == nil || run.arenaWorld == nil ||
		run.attack != nil || member.deployedObjectID != run.ownerObjectID ||
		member.deployedHitPoint() <= 0 || !member.isArenaCombatActive {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	match := r.registry.arenaMatches[run.arenaGameID]
	pet := run.arenaWorld.combatPets[run.petObjectID]
	if match == nil || !match.isCombatActive || match.abilityWorld != run.arenaWorld ||
		pet == nil || !pet.isPublished {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	ability := r.npc.program.FireTempestPetBasic
	if ability.ReleaseDelay < ability.HitDelay {
		ability.ReleaseDelay = ability.HitDelay
	}
	targets := r.registry.abilityTargetsLocked(run.runtime, member, ability, sourceTime).(*arenaAbilityTargets)
	startedAt := r.npc.now()
	plan, isPlanFound, err := r.registry.reserveCompanionAttackWithAuraLocked(
		member, run.arenaWorld.companion, pet.objectID, targets.visibleSnapshots(), ability.Range, startedAt, ability.Cooldown)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaFireReserve: %w", err)
	}
	if !isPlanFound {
		r.registry.mutex.Unlock()
		err = r.scheduleArenaFirePetPoll(packet, sessionKey, generation, sourceTime, fireTempestOwnerPoll)
		if err != nil {
			return nil, fmt.Errorf("arenaFireRetry: %w", err)
		}
		return nil, nil
	}
	target, isTargetFound := targets.NPC(plan.TargetObjectID)
	if !isTargetFound || target.IsDefeated || target.HitPoint <= 0 {
		run.arenaWorld.companion.ReleaseAttack(plan.ObjectID, plan.TargetObjectID)
		r.registry.mutex.Unlock()
		return nil, nil
	}
	geometry, _, err := campaignTargetProjectileGeometry(r.npc.program, target)
	if err != nil {
		run.arenaWorld.companion.ReleaseAttack(plan.ObjectID, plan.TargetObjectID)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaFireGeometry: %w", err)
	}
	geometry.ProjectileVolume = r.npc.program.ProjectileDefinition(ability.ProjectileNoun, 0).CreatureVolumeFor(false)
	projectileObjectID, err := r.registry.reserveAbilityObjectIDsLocked(&member, 1, 2000)
	if err != nil {
		run.arenaWorld.companion.ReleaseAttack(plan.ObjectID, plan.TargetObjectID)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaFireProjectileID: %w", err)
	}
	ability = applyCompanionAttackBuff(ability, plan)
	creature := member.binding.Creatures[member.deployedCreatureIndex]
	damageRange, err := fireTempestPetDamageRange(ability, creature)
	if err != nil {
		run.arenaWorld.companion.ReleaseAttack(plan.ObjectID, plan.TargetObjectID)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaFireDamageRange: %w", err)
	}
	damage, err := sim.SelectRankDamage(match.random, sim.DamageRange{
		Minimum: damageRange.Minimum, Maximum: damageRange.Maximum})
	if err != nil {
		run.arenaWorld.companion.ReleaseAttack(plan.ObjectID, plan.TargetObjectID)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaFireDamage: %w", err)
	}
	targetPosition := campaignProjectileAimPosition(plan.TargetPosition,
		target.Plan.NPCProfile.FootprintRadius, geometry)
	launchPosition := campaignProjectileLaunchPosition(plan.Position,
		targetPosition, fireTempestFallbackFootprint)
	facing := targetPosition.Sub(plan.Position)
	if facing.Length() > 0 {
		facing = facing.Scale(1 / facing.Length())
	}
	flight, err := sim.NewProjectileFlight(sim.ProjectileFlightInput{
		Position: sim.Position(launchPosition), Direction: sim.Position(facing),
		Volume: geometry.ProjectileVolume, Speed: ability.Speed, Acceleration: ability.Acceleration,
		MaximumDistance: ability.Distance,
	})
	if err != nil {
		run.arenaWorld.companion.ReleaseAttack(plan.ObjectID, plan.TargetObjectID)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaFireFlight: %w", err)
	}
	travelDuration := flight.Duration()
	impactDelay := ability.HitDelay + min(abilityraknet.ProjectileCollisionTick, travelDuration)
	endPosition := launchPosition.Add(facing.Scale(ability.Distance))
	actor, isActorFound := run.arenaWorld.companion.Snapshot(pet.objectID)
	if !isActorFound {
		run.arenaWorld.companion.ReleaseAttack(plan.ObjectID, plan.TargetObjectID)
		r.registry.mutex.Unlock()
		return nil, nil
	}
	projectile, packets, err := abilityraknet.NewProjectileRun(abilityraknet.ProjectileInput{
		Ability: ability, ActorObjectID: pet.objectID, TargetObjectID: plan.TargetObjectID,
		ProjectileObjectID: projectileObjectID, ActorPosition: sim.Position(plan.Position),
		TargetPosition: sim.Position(endPosition), ActorFacing: sim.Position(facing),
		ImpactPosition: sim.Position(endPosition), FootprintRadius: fireTempestFallbackFootprint,
		CollisionDelay: travelDuration, IsDirectHit: true, IsCollisionExternallyDriven: true,
		IsCollisionSampled: true, StartedAt: startedAt,
		Damage: damage, TargetHitPoint: plan.TargetHitPoint,
		ActorTeam: uint8(member.binding.Team), SourceTime: sourceTime,
		IsCooldownSuppressed: true, IsReleaseSuppressed: true,
	})
	if err != nil {
		run.arenaWorld.companion.ReleaseAttack(plan.ObjectID, plan.TargetObjectID)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaFireProjectile: %w", err)
	}
	isReleaseSet := run.arenaWorld.companion.SetAttackReleaseEnd(plan.ObjectID, plan.TargetObjectID,
		startedAt.Add(ability.ReleaseDelay))
	if !isReleaseSet {
		projectile.Stop()
		run.arenaWorld.companion.ReleaseAttack(plan.ObjectID, plan.TargetObjectID)
		r.registry.mutex.Unlock()
		return nil, errors.New("Arena Fire attack release unavailable")
	}
	run.attack = projectile
	run.attackTargetObjectID = plan.TargetObjectID
	run.isAttackLaunched = false
	pet.attackRevision++
	revision := pet.attackRevision
	r.registry.mutex.Unlock()
	step := arenaFirePetAttackStep{run: run, pet: pet, plan: plan, projectile: projectile,
		ability: ability, flight: flight, launchPosition: launchPosition,
		damage: damage, critical: sim.CriticalProfile{Rating: actor.MirroredAttributes.CriticalRating},
		projectileID: projectileObjectID,
		sourceTime:   sourceTime, launchDelay: ability.HitDelay,
		impactDelay: impactDelay}
	repeatDelay := max(ability.ReleaseDelay, plan.CooldownEnd.Sub(startedAt))
	repeat := arenaFirePetPollStep{runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, sourceTime: sourceTime + uint64(repeatDelay/time.Millisecond),
		pet: pet, revision: revision}
	producers := r.registry.producerGuard.scheduledProducers(sessionKey,
		[]raknet.ScheduledPacketProducer{{Delay: step.launchDelay, Produce: step.launch},
			{Delay: step.impactDelay, Produce: step.impact},
			{Delay: ability.ReleaseDelay, Produce: step.release},
			{Delay: repeatDelay, Produce: repeat.produce}})
	var cancel raknet.CancelSchedule
	if packet.ScheduleGroupResult != nil {
		cancel, err = packet.ScheduleGroupResult(producers, step.fail)
	} else {
		cancel, err = packet.ScheduleGroup(producers)
	}
	if err == nil && cancel == nil {
		err = errors.New("Arena Fire attack cancellation unavailable")
	}
	if err != nil {
		step.fail(err)
		return nil, fmt.Errorf("arenaFireSchedule: %w", err)
	}
	r.registry.mutex.Lock()
	isAttackCurrent := step.currentLocked() && (run.attack == projectile || run.fireballs[projectileObjectID] == projectile)
	if isAttackCurrent {
		projectile.SetCancel(cancel)
	}
	r.registry.mutex.Unlock()
	if !isAttackCurrent {
		cancel()
		return nil, nil
	}
	return packets, nil
}

func (r campaignDamageRuntime) scheduleArenaFirePetPoll(packet raknet.Packet, sessionKey string,
	generation uint64, sourceTime uint64, delay time.Duration) error {
	step := arenaFirePetPollStep{runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, sourceTime: sourceTime + uint64(delay/time.Millisecond)}
	producer := raknet.ScheduledPacketProducer{Delay: delay, Produce: step.produce}
	producers := r.registry.producerGuard.scheduledProducers(sessionKey, []raknet.ScheduledPacketProducer{producer})
	_, err := packet.Autonomous().ScheduleProducers(producers)
	if err != nil {
		return fmt.Errorf("arenaFirePoll: %w", err)
	}
	return nil
}

type arenaFirePetPollStep struct {
	runtime    campaignDamageRuntime
	packet     raknet.Packet
	sessionKey string
	generation uint64
	sourceTime uint64
	pet        *arenaCombatPetRun
	revision   uint64
}

func (e arenaFirePetPollStep) produce() ([][]byte, error) {
	if e.pet != nil {
		e.runtime.registry.mutex.RLock()
		_, _, isCurrent := e.pet.currentLocked()
		isCurrent = isCurrent && e.pet.attackRevision == e.revision
		e.runtime.registry.mutex.RUnlock()
		if !isCurrent {
			return nil, nil
		}
	}
	return e.runtime.startArenaFireTempestPetAttack(e.packet, e.sessionKey, e.generation, e.sourceTime)
}

func (e arenaFirePetAttackStep) currentLocked() bool {
	member, isFound := e.run.runtime.registry.sessions[e.run.sessionKey]
	match := e.run.runtime.registry.arenaMatches[e.run.arenaGameID]
	return isFound && member.generation == e.run.generation && member.fireTempestActive == e.run &&
		member.binding.Mode == game.ModeArena && member.binding.GameID == e.run.arenaGameID &&
		member.deployedObjectID == e.run.ownerObjectID && member.deployedHitPoint() > 0 &&
		match != nil && match.isCombatActive && match.abilityWorld == e.run.arenaWorld &&
		e.run.arenaWorld.combatPets[e.pet.objectID] == e.pet && e.pet.isPublished
}

func (e arenaFirePetAttackStep) launch() ([][]byte, error) {
	e.run.runtime.registry.mutex.Lock()
	if !e.currentLocked() || e.run.attack != e.projectile {
		e.run.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	packets, err := e.projectile.Advance(context.Background(), e.launchDelay)
	if err == nil {
		e.run.isAttackLaunched = true
		if e.run.fireballs == nil {
			e.run.fireballs = make(map[uint32]*abilityraknet.ProjectileRun)
		}
		e.run.fireballs[e.projectileID] = e.projectile
	}
	e.run.runtime.registry.mutex.Unlock()
	if err != nil {
		return nil, fmt.Errorf("arenaFireLaunch: %w", err)
	}
	return packets, nil
}

func (e arenaFirePetAttackStep) release() ([][]byte, error) {
	e.run.runtime.registry.mutex.Lock()
	defer e.run.runtime.registry.mutex.Unlock()
	if !e.currentLocked() || e.run.attack != e.projectile {
		return nil, nil
	}
	e.run.attack = nil
	e.run.attackTargetObjectID = 0
	e.run.isAttackLaunched = false
	e.run.arenaWorld.companion.ReleaseAttack(e.plan.ObjectID, e.plan.TargetObjectID)
	return nil, nil
}

func (e arenaFirePetAttackStep) impact() ([][]byte, error) {
	e.run.runtime.registry.mutex.Lock()
	if !e.currentLocked() || e.run.fireballs[e.projectileID] != e.projectile {
		e.run.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	member := e.run.runtime.registry.sessions[e.run.sessionKey]
	match := e.run.runtime.registry.arenaMatches[e.run.arenaGameID]
	targets := e.run.runtime.registry.abilityTargetsLocked(e.run.runtime, member, e.ability,
		e.sourceTime+uint64(e.impactDelay/time.Millisecond)).(*arenaAbilityTargets)
	program := e.run.runtime.program
	snapshot, segments := e.projectile.SampleCollisionMotion(e.run.runtime.now())
	projectile := program.ProjectileDefinition(e.ability.ProjectileNoun, 0)
	segments, err := clipProjectileObstacles(match.navigation, segments, projectile.OtherVolume)
	if err != nil {
		e.run.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaFireObstacles: %w", err)
	}
	var collisionTargets []sim.ProjectileCollisionTarget
	var ghostIDs []uint32
	now := e.run.runtime.now()
	for _, candidate := range targets.LiveSnapshots() {
		if !zoneability.IsDamageableTarget(candidate) || targets.isIntangible(candidate.Plan.ObjectID, now) {
			continue
		}
		geometry, isFallback, err := abilityTargetProjectileGeometryLocked(e.run.runtime, member, candidate)
		if err != nil {
			e.run.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("arenaFireBounds: %w", err)
		}
		if isFallback && geometry.TargetMinimum == geometry.TargetMaximum {
			continue
		}
		if targets.isGhostFormTarget(candidate.Plan.ObjectID) {
			ghostIDs = append(ghostIDs, candidate.Plan.ObjectID)
		}
		collisionTargets = append(collisionTargets, sim.ProjectileCollisionTarget{
			ObjectID: candidate.Plan.ObjectID, Position: sim.Position(candidate.Plan.Position),
			Minimum: geometry.TargetMinimum, Maximum: geometry.TargetMaximum,
		})
	}
	collision, ghostPackets, err := e.ghostContacts.advance(e.flight, e.impactDelay-e.launchDelay, segments,
		snapshot.IsActive && snapshot.RemainingDistance <= 0, collisionTargets, ghostIDs)
	if err != nil {
		e.run.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaFireContact: %w", err)
	}
	for _, objectID := range e.ghostContacts.newContactIDs {
		ghostPackets = append(ghostPackets, targets.ghostSpeedPacketsLocked(objectID)...)
	}
	if !collision.IsResolved {
		e.run.runtime.registry.mutex.Unlock()
		e.impactDelay += abilityraknet.ProjectileCollisionTick
		err = scheduleNPCProducer(e.run.runtime.registry, e.run.packet, abilityraknet.ProjectileCollisionTick, e.impact)
		if err != nil {
			e.fail(err)
			return nil, fmt.Errorf("arenaFireResume: %w", err)
		}
		return ghostPackets, nil
	}
	target, isFound := targets.NPC(collision.TargetObjectID)
	isHit := collision.TargetObjectID != 0 && isFound
	critical := sim.CriticalDamageResult{Damage: e.damage}
	results := make([]zoneability.AreaResult, 0, 1)
	if isHit {
		err = e.projectile.SetImpactTarget(target.Plan.ObjectID, sim.Position(target.Plan.Position))
		if err != nil {
			e.run.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("arenaFireTarget: %w", err)
		}
		critical, err = sim.ResolveCriticalDamage(match.random, e.damage, member.binding.Difficulty, e.critical, program.Critical)
		if err != nil {
			e.run.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("arenaFireCritical: %w", err)
		}
		result, hitErr := targets.Hit(zonenpc.HitRequest{
			SourceObjectID: e.pet.objectID, TargetObjectID: target.Plan.ObjectID,
			Damage: critical.Damage, IsCritical: critical.IsCritical, SourcePosition: &e.launchPosition,
			Metadata: zoneability.NPCDamageMetadata(e.ability)})
		if hitErr != nil {
			e.run.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("arenaFireHit: %w", hitErr)
		}
		results = append(results, zoneability.AreaResult{Snapshot: target, Damage: result,
			Definition: e.ability, IsCritical: critical.IsCritical})
	}
	targetHitPoint := e.plan.TargetHitPoint
	if isFound {
		targetHitPoint = target.HitPoint
	}
	var projectilePackets [][]byte
	if isHit {
		projectilePackets, err = e.projectile.ResolveCollision(context.Background(), e.impactDelay,
			true, true, targetHitPoint, critical.Damage, critical.IsCritical,
			collision.Position, snapshot.Direction)
	} else {
		projectilePackets, err = e.projectile.ResolveWorldCollision(context.Background(), e.impactDelay,
			collision.IsBlocked, collision.Position, snapshot.Direction)
	}
	delete(e.run.fireballs, e.projectileID)
	damagePackets, packetErr := targets.packets(results)
	e.run.runtime.registry.mutex.Unlock()
	targets.finish()
	if err != nil {
		return nil, fmt.Errorf("arenaFireImpact: %w", err)
	}
	if packetErr != nil {
		return nil, fmt.Errorf("arenaFireDamagePacket: %w", packetErr)
	}
	packets := append(filterProjectileCombatPackets(projectilePackets), damagePackets...)
	return append(ghostPackets, packets...), nil
}

func (e arenaFirePetAttackStep) fail(cause error) {
	e.run.runtime.registry.mutex.Lock()
	if e.run.fireballs[e.projectileID] == e.projectile {
		delete(e.run.fireballs, e.projectileID)
	}
	if e.currentLocked() && e.run.attack == e.projectile {
		e.run.attack = nil
		e.run.attackTargetObjectID = 0
		e.run.isAttackLaunched = false
		e.run.arenaWorld.companion.ReleaseAttack(e.plan.ObjectID, e.plan.TargetObjectID)
	}
	e.run.runtime.registry.mutex.Unlock()
	e.projectile.Stop()
	if cause != nil && e.run.runtime.logger != nil {
		e.run.runtime.logger.Printf("Arena Fire pet projectile failed object=%d: %v", e.pet.objectID, cause)
	}
}
