package gameplay

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

type fieldMedicDroneAttackStep struct {
	runtime            campaignDamageRuntime
	packet             raknet.Packet
	sessionKey         string
	generation         uint64
	sourceTime         uint64
	plan               zonecompanion.Attack
	projectileObjectID uint32
	damage             float32
	impactDeadline     time.Duration
	launchPosition     game.Vec3
	targetPosition     game.Vec3
	travelDistance     float32
	geometry           zonenpc.ProjectileGeometry
	run                *abilityraknet.ProjectileRun
}

func (r campaignDamageRuntime) startFieldMedicDroneAttack(
	packet raknet.Packet, sessionKey string, generation uint64, sourceTime uint64,
) ([][]byte, error) {
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	if !isFound || peerSession.generation != generation {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	packets, err := peerSession.syncFieldMedicDrones(r.npc.program, r.npc.now())
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("fieldMedicAttackSync: %w", err)
	}
	objectIDs := append([]uint32(nil), peerSession.fieldMedicDroneObjectIDs...)
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()
	for _, objectID := range objectIDs {
		attackPackets, attackErr := r.startFieldMedicDroneAttackFor(
			packet, sessionKey, generation, sourceTime, objectID,
		)
		if attackErr != nil {
			return nil, fmt.Errorf("fieldMedicActorAttack: %w", attackErr)
		}
		packets = append(packets, attackPackets...)
	}
	return packets, nil
}

