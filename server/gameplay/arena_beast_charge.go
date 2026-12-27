package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// Build 103 chunk 78 gives the pet a separate wind-up and travel lifetime.
const arenaBeastWindup = 300 * time.Millisecond

type arenaBeastLaunch struct {
	charge *arenaHeroChargeRun
	petID  uint32
}

type arenaBeastTravel struct {
	pet      *arenaCombatPetRun
	revision uint64
	charge   *arenaHeroChargeRun
	pursuit  zonecompanion.Pursuit
	damage   game.DamageRange
}

type arenaBeastTravelStep struct {
	travel  *arenaBeastTravel
	elapsed time.Duration
}

func (e arenaBeastLaunch) launch() ([][]byte, error) {
	cast := e.charge
	registry := cast.runtime.registry
	registry.mutex.Lock()
	pet := cast.world.combatPets[e.petID]
	if pet == nil || pet.kind != arenaCombatPetBeast || !pet.isPublished || pet.isCharging ||
		pet.generation != cast.generation || pet.ownerObjectID != cast.objectID {
		registry.mutex.Unlock()
		return nil, nil
	}
	owner, actor, isCurrent := pet.currentLocked()
	now := cast.runtime.now()
	if !isCurrent || owner.deployedHitPoint() <= 0 || actor.IsAttackDisabled || actor.IsAbilityControlled || now.Before(actor.SpawnMovementEndsAt) {
		registry.mutex.Unlock()
		return nil, nil
	}
	actor.Position = actor.PositionAt(now)
	// Chunk 78 offsets the requested point toward the caster and to the pet's side.
	start, goal := game.Vec3(cast.start), game.Vec3(cast.targetPosition)
	back := start.Sub(goal)
	if back.Length() > 0 {
		back = back.Scale(1 / back.Length())
	}
	side := game.Vec3{X: back.Y, Y: -back.X}
	offset := actor.Position.Sub(start)
	if side.X*offset.X+side.Y*offset.Y < 0 {
		side = side.Scale(-1)
	}
	spacing := owner.deployedCampaignActorFootprintRadius() + actor.ActorFootprintRadius()
	desired := goal.Add(back.Add(side).Scale(spacing))
	point, isReachable, err := navigationClippedMovementDestination(registry.abilityNavigationLocked(owner), actor.Position, desired, max(actor.ActorFootprintRadius(), 0.25))
	if err != nil {
		registry.mutex.Unlock()
		return nil, fmt.Errorf("petFlank: %w", err)
	}
	if !isReachable || actor.Position.Sub(point).Length() > 125 || actor.Position == point {
		registry.mutex.Unlock()
		return nil, nil
	}
	profile, err := owner.beastPetDamageProfile()
	if err != nil {
		registry.mutex.Unlock()
		return nil, fmt.Errorf("chargeProfile: %w", err)
	}
	pet.attackRevision++
	if pet.activeAttack != nil {
		pet.activeAttack.Stop()
		pet.activeAttack = nil
	}
	if pet.attackCancel != nil {
		pet.attackCancel()
		pet.attackCancel = nil
	}
	if pet.cycleCancel != nil {
		pet.cycleCancel()
		pet.cycleCancel = nil
	}
	companions := pet.world.companion
	if actor.TargetObjectID != 0 {
		companions.ReleaseAttack(actor.ObjectID, actor.TargetObjectID)
	}
	if actor.PursuitObjectID != 0 {
		companions.CancelPursuit(actor.ObjectID, actor.PursuitObjectID, actor.Position, actor.PursuitRevision)
	}
	pursuit, damage, packets, err := owner.reserveBeastCharge(companions, actor, zonenpc.Snapshot{}, &point, profile, now)
	if err != nil || pursuit.ObjectID == 0 {
		registry.mutex.Unlock()
		resumeErr := pet.scheduleMeleePoll(arenaPetTargetPoll)
		if err != nil || resumeErr != nil {
			return nil, fmt.Errorf("petCharge: %w", errors.Join(err, resumeErr))
		}
		return nil, nil
	}
	pet.isCharging = true
	attack := &arenaHeroChargeRun{runtime: cast.runtime, packet: cast.packet, sessionKey: cast.sessionKey,
		gameID: cast.gameID, generation: cast.generation, objectID: pet.objectID, abilityID: cast.abilityID,
		start: raknet.Vector3(pursuit.Position), destination: raknet.Vector3(pursuit.TargetPosition),
		definition: cast.definition, creature: cast.creature, damage: cast.damage, beastSweep: newBeastChargeSweep(pursuit.Position)}
	attack.targetObjectID = cast.targetObjectID
	attack.definition.HitEffectName = "beastSentinel_charge_petHit.ServerEventDef"
	travel := &arenaBeastTravel{pet: pet, revision: pet.attackRevision, charge: attack, pursuit: pursuit, damage: damage}
	registry.mutex.Unlock()
	var producers []raknet.ScheduledPacketProducer
	for elapsed := time.Duration(0); ; {
		elapsed = min(elapsed+50*time.Millisecond, pursuit.TravelDuration)
		step := arenaBeastTravelStep{travel: travel, elapsed: elapsed}
		producers = append(producers, raknet.ScheduledPacketProducer{Delay: elapsed, Produce: step.advance})
		if elapsed == pursuit.TravelDuration {
			break
		}
	}
	producers = registry.producerGuard.scheduledProducers(pet.sessionKey, producers)
	packet := cast.packet.Autonomous()
	var cancel raknet.CancelSchedule
	if packet.ScheduleGroupResult != nil {
		cancel, err = packet.ScheduleGroupResult(producers, travel.fail)
	} else if packet.ScheduleGroup != nil {
		cancel, err = packet.ScheduleGroup(producers)
	}
	if err == nil && cancel == nil {
		err = errors.New("pet charge schedule unavailable")
	}
	if err != nil {
		travel.fail(err)
		return nil, fmt.Errorf("petSchedule: %w", err)
	}
	registry.mutex.Lock()
	if pet.isCharging && pet.attackRevision == travel.revision {
		pet.attackCancel = cancel
	} else {
		cancel()
	}
	registry.mutex.Unlock()
	return packets, nil
}

