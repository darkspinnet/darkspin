package gameplay

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/zone"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// Build 103's RangedElementalPet mirrors the owner's primary-stat selector
// and Strength/Dexterity/Mind with authored multipliers of one. The summon's
// PetDamage tooltip stat does not replace Fireball's inherited Damage stat.
func fireTempestPetDamageProfile(creature game.GameplayCreature) game.DamageProfile {
	return game.DamageProfile{
		PrimaryAttribute:                creature.DamageProfile.PrimaryAttribute,
		IsPrimaryAttributeFound:         creature.DamageProfile.IsPrimaryAttributeFound,
		PrimaryAttributeBaseline:        creature.DamageProfile.PrimaryAttributeBaseline,
		IsPrimaryAttributeBaselineFound: creature.DamageProfile.IsPrimaryAttributeBaselineFound,
	}
}

func fireTempestPetDamageRange(ability sim.AbilityDefinition, creature game.GameplayCreature) (game.DamageRange, error) {
	// Projectile-template CalculateDamage multiplies pet base endpoints by
	// 1 + the owner's PetDamage before TakeDamage applies primary scaling.
	petMultiplier := max(float32(0), 1+creature.PetDamage)
	damageRange, err := game.ResolveAbilityDamageRange(game.AbilityDamage{
		Minimum:     ability.MinimumDamage * petMultiplier,
		Maximum:     ability.MaximumDamage * petMultiplier,
		Coefficient: ability.DamageCoefficient,
	}, fireTempestPetDamageProfile(creature))
	if err != nil {
		return game.DamageRange{}, fmt.Errorf("guardianDamage: %w", err)
	}
	return damageRange, nil
}

type fireTempestPetAttackStep struct {
	runtime            campaignDamageRuntime
	packet             raknet.Packet
	sessionKey         string
	generation         uint64
	sourceTime         uint64
	ownerRun           *fireTempestActiveRun
	zone               *zone.Zone
	attackRevision     uint64
	movementRevision   uint64
	plan               zonecompanion.Attack
	projectileObjectID uint32
	damage             float32
	criticalProfile    sim.CriticalProfile
	launchDeadline     time.Duration
	impactDeadline     time.Duration
	repeatDeadline     time.Duration
	launchPosition     game.Vec3
	flight             *sim.ProjectileFlight
	run                *abilityraknet.ProjectileRun
}