func (r campaignDamageRuntime) startFieldMedicDroneAttackFor(
	packet raknet.Packet, sessionKey string, generation uint64, sourceTime uint64, objectID uint32,
) ([][]byte, error) {
	if packet.ScheduleGroup == nil && packet.ScheduleGroupResult == nil {
		return nil, errors.New("field medic drone schedule unavailable")
	}
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		peerSession.hasActivePassive(util.HashID("FieldMedicPassive"), r.npc.now()) &&
		objectID != 0 && slices.Contains(peerSession.fieldMedicDroneObjectIDs, objectID) &&
		peerSession.fieldMedicDroneAttacks[objectID] == nil && peerSession.zone != nil &&
		peerSession.zone.Companion() != nil && peerSession.zone.NPCs() != nil
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	ability := r.npc.program.SentryDroneLaser
	if peerSession.isOverdriveActiveAt(r.npc.now()) {
		// SentryDroneLaser ranks 3/4 author {2, 6}; ranks 1/2 use {1, 3}.
		ability.MinimumDamage *= 2
		ability.MaximumDamage *= 2
	}
	attackAt := r.npc.now()
	owner, err := peerSession.fieldMedicOwnerPosition(attackAt)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("droneOwner: %w", err)
	}
	drone, isActive := peerSession.zone.Companion().AdvanceOrbit(objectID, peerSession.deployedObjectID, owner, attackAt)
	if !isActive {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	ownerDirection := owner.Sub(drone.Position)
	targets := peerSession.zone.NPCs().LiveSnapshots()
	candidates := targets[:0]
	for _, target := range targets {
		delta := target.Plan.Position.Sub(drone.Position)
		if delta.Length() < droneSearchRadius+target.Plan.SpatialRadius() && isDroneTargetDirection(ownerDirection, delta) {
			candidates = append(candidates, target)
		}
	}
	plan, isPlanFound, err := peerSession.zone.Companion().ReserveActorAttack(
		objectID,
		candidates, ability.Range, attackAt,
		ability.Cooldown,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("fieldMedicDroneReserve: %w", err)
	}
	if !isPlanFound {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	launchAt := attackAt.Add(ability.HitDelay)
	launchOwner, err := peerSession.fieldMedicOwnerPosition(launchAt)
	if err != nil {
		peerSession.zone.Companion().ReleaseAttack(plan.ObjectID, plan.TargetObjectID)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("droneLaunchOwner: %w", err)
	}
	plan.Position = drone.OrbitPosition(launchOwner, launchAt)
	target, isTargetFound := peerSession.zone.NPCs().NPC(plan.TargetObjectID)
	if !isTargetFound || target.IsDefeated || target.HitPoint <= 0 {
		peerSession.zone.Companion().ReleaseAttack(plan.ObjectID, plan.TargetObjectID)
		r.registry.mutex.Unlock()
		return nil, nil
	}
	geometry, _, geometryErr := campaignTargetProjectileGeometry(r.npc.program, target)
	if geometryErr != nil {
		peerSession.zone.Companion().ReleaseAttack(plan.ObjectID, plan.TargetObjectID)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("fieldMedicDroneGeometry: %w", geometryErr)
	}
	geometry.ProjectileVolume = r.npc.program.ProjectileDefinition(ability.ProjectileNoun, 0).CreatureVolumeFor(false)
	projectileObjectID, objectIDErr := peerSession.reserveCampaignProjectileIDs(1, 2000)
	if objectIDErr != nil {
		peerSession.zone.Companion().ReleaseAttack(plan.ObjectID, plan.TargetObjectID)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("fieldMedicDroneProjectileID: %w", objectIDErr)
	}
	step, packets, runErr := peerSession.prepareDroneShot(ability, plan, drone, target, geometry,
		projectileObjectID, sourceTime, peerSession.zone.NPCRandom())
	if runErr != nil {
		peerSession.zone.Companion().ReleaseAttack(plan.ObjectID, plan.TargetObjectID)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("droneShot: %w", runErr)
	}
	run := step.run
	step.runtime, step.packet, step.sessionKey, step.generation = r, packet, sessionKey, generation
	if peerSession.fieldMedicDroneAttacks == nil {
		peerSession.fieldMedicDroneAttacks = make(map[uint32]*abilityraknet.ProjectileRun)
	}
	peerSession.fieldMedicDroneAttacks[objectID] = run
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()

	producers := r.registry.producerGuard.scheduledProducers(
		sessionKey, []raknet.ScheduledPacketProducer{
			{Delay: ability.HitDelay, Produce: step.launch},
			{Delay: step.impactDeadline, Produce: step.impact},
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
		return nil, fmt.Errorf("fieldMedicDroneSchedule: %w", err)
	}
	run.SetCancel(cancel)
	r.logger.Printf(
		"RakNet projectile trajectory launched kind=field-medic projectile=%d source=%d target=%d ability=%q origin=(%.3f,%.3f,%.3f) launch=(%.3f,%.3f,%.3f) aim=(%.3f,%.3f,%.3f) travel=%.3f delay_ms=%d",
		projectileObjectID, plan.ObjectID, plan.TargetObjectID, ability.Name,
		plan.Position.X, plan.Position.Y, plan.Position.Z,
		step.launchPosition.X, step.launchPosition.Y, step.launchPosition.Z,
		step.targetPosition.X, step.targetPosition.Y, step.targetPosition.Z,
		step.travelDistance, (step.impactDeadline - ability.HitDelay).Milliseconds(),
	)
	return packets, nil
}

func (peerSession gameplayPeerSession) prepareDroneShot(
	ability sim.AbilityDefinition, plan zonecompanion.Attack, drone zonecompanion.Actor,
	target zonenpc.Snapshot, geometry zonenpc.ProjectileGeometry, projectileObjectID uint32,
	sourceTime uint64, random *sim.SimulatorRandom,
) (fieldMedicDroneAttackStep, [][]byte, error) {
	creature := peerSession.binding.Creatures[peerSession.deployedCreatureIndex]
	// Build 103 mirrors the owner's base Strength/Dexterity/Mind onto this
	// drone (all three authored multipliers are 1). PetDamage is a separate
	// projectile-template multiplier, not the primary attribute itself.
	petMultiplier := max(float32(0), 1+creature.PetDamage)
	damageRange, damageErr := game.ResolveAbilityDamageRange(
		game.AbilityDamage{
			Minimum: ability.MinimumDamage * petMultiplier, Maximum: ability.MaximumDamage * petMultiplier,
			Coefficient: ability.DamageCoefficient,
		},
		game.DamageProfile{
			PrimaryAttribute:                creature.DamageProfile.PrimaryAttribute,
			IsPrimaryAttributeFound:         creature.DamageProfile.IsPrimaryAttributeFound,
			PrimaryAttributeBaseline:        creature.DamageProfile.PrimaryAttributeBaseline,
			IsPrimaryAttributeBaselineFound: creature.DamageProfile.IsPrimaryAttributeBaselineFound,
		},
	)
	if damageErr != nil {
		return fieldMedicDroneAttackStep{}, nil, fmt.Errorf("fieldMedicDroneDamageRange: %w", damageErr)
	}
	flatDamage := companionDirectAttackBonus(ability, plan.DirectAttackDamage)
	damageRange.Minimum += flatDamage
	damageRange.Maximum += flatDamage
	damage, damageErr := sim.SelectRankDamage(
		random,
		sim.DamageRange{Minimum: damageRange.Minimum, Maximum: damageRange.Maximum},
	)
	if damageErr != nil {
		return fieldMedicDroneAttackStep{}, nil, fmt.Errorf("fieldMedicDroneDamage: %w", damageErr)
	}
	droneFootprint := drone.FootprintRadius
	targetPosition := campaignProjectileAimPosition(
		plan.TargetPosition, target.Plan.NPCProfile.FootprintRadius, geometry,
	)
	launchPosition := campaignProjectileLaunchPosition(
		plan.Position, targetPosition, droneFootprint,
	)
	distance := launchPosition.Sub(targetPosition).Length()
	travelDuration := time.Duration(float64(distance/ability.Speed) * float64(time.Second))
	impactDeadline := ability.HitDelay + travelDuration
	facing := targetPosition.Sub(plan.Position)
	if facing.Length() > 0 {
		facing = facing.Scale(1 / facing.Length())
	} else {
		facing = game.Vec3{X: 1}
	}
	run, packets, runErr := abilityraknet.NewProjectileRun(abilityraknet.ProjectileInput{
		Ability: ability, ActorObjectID: plan.ObjectID,
		TargetObjectID: plan.TargetObjectID, ProjectileObjectID: projectileObjectID,
		ActorPosition:  sim.Position(plan.Position),
		TargetPosition: sim.Position(targetPosition),
		ActorFacing:    sim.Position(facing), ImpactPosition: sim.Position(targetPosition),
		FootprintRadius: droneFootprint, CollisionDelay: travelDuration,
		IsDirectHit: true, IsCollisionExternallyDriven: true,
		Damage: damage, TargetHitPoint: plan.TargetHitPoint,
		ActorTeam: abilityActorTeam(peerSession), SourceTime: sourceTime,
		IsActivationSuppressed: true, IsCooldownSuppressed: true,
		IsReleaseSuppressed: true,
	})
	if runErr != nil {
		return fieldMedicDroneAttackStep{}, nil, fmt.Errorf("fieldMedicDroneProjectile: %w", runErr)
	}
	return fieldMedicDroneAttackStep{
		sourceTime: sourceTime, plan: plan,
		projectileObjectID: projectileObjectID, damage: damage,
		impactDeadline: impactDeadline, launchPosition: launchPosition,
		targetPosition: targetPosition, travelDistance: distance,
		geometry: geometry, run: run,
	}, packets, nil
}

func (e fieldMedicDroneAttackStep) launch() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation &&
		peerSession.fieldMedicDroneAttacks[e.plan.ObjectID] == e.run
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	packets, err := e.run.Advance(context.Background(), e.runtime.npc.program.SentryDroneLaser.HitDelay)
	if err != nil {
		return nil, fmt.Errorf("fieldMedicDroneLaunch: %w", err)
	}
	return packets, nil
}

func (e fieldMedicDroneAttackStep) impact() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation &&
		peerSession.fieldMedicDroneAttacks[e.plan.ObjectID] == e.run && peerSession.zone != nil
	if !isCurrent {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	now := e.runtime.npc.now()
	remaining := e.run.RemainingFlightDelay(now)
	if remaining > abilityraknet.ProjectileCollisionTick {
		e.runtime.registry.mutex.Unlock()
		err := scheduleNPCProducer(e.runtime.registry, e.packet,
			min(remaining, campaignProjectileMotionPollInterval), e.impact)
		if err != nil {
			return nil, fmt.Errorf("droneSlowResume: %w", err)
		}
		return nil, nil
	}
	target, isTargetFound := peerSession.zone.NPCs().NPC(e.plan.TargetObjectID)
	isTargetValid := isTargetFound && zoneability.IsHostileTarget(target) && !target.IsIntangibleAt(now)
	var err error
	collision := sim.ProjectileBoxCollision{
		Position: sim.Position(e.targetPosition),
	}
	if isTargetValid {
		collision, err = zonenpc.ResolveProjectileCollision(
			e.launchPosition, e.targetPosition, target.Plan.Position,
			e.travelDistance, e.geometry,
		)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("fieldMedicDroneCollision: %w", err)
		}
	}
	projectile := e.runtime.npc.program.ProjectileDefinition(e.runtime.npc.program.SentryDroneLaser.ProjectileNoun, 0)
	contact, isBlocked, err := campaignWorldContact(peerSession, e.launchPosition, collision.Position, projectile.OtherVolume)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("petWorld: %w", err)
	}
	collision.Position = contact
	isHit := isTargetValid && collision.IsDirectHit && !isBlocked
	result := zonenpc.DamageResult{}
	transition := campaignDamageTransition{}
	if isHit {
		result, err = peerSession.zone.NPCs().Hit(zonenpc.HitRequest{
			SourceObjectID: e.plan.ObjectID, TargetObjectID: e.plan.TargetObjectID, Damage: e.damage,
			SourcePosition: &e.launchPosition, Metadata: zoneability.NPCDamageMetadata(e.runtime.npc.program.SentryDroneLaser),
		})
		if err == nil {
			transition, err = peerSession.applyCampaignDamageTransition(result)
		}
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("fieldMedicDroneCommit: %w", err)
		}
	}
	impactPosition := game.Vec3(collision.Position)
	currentTargetPosition := e.targetPosition
	targetHitPoint := e.plan.TargetHitPoint
	if isTargetFound {
		targetHitPoint = target.HitPoint
		currentTargetPosition = campaignProjectileAimPosition(
			target.Plan.Position, target.Plan.NPCProfile.FootprintRadius,
			e.geometry,
		)
	}
	facing := impactPosition.Sub(e.plan.Position)
	if facing.Length() > 0 {
		facing = facing.Scale(1 / facing.Length())
	}
	packets, err := e.run.ResolveCollision(
		context.Background(), e.impactDeadline, isHit, isHit,
		targetHitPoint, e.damage, false, sim.Position(impactPosition), sim.Position(facing),
	)
	delete(peerSession.fieldMedicDroneAttacks, e.plan.ObjectID)
	peerSession.zone.Companion().ReleaseAttack(e.plan.ObjectID, e.plan.TargetObjectID)
	binding := peerSession.binding
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	if err != nil {
		return nil, fmt.Errorf("fieldMedicDroneImpact: %w", err)
	}
	e.runtime.logger.Printf(
		"RakNet projectile trajectory resolved kind=field-medic projectile=%d source=%d target=%d direct=%t aim=(%.3f,%.3f,%.3f) target_now=(%.3f,%.3f,%.3f) contact=(%.3f,%.3f,%.3f) drift=%.3f",
		e.projectileObjectID, e.plan.ObjectID, e.plan.TargetObjectID, isHit,
		e.targetPosition.X, e.targetPosition.Y, e.targetPosition.Z,
		currentTargetPosition.X, currentTargetPosition.Y, currentTargetPosition.Z,
		impactPosition.X, impactPosition.Y, impactPosition.Z,
		e.targetPosition.Sub(currentTargetPosition).Length(),
	)
	packets = filterProjectileCombatPackets(packets)
	if isHit {
		resultPackets, publishErr := e.runtime.publishAreaResults(
			e.packet, e.sessionKey, e.generation, e.plan.ObjectID,
			e.sourceTime+uint64(e.impactDeadline/time.Millisecond), binding,
			[]zoneability.AreaResult{{Snapshot: target, Damage: result}},
			[]campaignDamageTransition{transition}, nil, false,
		)
		if publishErr != nil {
			return nil, fmt.Errorf("fieldMedicDronePublish: %w", publishErr)
		}
		packets = append(packets, resultPackets...)
	}
	// Short shots can land before the attack reservation's cooldown expires.
	delay := e.plan.CooldownEnd.Sub(e.runtime.npc.now())
	if delay > 0 {
		e.impactDeadline += delay
		err = scheduleNPCProducer(e.runtime.registry, e.packet, delay, e.repeat)
		if err != nil {
			return nil, fmt.Errorf("droneRetry: %w", err)
		}
		return packets, nil
	}
	repeatPackets, repeatErr := e.repeat()
	if repeatErr != nil {
		return nil, fmt.Errorf("fieldMedicDroneRepeat: %w", repeatErr)
	}
	return append(packets, repeatPackets...), nil
}

func (e fieldMedicDroneAttackStep) repeat() ([][]byte, error) {
	packets, err := e.runtime.startFieldMedicDroneAttackFor(
		e.packet, e.sessionKey, e.generation,
		e.sourceTime+uint64(e.impactDeadline/time.Millisecond), e.plan.ObjectID,
	)
	if err != nil {
		return nil, fmt.Errorf("droneRepeat: %w", err)
	}
	return packets, nil
}

func (e fieldMedicDroneAttackStep) fail(scheduleErr error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation &&
		peerSession.fieldMedicDroneAttacks[e.plan.ObjectID] == e.run
	if isCurrent {
		delete(peerSession.fieldMedicDroneAttacks, e.plan.ObjectID)
		if peerSession.zone != nil && peerSession.zone.Companion() != nil {
			peerSession.zone.Companion().ReleaseAttack(
				e.plan.ObjectID, e.plan.TargetObjectID,
			)
		}
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	}
	e.runtime.registry.mutex.Unlock()
	if !isCurrent {
		return
	}
	e.run.Stop()
	e.runtime.logger.Printf(
		"RakNet Field Medic drone attack stopped for %s: %v",
		e.sessionKey, scheduleErr,
	)
}