func (e arenaBeastTravelStep) advance() ([][]byte, error) {
	t := e.travel
	pet := t.pet
	registry := pet.runtime.registry
	registry.mutex.Lock()
	owner, actor, isCurrent := pet.currentLocked()
	if !isCurrent || pet.attackRevision != t.revision || !pet.isCharging {
		registry.mutex.Unlock()
		return nil, nil
	}
	position := actor.PositionAt(pet.runtime.now())
	isFinal := e.elapsed == t.pursuit.TravelDuration
	if owner.deployedHitPoint() <= 0 || t.pursuit.Revision != 0 && actor.PursuitRevision != t.pursuit.Revision {
		registry.mutex.Unlock()
		t.fail(errors.New("pet charge interrupted"))
		return nil, nil
	}
	if isFinal && t.pursuit.Revision != 0 {
		if !pet.world.companion.ReleasePursuit(pet.objectID, t.pursuit.TargetObjectID, t.pursuit.Revision) {
			registry.mutex.Unlock()
			t.fail(errors.New("pet pursuit unavailable"))
			return nil, nil
		}
		position = actor.PursuitPosition
	}
	packets, err := t.charge.contactLocked(owner, nil, raknet.Vector3(position), arenaBeastWindup+e.elapsed)
	if err != nil {
		t.fail(err)
		return nil, fmt.Errorf("petContact: %w", err)
	}
	if !isFinal {
		return packets, nil
	}
	terminal, err := t.arrive()
	if err != nil {
		return packets, fmt.Errorf("petArrival: %w", err)
	}
	return append(packets, terminal...), nil
}

func (e *arenaBeastTravel) arrive() ([][]byte, error) {
	pet := e.pet
	registry := pet.runtime.registry
	registry.mutex.Lock()
	owner, actor, isCurrent := pet.currentLocked()
	if !isCurrent || pet.attackRevision != e.revision || !pet.isCharging {
		registry.mutex.Unlock()
		return nil, nil
	}
	pet.isCharging = false
	pet.attackCancel = nil
	timestamp := e.charge.packet.SourceTime + uint64((arenaBeastWindup+e.pursuit.TravelDuration)/time.Millisecond)
	targets := arenaAbilityTargets{runtime: pet.runtime, source: owner, definition: e.charge.definition,
		timestamp: timestamp, hits: make(map[uint32]arenaAbilityHit)}
	packets, err := beastPetChargeArrivalPackets(actor)
	target, isFound := targets.NPC(e.charge.targetObjectID)
	if err == nil && e.charge.targetObjectID != 0 && isFound && !targets.isIntangible(e.charge.targetObjectID, pet.runtime.now()) {
		bonus := companionDirectAttackBonus(e.charge.definition, actor.DirectAttackDamage)
		damage := game.DamageRange{Minimum: e.damage.Minimum*(1+actor.DamageBuff) + bonus, Maximum: e.damage.Maximum*(1+actor.DamageBuff) + bonus}
		plan := zoneability.AreaPlan{SourceObjectID: pet.objectID, AbilityID: e.charge.abilityID, Definition: e.charge.definition,
			Center: actor.Position, Damage: damage, Target: []zonenpc.Snapshot{target}, IsSingleTarget: true}
		var results []zoneability.AreaResult
		results, err = zoneability.CommitArea(registry.arenaMatches[pet.gameID].random, &targets, plan, e.charge.creature, owner.binding.Difficulty, pet.runtime.program.Critical)
		if err == nil {
			var hits [][]byte
			hits, err = targets.packets(results)
			packets = append(packets, hits...)
		}
	}
	registry.mutex.Unlock()
	targets.finish()
	resumeErr := pet.scheduleMeleePoll(arenaPetTargetPoll)
	if err != nil || resumeErr != nil {
		return packets, fmt.Errorf("chargeFinish: %w", errors.Join(err, resumeErr))
	}
	return packets, nil
}

func (e *arenaBeastTravel) fail(cause error) {
	pet := e.pet
	registry := pet.runtime.registry
	registry.mutex.Lock()
	owner, actor, isCurrent := pet.currentLocked()
	if !isCurrent || pet.attackRevision != e.revision || !pet.isCharging {
		registry.mutex.Unlock()
		return
	}
	pet.isCharging = false
	pet.attackCancel = nil
	actor.Position = actor.PositionAt(pet.runtime.now())
	if pet.world.companion.CancelPursuit(pet.objectID, e.pursuit.TargetObjectID, actor.Position, e.pursuit.Revision) {
		packets, err := beastPetChargeArrivalPackets(actor)
		if err != nil {
			cause = errors.Join(cause, err)
		} else {
			registry.queueArenaForcePulsePacketsLocked(pet.gameID, packets)
		}
	}
	registry.mutex.Unlock()
	if owner.deployedHitPoint() > 0 {
		err := pet.scheduleMeleePoll(arenaPetTargetPoll)
		if err != nil {
			cause = errors.Join(cause, err)
		}
	}
	if cause != nil && pet.runtime.logger != nil {
		pet.runtime.logger.Printf("Arena pet charge stopped: %v", cause)
	}
}