func (r campaignDamageRuntime) startFireTempestPetAttack(
	packet raknet.Packet, sessionKey string, generation uint64, sourceTime uint64,
) ([][]byte, error) {
	r.registry.mutex.RLock()
	member, isMemberFound := r.registry.sessions[sessionKey]
	isArena := isMemberFound && member.binding.Mode == game.ModeArena &&
		member.fireTempestActive != nil && member.fireTempestActive.arenaWorld != nil
	r.registry.mutex.RUnlock()
	if isArena {
		return r.startArenaFireTempestPetAttack(packet, sessionKey, generation, sourceTime)
	}
	if packet.ScheduleGroup == nil && packet.ScheduleGroupResult == nil {
		return nil, errors.New("fire tempest pet schedule unavailable")
	}
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	ownerRun := peerSession.fireTempestActive
	isCurrent := isFound && peerSession.generation == generation && ownerRun != nil &&
		ownerRun.attack == nil && peerSession.zone != nil &&
		ownerRun.generation == generation &&
		peerSession.deployedObjectID == ownerRun.ownerObjectID &&
		peerSession.deployedHitPoint() > 0 &&
		peerSession.zone.Companion() != nil && peerSession.zone.NPCs() != nil
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	isFollowing, followErr := ownerRun.followBeforeAttackLocked(peerSession, r.npc.now())
	if followErr != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("fireTempestFollow: %w", followErr)
	}
	if isFollowing {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	ability := r.npc.program.FireTempestPetBasic
	if ability.ReleaseDelay < ability.HitDelay {
		ability.ReleaseDelay = ability.HitDelay
	}
	startedAt := r.npc.now()
	plan, isPlanFound, err := r.registry.reserveCompanionAttackWithAuraLocked(
		peerSession, peerSession.zone.Companion(), ownerRun.petObjectID, peerSession.zone.NPCs().LiveSnapshots(),
		ability.Range, startedAt, ability.Cooldown,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("fireTempestPetReserve: %w", err)
	}
	if !isPlanFound {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	pet, isPetFound := peerSession.zone.Companion().Snapshot(plan.ObjectID)
	if !isPetFound || pet.HitPoint <= 0 ||
		pet.UserID != peerSession.binding.UserID ||
		pet.PeerGeneration != generation ||
		pet.OwnerObjectID != ownerRun.ownerObjectID ||
		peerSession.deployedObjectID != ownerRun.ownerObjectID {
		peerSession.zone.Companion().ReleaseAttack(plan.ObjectID, plan.TargetObjectID)
		r.registry.mutex.Unlock()
		return nil, nil
	}
	ability = applyCompanionAttackBuff(ability, plan)
	target, isTargetFound := peerSession.zone.NPCs().NPC(plan.TargetObjectID)
	if !isTargetFound || target.IsDefeated || target.HitPoint <= 0 {
		peerSession.zone.Companion().ReleaseAttack(plan.ObjectID, plan.TargetObjectID)
		r.registry.mutex.Unlock()
		return nil, nil
	}
	geometry, isFallback, geometryErr := campaignTargetProjectileGeometry(r.npc.program, target)
	if isFallback && geometry.TargetMinimum == geometry.TargetMaximum && geometryErr == nil {
		geometryErr = errors.New("missing fireball aim bounds")
	}
	if geometryErr != nil {
		peerSession.zone.Companion().ReleaseAttack(plan.ObjectID, plan.TargetObjectID)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("fireTempestPetGeometry: %w", geometryErr)
	}
	geometry.ProjectileVolume = r.npc.program.ProjectileDefinition(ability.ProjectileNoun, 0).CreatureVolumeFor(false)
	projectileObjectID, objectIDErr := peerSession.reserveCampaignProjectileIDs(1, 2000)
	if objectIDErr != nil {
		peerSession.zone.Companion().ReleaseAttack(plan.ObjectID, plan.TargetObjectID)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("fireTempestPetProjectileID: %w", objectIDErr)
	}
	creature := peerSession.binding.Creatures[peerSession.deployedCreatureIndex]
	damageRange, damageErr := fireTempestPetDamageRange(ability, creature)
	if damageErr != nil {
		peerSession.zone.Companion().ReleaseAttack(plan.ObjectID, plan.TargetObjectID)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("fireTempestPetDamageRange: %w", damageErr)
	}
	damage, damageErr := sim.SelectRankDamage(
		peerSession.zone.NPCRandom(),
		sim.DamageRange{Minimum: damageRange.Minimum, Maximum: damageRange.Maximum},
	)
	if damageErr != nil {
		peerSession.zone.Companion().ReleaseAttack(plan.ObjectID, plan.TargetObjectID)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("fireTempestPetDamage: %w", damageErr)
	}
	targetPosition := campaignProjectileAimPosition(
		plan.TargetPosition, target.Plan.NPCProfile.FootprintRadius, geometry,
	)
	launchPosition := campaignProjectileLaunchPosition(
		plan.Position, targetPosition, fireTempestFallbackFootprint,
	)
	facing := targetPosition.Sub(plan.Position)
	if facing.Length() > 0 {
		facing = facing.Scale(1 / facing.Length())
	}
	// Chunk 989 uses the straight projectile template without stopAtTargetDistance.
	distance := ability.Distance
	flight, err := sim.NewProjectileFlight(sim.ProjectileFlightInput{
		Position: sim.Position(launchPosition), Direction: sim.Position(facing),
		Volume: geometry.ProjectileVolume, Speed: ability.Speed, Acceleration: ability.Acceleration,
		MaximumDistance: distance,
	})
	if err != nil {
		peerSession.zone.Companion().ReleaseAttack(plan.ObjectID, plan.TargetObjectID)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("fireballFlight: %w", err)
	}
	travelDuration := flight.Duration()
	impactDeadline := ability.HitDelay + min(abilityraknet.ProjectileCollisionTick, travelDuration)
	repeatDeadline := max(ability.ReleaseDelay, plan.CooldownEnd.Sub(startedAt))
	targetPosition = launchPosition.Add(facing.Scale(distance))
	projectileRun, packets, runErr := abilityraknet.NewProjectileRun(
		abilityraknet.ProjectileInput{
			Ability: ability, ActorObjectID: plan.ObjectID,
			TargetObjectID: plan.TargetObjectID, ProjectileObjectID: projectileObjectID,
			ActorPosition: sim.Position(plan.Position), TargetPosition: sim.Position(targetPosition),
			ActorFacing: sim.Position(facing), ImpactPosition: sim.Position(targetPosition),
			FootprintRadius: fireTempestFallbackFootprint, CollisionDelay: travelDuration,
			IsDirectHit: true, IsCollisionExternallyDriven: true,
			IsCollisionSampled: true, StartedAt: startedAt,
			Damage: damage, TargetHitPoint: plan.TargetHitPoint,
			ActorTeam: 1, SourceTime: sourceTime,
			IsCooldownSuppressed: true,
			IsReleaseSuppressed:  true,
		},
	)
	if runErr != nil {
		peerSession.zone.Companion().ReleaseAttack(plan.ObjectID, plan.TargetObjectID)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("fireTempestPetProjectile: %w", runErr)
	}
	ownerRun.attack = projectileRun
	ownerRun.attackTargetObjectID = plan.TargetObjectID
	ownerRun.attackRevision++
	ownerRun.isAttackLaunched = false
	ownerRun.isAttackResumeNeeded = false
	attackRevision := ownerRun.attackRevision
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()

	step := fireTempestPetAttackStep{
		runtime: r, packet: packet, sessionKey: sessionKey, generation: generation,
		sourceTime: sourceTime, ownerRun: ownerRun, plan: plan,
		zone: peerSession.zone, attackRevision: attackRevision,
		movementRevision:   pet.FollowRevision,
		projectileObjectID: projectileObjectID, damage: damage,
		criticalProfile: sim.CriticalProfile{Rating: pet.MirroredAttributes.CriticalRating},
		launchDeadline:  ability.HitDelay,
		impactDeadline:  impactDeadline, launchPosition: launchPosition,
		repeatDeadline: repeatDeadline,
		flight:         flight, run: projectileRun,
	}
	if !r.registry.setCompanionAttackRelease(sessionKey, generation,
		plan.ObjectID, plan.TargetObjectID, startedAt.Add(ability.ReleaseDelay)) {
		return nil, errors.New("fire tempest pet release unavailable")
	}
	producers := r.registry.producerGuard.scheduledProducers(
		sessionKey, []raknet.ScheduledPacketProducer{
			{Delay: ability.HitDelay, Produce: step.launch},
			{Delay: ability.ReleaseDelay, Produce: step.release},
			{Delay: impactDeadline, Produce: step.impact},
			{Delay: repeatDeadline, Produce: step.repeat},
		},
	)
	var cancel raknet.CancelSchedule
	if packet.ScheduleGroupResult != nil {
		cancel, err = packet.ScheduleGroupResult(producers, step.fail)
	} else {
		cancel, err = packet.ScheduleGroup(producers)
	}
	if err != nil {
		step.fail(err)
		return nil, fmt.Errorf("fireTempestPetSchedule: %w", err)
	}
	r.registry.mutex.Lock()
	latest, isLatestFound := r.registry.sessions[sessionKey]
	isAttackCurrent := step.isCurrent(latest, isLatestFound)
	if isAttackCurrent {
		projectileRun.SetCancel(cancel)
	}
	r.registry.mutex.Unlock()
	if !isAttackCurrent {
		if cancel != nil {
			cancel()
		}
		return nil, nil
	}
	r.logger.Printf(
		"RakNet projectile trajectory launched kind=fire-tempest-pet projectile=%d source=%d target=%d ability=%q origin=(%.3f,%.3f,%.3f) aim=(%.3f,%.3f,%.3f) travel=%.3f delay_ms=%d",
		projectileObjectID, plan.ObjectID, plan.TargetObjectID, ability.Name,
		plan.Position.X, plan.Position.Y, plan.Position.Z,
		targetPosition.X, targetPosition.Y, targetPosition.Z,
		distance, travelDuration.Milliseconds(),
	)
	return packets, nil
}

func (e fireTempestPetAttackStep) isCurrent(peerSession gameplayPeerSession, isFound bool) bool {
	return isFound && peerSession.generation == e.generation &&
		peerSession.fireTempestActive == e.ownerRun && e.ownerRun.attack == e.run &&
		e.ownerRun.attackRevision == e.attackRevision
}

func (e fireTempestPetAttackStep) launch() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	if !isCurrent {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	if e.ownerRun.isAttackLaunched {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	isPetCurrent := peerSession.zone == e.zone && e.zone != nil &&
		e.zone.Companion() != nil &&
		peerSession.deployedObjectID == e.ownerRun.ownerObjectID &&
		peerSession.deployedHitPoint() > 0 &&
		e.ownerRun.petObjectID == e.plan.ObjectID
	if isPetCurrent {
		pet, isPetFound := e.zone.Companion().Snapshot(e.plan.ObjectID)
		isPetCurrent = isPetFound && pet.HitPoint > 0 &&
			pet.UserID == peerSession.binding.UserID &&
			pet.PeerGeneration == e.generation &&
			pet.OwnerObjectID == e.ownerRun.ownerObjectID &&
			pet.FollowRevision == e.movementRevision &&
			pet.TargetObjectID == e.plan.TargetObjectID && pet.Position == e.plan.Position
	}
	if !isPetCurrent {
		e.ownerRun.attack = nil
		e.ownerRun.attackTargetObjectID = 0
		e.ownerRun.isAttackResumeNeeded = true
		if e.zone != nil && e.zone.Companion() != nil {
			e.zone.Companion().ReleaseAttack(e.plan.ObjectID, e.plan.TargetObjectID)
		}
		e.run.Stop()
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	// Serialize launch with teleport invalidation and pose mutation.
	packets, err := e.run.Advance(
		context.Background(), e.launchDeadline,
	)
	if err == nil {
		e.ownerRun.isAttackLaunched = true
		if e.ownerRun.fireballs == nil {
			e.ownerRun.fireballs = make(map[uint32]*abilityraknet.ProjectileRun)
		}
		e.ownerRun.fireballs[e.projectileObjectID] = e.run
	}
	e.runtime.registry.mutex.Unlock()
	if err != nil {
		return nil, fmt.Errorf("fireTempestPetLaunch: %w", err)
	}
	return packets, nil
}

// Chunk 38 releases the caster while the projectile's own thread continues.
func (e fireTempestPetAttackStep) release() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !e.isCurrent(member, isFound) || member.zone != e.zone {
		return nil, nil
	}
	e.ownerRun.attack = nil
	e.ownerRun.attackTargetObjectID = 0
	e.ownerRun.isAttackLaunched = false
	e.zone.Companion().ReleaseAttack(e.plan.ObjectID, e.plan.TargetObjectID)
	return nil, nil
}

func (e fireTempestPetAttackStep) impact() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation && peerSession.zone == e.zone &&
		peerSession.fireTempestActive == e.ownerRun && e.ownerRun.fireballs[e.projectileObjectID] == e.run
	if !isCurrent {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	now := e.runtime.npc.now()
	snapshot, segments := e.run.SampleCollisionMotion(now)
	projectile := e.runtime.npc.program.ProjectileDefinition(e.runtime.npc.program.FireTempestPetBasic.ProjectileNoun, 0)
	segments, err := clipProjectileObstacles(peerSession.zone.Navigation(), segments, projectile.OtherVolume)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("fireballObstacles: %w", err)
	}
	var targets []sim.ProjectileCollisionTarget
	for _, candidate := range flightCandidates(peerSession.zone.NPCs(), snapshot, segments, projectile.OtherVolume) {
		if !zoneability.IsDamageableTarget(candidate) || candidate.IsIntangibleAt(now) {
			continue
		}
		geometry, isFallback, geometryErr := campaignTargetProjectileGeometry(e.runtime.npc.program, candidate)
		if geometryErr != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("fireballBounds: %w", geometryErr)
		}
		if isFallback && geometry.TargetMinimum == geometry.TargetMaximum {
			continue
		}
		targets = append(targets, sim.ProjectileCollisionTarget{
			ObjectID: candidate.Plan.ObjectID, Position: sim.Position(candidate.Plan.Position),
			Minimum: geometry.TargetMinimum, Maximum: geometry.TargetMaximum,
		})
	}
	collision, err := e.flight.AdvanceMotion(e.impactDeadline-e.launchDeadline, segments,
		snapshot.IsActive && snapshot.RemainingDistance <= 0, targets)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("fireballContact: %w", err)
	}
	if !collision.IsResolved {
		e.runtime.registry.mutex.Unlock()
		e.impactDeadline += abilityraknet.ProjectileCollisionTick
		err = scheduleNPCProducer(e.runtime.registry, e.packet, abilityraknet.ProjectileCollisionTick, e.impact)
		if err != nil {
			e.fail(err)
			return nil, fmt.Errorf("fireballResume: %w", err)
		}
		return nil, nil
	}
	target, isTargetFound := peerSession.zone.NPCs().NPC(collision.TargetObjectID)
	isHit := collision.TargetObjectID != 0 && isTargetFound
	result := zonenpc.DamageResult{}
	transition := campaignDamageTransition{}
	critical := sim.CriticalDamageResult{Damage: e.damage}
	if isHit {
		err = e.run.SetImpactTarget(target.Plan.ObjectID, sim.Position(target.Plan.Position))
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("fireballTarget: %w", err)
		}
		critical, err = sim.ResolveCriticalDamage(peerSession.zone.NPCRandom(), e.damage,
			peerSession.binding.Difficulty, e.criticalProfile, e.runtime.npc.program.Critical)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("fireTempestPetCritical: %w", err)
		}
		result, err = peerSession.zone.NPCs().Hit(zonenpc.HitRequest{
			SourceObjectID: e.plan.ObjectID, TargetObjectID: target.Plan.ObjectID,
			Damage: critical.Damage, IsCritical: critical.IsCritical,
			SourcePosition: &e.launchPosition, Metadata: zoneability.NPCDamageMetadata(e.runtime.npc.program.FireTempestPetBasic),
		})
		if err == nil {
			transition, err = peerSession.applyCampaignDamageTransition(result)
		}
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("fireTempestPetCommit: %w", err)
		}
	}
	impactPosition := game.Vec3(collision.Position)
	targetHitPoint := e.plan.TargetHitPoint
	if isTargetFound {
		targetHitPoint = target.HitPoint
	}
	facing := snapshot.Direction
	packets, err := e.run.ResolveCollision(
		context.Background(), e.impactDeadline, isHit, isHit,
		targetHitPoint, critical.Damage, critical.IsCritical, sim.Position(impactPosition), facing,
	)
	delete(e.ownerRun.fireballs, e.projectileObjectID)
	binding := peerSession.binding
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	if err != nil {
		return nil, fmt.Errorf("fireTempestPetImpact: %w", err)
	}
	packets = filterProjectileCombatPackets(packets)
	if isHit {
		resultPackets, publishErr := e.runtime.publishAreaResults(
			e.packet, e.sessionKey, e.generation, e.plan.ObjectID,
			e.sourceTime+uint64(e.impactDeadline/time.Millisecond), binding,
			[]zoneability.AreaResult{{Snapshot: target, Damage: result, IsCritical: critical.IsCritical}},
			[]campaignDamageTransition{transition}, nil, false,
		)
		if publishErr != nil {
			return nil, fmt.Errorf("fireTempestPetPublish: %w", publishErr)
		}
		packets = append(packets, resultPackets...)
	}
	return packets, nil
}

func (e fireTempestPetAttackStep) repeat() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation &&
		peerSession.fireTempestActive == e.ownerRun && e.ownerRun.attack == nil &&
		e.ownerRun.attackRevision == e.attackRevision
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	packets, err := e.runtime.startFireTempestPetAttack(
		e.packet, e.sessionKey, e.generation,
		e.sourceTime+uint64(e.repeatDeadline/time.Millisecond),
	)
	if err != nil {
		return nil, fmt.Errorf("fireTempestPetRepeat: %w", err)
	}
	return packets, nil
}

func (e fireTempestPetAttackStep) fail(scheduleErr error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	isInFlight := e.ownerRun.fireballs[e.projectileObjectID] == e.run
	if isInFlight {
		delete(e.ownerRun.fireballs, e.projectileObjectID)
	}
	if isCurrent {
		e.ownerRun.attack = nil
		e.ownerRun.attackTargetObjectID = 0
		e.ownerRun.isAttackLaunched = false
		if peerSession.zone != nil && peerSession.zone.Companion() != nil {
			peerSession.zone.Companion().ReleaseAttack(
				e.plan.ObjectID, e.plan.TargetObjectID,
			)
		}
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	}
	e.runtime.registry.mutex.Unlock()
	if !isCurrent && !isInFlight {
		return
	}
	e.run.Stop()
	e.runtime.logger.Printf(
		"RakNet Fire Tempest pet attack stopped for %s: %v",
		e.sessionKey, scheduleErr,
	)
}
