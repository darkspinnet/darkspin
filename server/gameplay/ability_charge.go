package gameplay

import (
	"errors"
	"fmt"
	"log"
	"math"
	"sync"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	actionraknet "github.com/darkspinnet/darkspin/server/zone/action/raknet103"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
	companionraknet "github.com/darkspinnet/darkspin/server/zone/companion/raknet103"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

type heroChargeModifier struct {
	targetObjectID uint32
	instanceID     uint32
	expiresAt      time.Time
	isPublished    bool
	cancel         func()
	tauntThreat    heroTauntThreat
}

type heroChargeRun struct {
	mutex              sync.Mutex
	npc                *zonenpc.Session
	companion          *zonecompanion.Session
	modifierPool       *modifierPool
	effectPool         *attachedEffectPool
	assetName          string
	modifiers          []heroChargeModifier
	petPursuit         zonecompanion.Pursuit
	effectPackets      [][]byte
	effectObjectID     uint32
	effectSlot         uint8
	isEffectAttached   bool
	isAnimationActive  bool
	isSpeedActive      bool
	movement           *heroChargeMovement
	animationStartTime time.Time
	animationTimestamp uint64
	cancel             raknet.CancelSchedule
	isCleaned          bool
	zone               *zone.Zone
	userID             uint64
	generation         uint64
	ownerObjectID      uint32
	petFollowRevision  uint64
	petStartedAt       time.Time
	petDeadline        time.Time
	petDestination     game.Vec3
	now                func() time.Time
	isHeroImpacted     bool
	isHeroLanded       bool // guarded by the registry mutex
	isPetPending       bool
	registry           *gameplaySessionRegistry
	timer              zone.Timer
	retiredPet         zonecompanion.Actor
}

const beastPetChargeSpeedIncrease = float32(3)

func (e *heroChargeRun) Stop() [][]byte {
	if e == nil {
		return nil
	}
	e.mutex.Lock()
	isCleaned := e.isCleaned
	e.mutex.Unlock()
	if isCleaned {
		return nil
	}
	retirement := chargeRunRetirement{run: e}
	if e.timer == nil {
		log.Printf("RakNet charge retirement timer unavailable owner=%d", e.ownerObjectID)
		return nil
	}
	cancel, err := e.timer.Schedule(0, retirement.execute)
	if err != nil || cancel == nil {
		log.Printf("RakNet charge retirement schedule failed owner=%d: %v", e.ownerObjectID, err)
	}
	return nil
}

func (e *heroChargeRun) stopLocked() [][]byte {
	if e == nil {
		return nil
	}
	e.mutex.Lock()
	cancel := e.cancel
	e.cancel = nil
	e.mutex.Unlock()
	if cancel != nil {
		cancel()
	}
	packets := e.cleanupLocked()
	return packets
}

// Interrupt stops a charge which has not reached impact. Once modifiers have
// been published, their scheduled deletion remains authoritative even if the
// player starts another interruptible action.
func (e *heroChargeRun) Interrupt() [][]byte {
	if e == nil {
		return nil
	}
	e.mutex.Lock()
	isImpacted := e.isHeroImpacted || len(e.modifiers) != 0
	e.mutex.Unlock()
	packets := e.resetChargeSpeedLocked()
	packets = append(packets, e.resetPhantomAnimationLocked()...)
	if isImpacted {
		return packets
	}
	return append(packets, e.stopLocked()...)
}

func (e *heroChargeRun) addModifier(modifier heroChargeModifier) bool {
	if e == nil || modifier.targetObjectID == 0 || modifier.instanceID == 0 ||
		modifier.expiresAt.IsZero() {
		return false
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	if e.isCleaned {
		return false
	}
	e.modifiers = append(e.modifiers, modifier)
	return true
}

func (e *heroChargeRun) releaseEffectLocked() [][]byte {
	if e == nil {
		return nil
	}
	e.mutex.Lock()
	if !e.isEffectAttached {
		e.mutex.Unlock()
		return nil
	}
	e.isEffectAttached = false
	packets := clonePendingPackets(e.effectPackets)
	e.mutex.Unlock()
	if e.registry != nil {
		e.registry.queueChargePacketsLocked(e.zone, packets)
		packets = nil
	}
	if e.effectPool != nil {
		e.effectPool.Release(e.effectObjectID, e.effectSlot)
	}
	return packets
}

func (e *heroChargeRun) cleanupLocked() [][]byte {
	if e == nil {
		return nil
	}
	if e.registry != nil {
		e.registry.retireChargeModifiersLocked(e, 0)
	}
	effectPackets := e.resetChargeSpeedLocked()
	effectPackets = append(effectPackets, e.releaseEffectLocked()...)
	effectPackets = append(effectPackets, e.resetPhantomAnimationLocked()...)
	if e.registry != nil {
		e.registry.pruneChargeRunLocked(e)
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	if e.isCleaned {
		return effectPackets
	}
	e.isCleaned = true
	if e.petPursuit.ObjectID != 0 && e.companion != nil {
		at := time.Now()
		if e.now != nil {
			at = e.now()
		}
		petPackets := e.retirePetLocked(at)
		e.deferPetRetirement(petPackets)
	}
	return effectPackets
}

type heroChargeSchedule struct {
	payment             *targetedAreaPayment
	runtime             campaignAbilityCommandRuntime
	packet              raknet.Packet
	sessionKey          string
	generation          uint64
	sourceObjectID      uint32
	abilityID           uint32
	targetObjectID      uint32
	creatureIndex       uint32
	previousManaPoint   float32
	destination         raknet.Vector3
	targetPosition      raknet.Vector3
	startPosition       raknet.Vector3
	chargeSpeed         float32
	impactDelay         time.Duration
	relaxDelay          time.Duration
	petImpactDelay      time.Duration
	finishDelay         time.Duration
	creature            game.GameplayCreature
	definition          sim.AbilityDefinition
	damage              game.DamageRange
	petDamage           game.DamageRange
	heroSweep           *beastChargeSweep
	phantomSweep        *phantomChargeSweep
	petSweep            *beastChargeSweep
	petPursuit          zonecompanion.Pursuit
	binding             game.GameplayBinding
	run                 *heroChargeRun
	cooldownReservation zoneability.CooldownReservation
	releaseReservation  zoneaction.ReleaseReservation
	releasePacket       []byte
}

func (e heroChargeSchedule) petImpact() ([][]byte, error) {
	if e.petPursuit.ObjectID == 0 {
		return nil, nil
	}
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !e.isPetCurrent(peerSession, isFound) {
		packets := e.run.retirePet(e.runtime.now())
		if isFound && peerSession.generation == e.generation {
			delete(peerSession.beastChargeRuns, e.run)
			e.runtime.registry.sessions[e.sessionKey] = peerSession
		}
		e.run.queuePetRetirementLocked(packets)
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	isReleased := e.petPursuit.TravelDuration == 0
	if !isReleased {
		isReleased = peerSession.zone.Companion().ReleasePursuit(
			e.petPursuit.ObjectID, e.petPursuit.TargetObjectID,
			e.petPursuit.Revision,
		)
	}
	if !isReleased {
		packets := e.run.retirePet(e.runtime.now())
		delete(peerSession.beastChargeRuns, e.run)
		e.runtime.registry.sessions[e.sessionKey] = peerSession
		e.run.queuePetRetirementLocked(packets)
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	e.run.mutex.Lock()
	e.run.petPursuit = zonecompanion.Pursuit{}
	e.run.isPetPending = false
	e.run.mutex.Unlock()
	delete(peerSession.beastChargeRuns, e.run)
	pet, isPetFound := peerSession.zone.Companion().Snapshot(e.petPursuit.ObjectID)
	if !isPetFound || pet.HitPoint <= 0 {
		e.runtime.registry.sessions[e.sessionKey] = peerSession
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	results, transitions, modifierPackets, err := e.commitBeastPassThrough(
		&peerSession, e.petSweep, pet.ObjectID, pet.Position, e.petImpactDelay,
	)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("beastPetChargePassThrough: %w", err)
	}
	terminalResult, terminalTransition, isTerminalHit, err :=
		e.commitBeastPetTerminal(&peerSession, pet)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("beastPetChargeTerminal: %w", err)
	}
	if isTerminalHit {
		results = append(results, terminalResult)
		transitions = append(transitions, terminalTransition)
	}
	if activation, isActivationFound :=
		peerSession.sagePassiveActivations[pet.ObjectID]; isActivationFound {
		activation.Position = raknet.Vector3(pet.Position)
		activation.TargetObjectID = 0
		activation.Attack = nil
		peerSession.sagePassiveActivations[pet.ObjectID] = activation
	}
	binding := peerSession.binding
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	arrivalPackets, err := beastPetChargeArrivalPackets(pet)
	if err != nil {
		return nil, fmt.Errorf("beastPetChargeArrival: %w", err)
	}
	impact := campaignPointBlankImpact{
		assetName:  "beastSentinel_charge_petHit.ServerEventDef",
		attackerID: pet.ObjectID, source: raknet.Vector3(pet.Position),
	}
	damagePackets, err := e.runtime.damage.publishAreaResults(
		e.packet, e.sessionKey, e.generation, pet.ObjectID,
		e.packet.SourceTime+uint64(e.petImpactDelay/time.Millisecond), binding,
		results, transitions, impact.marshal, true,
	)
	if err != nil {
		return nil, fmt.Errorf("beastPetChargePublish: %w", err)
	}
	resumePackets, err := e.resumeBeastPet()
	if err != nil {
		return nil, fmt.Errorf("beastPetChargeResume: %w", err)
	}
	packets := append(arrivalPackets, damagePackets...)
	packets = append(packets, modifierPackets...)
	return append(packets, resumePackets...), nil
}

func (e heroChargeSchedule) commitBeastPassThrough(
	peerSession *gameplayPeerSession, sweep *beastChargeSweep, objectID uint32, position game.Vec3, elapsed time.Duration,
) ([]zoneability.AreaResult, []campaignDamageTransition, [][]byte, error) {
	targets := sweep.contacts(peerSession.zone.NPCs(), position, e.definition.Radius)
	if len(targets) == 0 {
		return nil, nil, nil, nil
	}
	random := peerSession.zone.NPCRandom()
	if objectID == e.sourceObjectID {
		random = peerSession.zone.Population().Random()
	}
	plan := zoneability.AreaPlan{
		SourceObjectID: objectID, AbilityID: e.abilityID,
		Definition: e.definition, Damage: e.damage,
		Center: position, Target: targets,
	}
	results, err := zoneability.CommitArea(
		random, peerSession.zone.NPCs(), plan,
		e.creature, peerSession.binding.Difficulty, e.runtime.program.Critical,
	)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("damage: %w", err)
	}
	transitions := make([]campaignDamageTransition, 0, len(results))
	for index, result := range results {
		transition, transitionErr := peerSession.applyCampaignDamageTransition(
			result.Damage,
		)
		if transitionErr != nil {
			return nil, nil, nil, fmt.Errorf("transition[%d]: %w", index, transitionErr)
		}
		transitions = append(transitions, transition)
	}
	packets, err := e.runtime.damage.applyHitPushesLocked(peerSession, e.packet, e.sessionKey, e.generation,
		objectID, plan.Center, e.packet.SourceTime+uint64(elapsed/time.Millisecond), plan, results)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("chargeKnockup: %w", err)
	}
	return results, transitions, packets, nil
}

func (e heroChargeSchedule) commitBeastPetTerminal(
	peerSession *gameplayPeerSession, pet zonecompanion.Actor,
) (zoneability.AreaResult, campaignDamageTransition, bool, error) {
	target, isTargetFound := peerSession.zone.NPCs().NPC(e.petPursuit.TargetObjectID)
	if !isTargetFound || target.IsDefeated || target.HitPoint <= 0 {
		return zoneability.AreaResult{}, campaignDamageTransition{}, false, nil
	}
	selectedDamage, err := sim.SelectRankDamage(
		peerSession.zone.NPCRandom(),
		sim.DamageRange{Minimum: e.petDamage.Minimum, Maximum: e.petDamage.Maximum},
	)
	if err != nil {
		return zoneability.AreaResult{}, campaignDamageTransition{}, false,
			fmt.Errorf("damage: %w", err)
	}
	selectedDamage *= 1 + pet.DamageBuff
	selectedDamage += companionDirectAttackBonus(e.definition, pet.DirectAttackDamage)
	critical, err := sim.ResolveCriticalDamage(
		peerSession.zone.NPCRandom(), selectedDamage, peerSession.binding.Difficulty,
		sim.CriticalProfile{
			Rating: e.creature.CriticalRating, AutoCrit: e.creature.AutoCrit,
			DamageIncrease: e.creature.CriticalDamageIncrease,
		},
		e.runtime.program.Critical,
	)
	if err != nil {
		return zoneability.AreaResult{}, campaignDamageTransition{}, false,
			fmt.Errorf("critical: %w", err)
	}
	damage, err := peerSession.zone.NPCs().Hit(zonenpc.HitRequest{
		SourceObjectID: pet.ObjectID,
		TargetObjectID: target.Plan.ObjectID,
		Damage:         critical.Damage,
		SourcePosition: &pet.Position,
		Metadata: zonenpc.DamageMetadata{
			DamageSource:      uint32(physicalDamageSource),
			DamageType:        e.definition.DamageType,
			DescriptorMask:    e.definition.DescriptorMask,
			IsDamageTypeKnown: e.definition.IsDamageTypeFound,
		},
	})
	if err != nil {
		return zoneability.AreaResult{}, campaignDamageTransition{}, false,
			fmt.Errorf("commit: %w", err)
	}
	transition, err := peerSession.applyCampaignDamageTransition(damage)
	if err != nil {
		return zoneability.AreaResult{}, campaignDamageTransition{}, false,
			fmt.Errorf("transition: %w", err)
	}
	definition := e.definition
	definition.DamageSource = uint32(physicalDamageSource)
	definition.IsDamageSourceFound = true
	result := zoneability.AreaResult{
		Snapshot: target, Damage: damage, IsCritical: critical.IsCritical,
		Definition: definition,
	}
	return result, transition, true, nil
}

func (e heroChargeSchedule) resumeBeastPet() ([][]byte, error) {
	return e.runtime.damage.startBeastPetAttack(
		e.packet, e.sessionKey, e.generation,
		e.packet.SourceTime+uint64(e.petImpactDelay/time.Millisecond),
	)
}

func beastPetChargeArrivalPackets(pet zonecompanion.Actor) ([][]byte, error) {
	if pet.ObjectID == 0 || pet.HitPoint <= 0 {
		return nil, nil
	}
	positionPacket, err := raknet.MarshalApplication(raknet.ObjectUpdateMessage{
		ObjectID: pet.ObjectID, PositionX: pet.Position.X,
		PositionY: pet.Position.Y, PositionZ: pet.Position.Z, IsVisible: true,
	})
	if err != nil {
		return nil, fmt.Errorf("positionMarshal: %w", err)
	}
	speedPacket, err := companionraknet.MovementSpeed(pet)
	if err != nil {
		return nil, fmt.Errorf("speedRestore: %w", err)
	}
	return [][]byte{positionPacket, speedPacket, chargeRepulsionPacket(pet.ObjectID, false)}, nil
}

func (e heroChargeSchedule) isCurrent(
	peerSession gameplayPeerSession, isFound bool,
) bool {
	return isFound && peerSession.generation == e.generation &&
		peerSession.heroCharge == e.run
}

func (e heroChargeSchedule) impact() ([][]byte, error) {
	packets, err := e.contact(true)
	if err != nil {
		return nil, fmt.Errorf("chargeImpact: %w", err)
	}
	return packets, nil
}

func (e heroChargeSchedule) contact(isArrival bool) ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isPhantom := e.definition.Name == "PhantomCharge"
	if !e.isCurrent(peerSession, isFound) || (e.payment != nil && !e.payment.isPaid) || (isPhantom &&
		(peerSession.zone == nil || peerSession.deployedObjectID != e.sourceObjectID || peerSession.deployedHitPoint() <= 0)) {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	if isArrival {
		err := peerSession.teleportPlayer(e.runtime.now(), e.destination, e.run)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroChargePosition: %w", err)
		}
		e.run.isHeroLanded = true
	}
	if e.definition.Name == "BioRandom2" {
		return e.impactRoar(&peerSession)
	}
	npcSession := peerSession.zone.NPCs()
	var targets []zonenpc.Snapshot
	casterRadius := float32(0)
	now := e.runtime.now()
	if isPhantom {
		casterRadius = peerSession.deployedCampaignActorFootprintRadius()
		if casterRadius <= 0 {
			casterRadius = phantomChargeFootprint(e.runtime.program, e.creature.Noun, e.definition.Radius/phantomChargeTriggerMultiplier)
		}
		reach := game.Vec3(e.destination).Sub(e.phantomSweep.previous).Length() + phantomChargeTriggerMultiplier*casterRadius
		for _, candidate := range nearbyTargets(npcSession, game.Vec3(e.destination), reach) {
			if phantomChargeCampaignTarget(npcSession, candidate, now) &&
				e.phantomSweep.contact(game.Vec3(e.destination), candidate, casterRadius, candidate.Plan.ActorFootprintRadius()) {
				targets = append(targets, candidate)
			}
		}
		e.phantomSweep.previous = game.Vec3(e.destination)
		if !isArrival && len(targets) == 0 {
			e.runtime.registry.mutex.Unlock()
			return nil, nil
		}
	} else {
		targets = e.damageTargets(npcSession)
	}
	plan := zoneability.AreaPlan{
		SourceObjectID: e.sourceObjectID,
		AbilityID:      e.abilityID,
		Definition:     e.definition,
		Damage:         e.damage,
		Center:         game.Vec3(e.destination),
		Target:         targets,
	}
	results, err := zoneability.CommitArea(
		peerSession.zone.Population().Random(), peerSession.zone.NPCs(), plan,
		e.creature, peerSession.binding.Difficulty, e.runtime.program.Critical,
	)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroChargeDamage: %w", err)
	}
	transitions := make([]campaignDamageTransition, 0, len(results))
	for index, result := range results {
		transition, transitionErr := peerSession.applyCampaignDamageTransition(result.Damage)
		if transitionErr != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroChargeTransition[%d]: %w", index, transitionErr)
		}
		transitions = append(transitions, transition)
	}
	var statusTargets []zonenpc.Snapshot
	var modifierPackets [][]byte
	if e.definition.Name == "BeastCharge" {
		modifierPackets, err = e.runtime.damage.applyHitPushesLocked(&peerSession, e.packet, e.sessionKey, e.generation,
			e.sourceObjectID, plan.Center, e.packet.SourceTime+uint64(e.impactDelay/time.Millisecond), plan, results)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("chargeKnockup: %w", err)
		}
	} else {
		statusTargets = e.statusTargets(peerSession.zone.NPCs(), results)
	}
	for _, npc := range statusTargets {
		duration := zonenpc.CrowdControlDuration(npc.Plan, e.definition.StatusDuration)
		at := e.runtime.now()
		var control zonenpc.PlayerControlAdmission
		if e.definition.Name == "EntanglingRush" && e.definition.RootModifierID == util.HashID("EntanglingRushModifier") ||
			e.definition.Name == "PhantomCharge" && e.definition.RootModifierID == util.HashID("PhantomSilence") {
			var isAdmitted bool
			control, isAdmitted = peerSession.zone.NPCs().PlanPlayerControl(npc.Plan.ObjectID, zonenpc.RootControlCategory, at, duration)
			if !isAdmitted {
				continue
			}
			duration = control.Duration
		}
		expiresAt := at.Add(duration)
		instanceID, allocateErr := e.runtime.modifierPool.Allocate()
		if allocateErr != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroChargeModifier[%d]: %w", npc.Plan.ObjectID, allocateErr)
		}
		reaction, isAdmitted, applyErr := e.admitStatusLocked(&peerSession, npc.Plan.ObjectID, instanceID, expiresAt)
		if applyErr != nil {
			releaseErr := e.runtime.modifierPool.Release(instanceID)
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroChargeStatus[%d]: %w", npc.Plan.ObjectID, errors.Join(applyErr, releaseErr))
		}
		if !isAdmitted {
			releaseErr := e.runtime.modifierPool.Release(instanceID)
			if releaseErr != nil {
				e.runtime.registry.mutex.Unlock()
				return nil, fmt.Errorf("deniedRelease: %w", releaseErr)
			}
			continue
		}
		modifier := heroChargeModifier{
			targetObjectID: npc.Plan.ObjectID, instanceID: instanceID,
			expiresAt: expiresAt,
		}
		if !e.run.addModifier(modifier) {
			e.clearStatus(peerSession.zone.NPCs(), npc.Plan.ObjectID, instanceID, expiresAt)
			_ = e.runtime.modifierPool.Release(instanceID)
			continue
		}
		modifierPacket, marshalErr := effectraknet.ModifierCreate(
			effectraknet.ModifierCreateRequest{
				SourceObjectID: e.sourceObjectID, TargetObjectID: npc.Plan.ObjectID,
				ModifierID: e.definition.RootModifierID, InstanceID: instanceID,
				Duration:  duration,
				Timestamp: e.packet.SourceTime + uint64(e.impactDelay/time.Millisecond),
			},
		)
		if marshalErr != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroChargeModifierMarshal[%d]: %w", npc.Plan.ObjectID, marshalErr)
		}
		commitErr := e.commitModifierLocked(&peerSession, instanceID, modifierPacket)
		if commitErr != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("chargeCommit: %w", commitErr)
		}
		peerSession.zone.NPCs().RecordPlayerControl(control)
		e.runtime.registry.queueLaserControlReactionLocked(e.sessionKey, &peerSession, reaction)
	}
	if !isArrival {
		e.runtime.registry.sessions[e.sessionKey] = peerSession
		e.runtime.registry.mutex.Unlock()
		packets, publishErr := e.runtime.damage.publishAreaResults(
			e.packet, e.sessionKey, e.generation, e.sourceObjectID,
			e.packet.SourceTime+uint64(e.impactDelay/time.Millisecond),
			e.binding, results, transitions, phantomChargeSlideEffect, true,
		)
		if publishErr != nil {
			return nil, fmt.Errorf("phantomPublish: %w", publishErr)
		}
		return packets, nil
	}
	if isPhantom && e.targetObjectID != 0 {
		endpointResults, endpointTransitions := e.phantomChargeEndpointLocked(&peerSession, plan, casterRadius, now)
		results = append(results, endpointResults...)
		transitions = append(transitions, endpointTransitions...)
	}
	if e.definition.Name == "BeastCharge" {
		e.run.mutex.Lock()
		e.run.isHeroImpacted = true
		e.run.mutex.Unlock()
	}
	e.run.movement.end()
	speedPacket, speedErr := peerSession.chargeMovementPacket(e.runtime.registry, e.sourceObjectID)
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	if speedErr != nil {
		return nil, fmt.Errorf("heroChargeSpeedRestore: %w", speedErr)
	}

	positionPacket, err := raknet.MarshalApplication(raknet.ObjectUpdateMessage{
		ObjectID: e.sourceObjectID, PositionX: e.destination.X,
		PositionY: e.destination.Y, PositionZ: e.destination.Z, IsVisible: true,
	})
	if err != nil {
		return nil, fmt.Errorf("heroChargePositionMarshal: %w", err)
	}
	stopPackets, err := marshalZonePlayerStop(e.sourceObjectID, e.destination)
	if err != nil {
		return nil, fmt.Errorf("heroChargeStopMarshal: %w", err)
	}
	var effect func(zoneability.AreaResult) ([]byte, error)
	if isPhantom {
		effect = phantomChargeSlideEffect
	} else if e.definition.Name == "BeastCharge" && e.definition.HitEffectName != "" {
		impact := newBeastChargeImpact(e.definition.HitEffectName, game.Vec3(e.destination),
			game.Vec3(e.startPosition), game.Vec3(e.destination))
		effect = impact.marshal
	} else if e.definition.HitEffectName != "" {
		impact := campaignPointBlankImpact{
			assetName: e.definition.HitEffectName, attackerID: e.sourceObjectID,
			source: e.destination,
		}
		effect = impact.marshal
	}
	damagePackets, err := e.runtime.damage.publishAreaResults(
		e.packet, e.sessionKey, e.generation, e.sourceObjectID,
		e.packet.SourceTime+uint64(e.impactDelay/time.Millisecond),
		e.binding, results, transitions, effect, true,
	)
	if err != nil {
		return nil, fmt.Errorf("heroChargePublish: %w", err)
	}
	packets := [][]byte{positionPacket}
	packets = append(packets, stopPackets...)
	packets = append(packets, speedPacket, chargeRepulsionPacket(e.sourceObjectID, false))
	if e.definition.Name == "EntanglingRush" {
		// Contact ends the running loop; ReleaseDelay belongs to the ending
		// animation, not an extra second of charging at a stationary target.
		animationPacket, animationErr := abilityraknet.Animation(
			e.sourceObjectID, e.definition.OutAnimationName,
			e.packet.SourceTime+uint64(e.impactDelay/time.Millisecond),
		)
		if animationErr != nil {
			return nil, fmt.Errorf("rushContactAnimation: %w", animationErr)
		}
		effectPacket, effectErr := raknet.MarshalApplication(raknet.ServerEventMessage{
			Asset:    util.HashID(e.definition.MuzzleEffectName),
			Position: e.targetPosition,
		})
		if effectErr != nil {
			return nil, fmt.Errorf("rushContactEffect: %w", effectErr)
		}
		packets = append(packets, animationPacket, effectPacket)
	}
	packets = append(packets, damagePackets...)
	packets = append(packets, modifierPackets...)
	e.run.mutex.Lock()
	e.run.isSpeedActive = false
	e.run.mutex.Unlock()
	return packets, nil
}

func (e heroChargeSchedule) impactRoar(
	peerSession *gameplayPeerSession,
) ([][]byte, error) {
	if peerSession == nil || peerSession.zone == nil ||
		e.definition.RootModifierID == 0 ||
		e.definition.SecondaryModifierID == 0 ||
		e.definition.TickDuration <= 0 || e.definition.StatusDuration <= 0 {
		e.runtime.registry.mutex.Unlock()
		return nil, errors.New("hero roar runtime unavailable")
	}
	now := e.runtime.now()
	npcSession := peerSession.zone.NPCs()
	acquired := make([]zonenpc.Snapshot, 0)
	for _, npc := range npcSession.LiveSnapshots() {
		id := npc.Plan.ObjectID
		if !zoneability.IsHostileTarget(npc) || npc.Plan.IsFixture ||
			npc.IsIntangibleAt(now) || npc.Plan.Position.Sub(game.Vec3(e.destination)).Length() >= e.definition.Radius+npc.Plan.SpatialRadius() {
			continue
		}
		if npc.HasAffixModifier("Unstoppable_NPCAffixModifier") || npc.ControlImmunity(now).Taunt > 0 {
			e.runtime.registry.queueControlImmunityLocked(peerSession, e.sourceObjectID, id)
			continue
		}
		duration := zonenpc.CrowdControlDuration(npc.Plan, e.definition.TickDuration)
		var control zonenpc.PlayerControlAdmission
		if !peerSession.binding.IsServerBot {
			var isAllowed bool
			control, isAllowed = npcSession.PlanPlayerControl(id, zonenpc.RootControlCategory, now, duration)
			if !isAllowed {
				continue
			}
			duration = control.Duration
		}
		instanceID, allocateErr := e.runtime.modifierPool.Allocate()
		if allocateErr != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroRoarTauntModifier: %w", allocateErr)
		}
		modifier := heroChargeModifier{
			targetObjectID: npc.Plan.ObjectID, instanceID: instanceID,
			expiresAt: now.Add(duration),
		}
		if !e.run.addModifier(modifier) {
			_ = e.runtime.modifierPool.Release(instanceID)
			continue
		}
		packet, marshalErr := effectraknet.ModifierCreate(
			effectraknet.ModifierCreateRequest{
				SourceObjectID: e.sourceObjectID,
				TargetObjectID: npc.Plan.ObjectID,
				ModifierID:     e.definition.RootModifierID,
				InstanceID:     instanceID,
				Duration:       duration,
				Timestamp: e.packet.SourceTime +
					uint64(e.impactDelay/time.Millisecond),
			},
		)
		if marshalErr != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroRoarTauntMarshal: %w", marshalErr)
		}
		commitErr := e.commitModifierLocked(peerSession, instanceID, packet)
		if commitErr != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("roarTauntCommit: %w", commitErr)
		}
		taunted, tauntErr := peerSession.zone.TauntHeroTargets(peerSession.binding.UserID, peerSession.generation,
			e.sourceObjectID, []uint32{id}, modifier.expiresAt)
		if tauntErr != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroRoarTaunt: %w", tauntErr)
		}
		acquired = append(acquired, taunted...)
		npcSession.RecordPlayerControl(control)
		e.commitRoarTauntThreatLocked(peerSession, npc, instanceID, now)
	}
	buffInstanceID, err := e.runtime.modifierPool.Allocate()
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroRoarBuffModifier: %w", err)
	}
	buff := heroChargeModifier{
		targetObjectID: e.sourceObjectID, instanceID: buffInstanceID,
		expiresAt: now.Add(e.definition.StatusDuration),
	}
	if !e.run.addModifier(buff) {
		_ = e.runtime.modifierPool.Release(buffInstanceID)
		e.runtime.registry.mutex.Unlock()
		return nil, errors.New("hero roar buff stopped")
	}
	buffPacket, err := effectraknet.ModifierCreate(
		effectraknet.ModifierCreateRequest{
			SourceObjectID: e.sourceObjectID, TargetObjectID: e.sourceObjectID,
			ModifierID: e.definition.SecondaryModifierID,
			InstanceID: buffInstanceID, Duration: e.definition.StatusDuration,
			Timestamp: e.packet.SourceTime + uint64(e.impactDelay/time.Millisecond),
		},
	)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroRoarBuffMarshal: %w", err)
	}
	err = e.commitModifierLocked(peerSession, buffInstanceID, buffPacket)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("roarBuffCommit: %w", err)
	}
	peerSession.roarReductionObjectID = e.sourceObjectID
	peerSession.roarReductionExpiresAt = now.Add(e.definition.StatusDuration)
	e.run.movement.end()
	speedPacket, speedErr := peerSession.chargeMovementPacket(e.runtime.registry, e.sourceObjectID)
	e.runtime.registry.sessions[e.sessionKey] = *peerSession
	e.runtime.registry.mutex.Unlock()
	if speedErr != nil {
		return nil, fmt.Errorf("heroRoarSpeedRestore: %w", speedErr)
	}

	positionPacket, err := raknet.MarshalApplication(raknet.ObjectUpdateMessage{
		ObjectID: e.sourceObjectID, PositionX: e.destination.X,
		PositionY: e.destination.Y, PositionZ: e.destination.Z, IsVisible: true,
	})
	if err != nil {
		return nil, fmt.Errorf("heroRoarPositionMarshal: %w", err)
	}
	plan := make([]zonenpc.SpawnPlan, 0, len(acquired))
	for _, npc := range acquired {
		plan = append(plan, npc.Plan)
	}
	actionPackets, err := e.runtime.npc.scheduleFirstActions(
		e.packet, e.sessionKey, e.generation, plan,
		e.packet.SourceTime+uint64(e.impactDelay/time.Millisecond),
	)
	if err != nil {
		return nil, fmt.Errorf("heroRoarTauntSchedule: %w", err)
	}
	packets := [][]byte{positionPacket, speedPacket, chargeRepulsionPacket(e.sourceObjectID, false)}
	if e.definition.ActivationEffectName != "" {
		// Roar's onFinishCharge emits a world effect at the resulting root;
		// attaching it to the caster changes its transform and scale.
		effectPacket, effectErr := raknet.MarshalApplication(raknet.DropPresentationMessage{
			Asset: util.HashID(e.definition.ActivationEffectName), Position: e.destination,
		})
		if effectErr != nil {
			return nil, fmt.Errorf("roarEffect: %w", effectErr)
		}
		packets = append(packets, effectPacket)
	}
	e.run.mutex.Lock()
	e.run.isSpeedActive = false
	e.run.mutex.Unlock()
	return append(packets, actionPackets...), nil
}

func (e heroChargeSchedule) predictRelax() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !e.isCurrent(member, isFound) {
		return nil, nil
	}
	packet, err := abilityraknet.Animation(e.sourceObjectID, e.definition.OutAnimationName,
		e.packet.SourceTime+uint64(e.relaxDelay/time.Millisecond))
	if err != nil {
		return nil, fmt.Errorf("chargePredict: %w", err)
	}
	return [][]byte{packet}, nil
}

func (e heroChargeSchedule) release() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	if !isCurrent {
		return nil, nil
	}
	packets := make([][]byte, 0, 2)
	if e.definition.Name == "PhantomCharge" {
		packets = append(packets, e.run.releaseEffectLocked()...)
		packets = append(packets, e.run.resetPhantomAnimationLocked()...)
	}
	if e.definition.Name == "EntanglingRush" {
		animationPacket, err := abilityraknet.AnimationReset(
			e.sourceObjectID,
			e.packet.SourceTime+uint64(e.finishDelay/time.Millisecond),
		)
		if err != nil {
			return nil, fmt.Errorf("rushReleaseAnimation: %w", err)
		}
		packets = append(packets, animationPacket)
	}
	if e.definition.Name == "BeastCharge" || e.definition.Name == "BioRandom2" {
		// The charge ends before its debuff and pet cleanup.
		peerSession.heroCharge = nil
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	} else if e.definition.OutAnimationName != "" && e.definition.Name != "EntanglingRush" {
		animationPacket, err := abilityraknet.Animation(
			e.sourceObjectID, e.definition.OutAnimationName,
			e.packet.SourceTime+uint64(e.finishDelay/time.Millisecond),
		)
		if err != nil {
			return nil, fmt.Errorf("heroChargeRelax: %w", err)
		}
		packets = append(packets, animationPacket)
	}
	packets = append(packets, e.releasePacket)
	// Publish through the guarded scheduled producer. Its commit observes the
	// terminal response and fans the presentation out to campaign peers.
	return packets, nil
}

func (e heroChargeSchedule) finish() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !isFound || peerSession.generation != e.generation {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	e.run.resetChargeSpeedLocked()
	e.run.resetPhantomAnimationLocked()
	peerSession = e.runtime.registry.sessions[e.sessionKey]
	if peerSession.heroCharge == e.run {
		peerSession.heroCharge = nil
	}
	delete(peerSession.beastChargeRuns, e.run)
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.run.releaseEffectLocked()
	e.runtime.registry.pruneChargeRunLocked(e.run)
	e.runtime.registry.mutex.Unlock()
	return nil, nil
}

func (e heroChargeSchedule) fail(scheduleErr error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	if isFound && peerSession.generation == e.generation {
		delete(peerSession.beastChargeRuns, e.run)
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	}
	if isCurrent {
		e.run.resetChargeSpeedLocked()
		e.run.resetPhantomAnimationLocked()
		peerSession = e.runtime.registry.sessions[e.sessionKey]
		peerSession.heroCharge = nil
		if e.payment == nil {
			restoreErr := peerSession.setCampaignCharacterManaPoints(e.creatureIndex, e.previousManaPoint)
			if restoreErr != nil {
				e.runtime.logger.Printf("Charge mana restore failed: %v", restoreErr)
			}
			peerSession.abilityCooldownSession().Rollback(e.cooldownReservation)
		}
		peerSession.abilityReleaseSession().Rollback(e.releaseReservation)
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	}
	petPackets := e.run.retirePet(e.runtime.now())
	e.run.queuePetRetirementLocked(petPackets)
	e.run.stopLocked()
	e.runtime.registry.mutex.Unlock()
	if !isCurrent {
		if e.definition.Name == "BeastCharge" && e.runtime.logger != nil {
			e.runtime.logger.Printf("RakNet detached Beast Charge pet stopped after schedule failure for %s: %v", e.sessionKey, scheduleErr)
		}
		return
	}
	e.runtime.logger.Printf(
		"RakNet hero charge stopped after schedule failure for %s: %v",
		e.sessionKey, scheduleErr,
	)
}

func (e heroChargeSchedule) damageTargets(npc *zonenpc.Session) []zonenpc.Snapshot {
	if e.heroSweep != nil {
		return e.heroSweep.contacts(npc, game.Vec3(e.destination), e.definition.Radius)
	}
	if e.definition.Name == "EntanglingRush" {
		target, isFound := npc.NPC(e.targetObjectID)
		if !isFound || target.IsDefeated || target.HitPoint <= 0 ||
			target.Faction != zonenpc.FactionNonPlayerAligned ||
			game.Vec3(e.targetPosition).Sub(target.Plan.Position).Length() >
				e.definition.Radius+target.Plan.NPCProfile.FootprintRadius {
			return nil
		}
		return []zonenpc.Snapshot{target}
	}
	target := make([]zonenpc.Snapshot, 0)
	for _, current := range npc.LiveSnapshots() {
		if !zoneability.IsHostileTarget(current) ||
			chargeSegmentDistance(
				game.Vec3(e.startPosition), game.Vec3(e.destination),
				current.Plan.Position,
			) > e.definition.Radius+current.Plan.NPCProfile.FootprintRadius {
			continue
		}
		target = append(target, current)
	}
	return target
}

func (e heroChargeSchedule) statusTargets(
	npc *zonenpc.Session, results []zoneability.AreaResult,
) []zonenpc.Snapshot {
	if e.definition.Name != "EntanglingRush" {
		target := make([]zonenpc.Snapshot, 0, len(results))
		for _, result := range results {
			if !result.Damage.IsDefeated && (e.definition.Name == "PhantomCharge" || !result.Damage.IsDamageImmune) {
				target = append(target, result.Snapshot)
			}
		}
		return target
	}
	target := make([]zonenpc.Snapshot, 0)
	for _, current := range npc.LiveSnapshots() {
		if current.Faction == zonenpc.FactionNonPlayerAligned &&
			game.Vec3(e.targetPosition).Sub(current.Plan.Position).Length() <= e.definition.Radius {
			target = append(target, current)
		}
	}
	return target
}

func (e heroChargeSchedule) admitStatusLocked(member *gameplayPeerSession,
	objectID, instanceID uint32, expiresAt time.Time,
) (laserModifierReaction, bool, error) {
	if e.definition.Name != "PhantomCharge" {
		isAdmitted, err := e.applyStatus(member.zone.NPCs(), objectID, instanceID, expiresAt)
		if err != nil {
			return laserModifierReaction{}, false, fmt.Errorf("chargeStatus: %w", err)
		}
		if !isAdmitted {
			target, isFound := member.zone.NPCs().NPC(objectID)
			if isFound && target.HitPoint > 0 && target.BlocksControlModifier("root", e.runtime.now()) {
				e.runtime.registry.queueControlImmunityLocked(member, e.sourceObjectID, objectID)
			}
		}
		return laserModifierReaction{}, isAdmitted, nil
	}
	reaction, isAdmitted, err := e.runtime.registry.admitLaserControlModifierLocked(member,
		e.sourceObjectID, objectID, instanceID, sim.AbilityStatusKindSilence, e.runtime.now(), expiresAt)
	if err != nil {
		return laserModifierReaction{}, false, fmt.Errorf("chargeControl: %w", err)
	}
	return reaction, isAdmitted, nil
}

func (e heroChargeSchedule) applyStatus(
	npc *zonenpc.Session, targetObjectID, instanceID uint32, expiresAt time.Time,
) (bool, error) {
	switch e.definition.Name {
	case "EntanglingRush":
		isAdmitted, err := npc.AdmitRootModifier(targetObjectID, instanceID, e.runtime.now(), expiresAt)
		if err != nil {
			return false, fmt.Errorf("chargeRoot: %w", err)
		}
		return isAdmitted, nil
	default:
		return false, errors.New("hero charge status unavailable")
	}
}

func (e heroChargeSchedule) clearStatus(
	npc *zonenpc.Session, targetObjectID, instanceID uint32, expiresAt time.Time,
) {
	switch e.definition.Name {
	case "EntanglingRush":
		npc.ClearRootModifier(targetObjectID, instanceID)
	case "PhantomCharge":
		npc.ClearSilenceModifier(targetObjectID, instanceID)
	}
}

func prepareBeastPetCharge(
	peerSession *gameplayPeerSession, target zonenpc.Snapshot, capturedTimes ...time.Time,
) (zonecompanion.Pursuit, game.DamageRange, [][]byte, error) {
	if peerSession == nil || peerSession.beastPetObjectID == 0 ||
		peerSession.zone == nil || peerSession.zone.Companion() == nil {
		return zonecompanion.Pursuit{}, game.DamageRange{}, nil, nil
	}
	damageProfile, profileErr := peerSession.beastPetDamageProfile()
	if profileErr != nil {
		return zonecompanion.Pursuit{}, game.DamageRange{}, nil,
			fmt.Errorf("beastChargeProfile: %w", profileErr)
	}
	companion := peerSession.zone.Companion()
	peerSession.retireBeastChargePets(time.Time{})
	pet, isPetFound := companion.Snapshot(peerSession.beastPetObjectID)
	if !isPetFound || pet.HitPoint <= 0 || !pet.IsCombatant {
		return zonecompanion.Pursuit{}, game.DamageRange{}, nil, nil
	}
	distance := pet.Position.Sub(target.Plan.Position).Length()
	if distance > 125 {
		return zonecompanion.Pursuit{}, game.DamageRange{}, nil, nil
	}
	if activation, isActivationFound :=
		peerSession.sagePassiveActivations[pet.ObjectID]; isActivationFound {
		if activation.Attack != nil {
			activation.Attack.Stop()
		}
		activation.Attack = nil
		activation.TargetObjectID = 0
		peerSession.sagePassiveActivations[pet.ObjectID] = activation
	}
	if pet.TargetObjectID != 0 {
		companion.ReleaseAttack(pet.ObjectID, pet.TargetObjectID)
	}
	if pet.PursuitObjectID != 0 {
		companion.CancelPursuit(
			pet.ObjectID, pet.PursuitObjectID, pet.Position, pet.PursuitRevision,
		)
	}
	pet, isPetFound = companion.Snapshot(pet.ObjectID)
	if !isPetFound {
		return zonecompanion.Pursuit{}, game.DamageRange{}, nil, nil
	}
	pursuit, damage, packets, err := peerSession.reserveBeastCharge(companion, pet, target, nil, damageProfile, capturedTimes...)
	if err != nil {
		return pursuit, damage, packets, fmt.Errorf("beastReserve: %w", err)
	}
	return pursuit, damage, packets, nil
}

func (peerSession *gameplayPeerSession) reserveBeastCharge(companion *zonecompanion.Session, pet zonecompanion.Actor,
	target zonenpc.Snapshot, chargePoint *game.Vec3, damageProfile game.DamageProfile, capturedTimes ...time.Time,
) (zonecompanion.Pursuit, game.DamageRange, [][]byte, error) {
	centerRange := float32(0.2) + pet.ActorFootprintRadius() + max(float32(0), target.Plan.ActorFootprintRadius())
	if chargePoint != nil {
		target.Plan.Position = *chargePoint
		centerRange = 0
	}
	distance := pet.Position.Sub(target.Plan.Position).Length()
	pursuit := zonecompanion.Pursuit{
		ObjectID: pet.ObjectID, TargetObjectID: target.Plan.ObjectID,
		Position: pet.Position, TargetPosition: target.Plan.Position,
		DesiredStopDistance: centerRange,
	}
	packets := make([][]byte, 0, 3)
	if distance > centerRange {
		at := time.Now()
		if len(capturedTimes) > 0 {
			at = capturedTimes[0]
		}
		movementBuff, isFound := companion.MovementSpeedBuff(pet.ObjectID, at)
		if !isFound {
			return zonecompanion.Pursuit{}, game.DamageRange{}, nil, nil
		}
		chargeSpeed := pet.CombatSpeed(8.5) * (1 + movementBuff + beastPetChargeSpeedIncrease)
		var reserved zonecompanion.Pursuit
		var isReserved bool
		var err error
		if chargePoint != nil {
			reserved, isReserved, err = companion.ReserveChargeTo(pet.ObjectID, *chargePoint, chargeSpeed, at)
		} else {
			reserved, isReserved, err = companion.ReserveActorForcedPursuit(
				pet.ObjectID, []zonenpc.Snapshot{target}, 0.2, 125,
				chargeSpeed, capturedTimes...,
			)
		}
		if err != nil {
			return zonecompanion.Pursuit{}, game.DamageRange{}, nil,
				fmt.Errorf("beastPetChargeReserve: %w", err)
		}
		if !isReserved {
			return zonecompanion.Pursuit{}, game.DamageRange{}, nil, nil
		}
		pursuit = reserved
		movePackets, err := companionraknet.Pursuit(pursuit)
		if err != nil {
			companion.CancelPursuit(
				pursuit.ObjectID, pursuit.TargetObjectID, pursuit.Position, pursuit.Revision,
			)
			return zonecompanion.Pursuit{}, game.DamageRange{}, nil,
				fmt.Errorf("beastPetChargeMove: %w", err)
		}
		speedPacket, err := heroChargeSpeedPacket(
			pet.ObjectID, chargeSpeed,
		)
		if err != nil {
			companion.CancelPursuit(
				pursuit.ObjectID, pursuit.TargetObjectID, pursuit.Position, pursuit.Revision,
			)
			return zonecompanion.Pursuit{}, game.DamageRange{}, nil,
				fmt.Errorf("beastPetChargeSpeed: %w", err)
		}
		packets = append(packets, speedPacket, chargeRepulsionPacket(pet.ObjectID, true))
		packets = append(packets, movePackets...)
	}
	damage, err := game.ResolveAbilityDamageRange(
		game.AbilityDamage{Minimum: 8, Maximum: 12, Coefficient: 0.05},
		damageProfile,
	)
	if err != nil {
		if pursuit.TravelDuration > 0 {
			companion.CancelPursuit(
				pursuit.ObjectID, pursuit.TargetObjectID, pursuit.Position, pursuit.Revision,
			)
		}
		return zonecompanion.Pursuit{}, game.DamageRange{}, nil,
			fmt.Errorf("beastPetChargeProjection: %w", err)
	}
	if peerSession.beastPetDamageIncrease > 0 {
		damage.Minimum *= 1 + peerSession.beastPetDamageIncrease
		damage.Maximum *= 1 + peerSession.beastPetDamageIncrease
	}
	return pursuit, damage, packets, nil
}

func (r campaignAbilityCommandRuntime) handleHeroCharge(
	req campaignCharacterAbilityRequest, peerSession gameplayPeerSession,
	creature game.GameplayCreature, definition sim.AbilityDefinition,
	activeAbilityID uint32, targetObjectID uint32, sessionKey string,
	abilityStartTime time.Time,
) ([][]byte, error) {
	if activeAbilityID == 0 || definition.Kind != sim.AbilityKindCharge ||
		definition.Range <= 0 || definition.Radius <= 0 ||
		definition.MovementSpeedMultiplier <= 0 || definition.AnimationName == "" ||
		definition.RootModifierID == 0 || definition.StatusDuration <= 0 ||
		(definition.Name != "BioRandom2" &&
			(definition.MinimumDamage <= 0 ||
				definition.MaximumDamage < definition.MinimumDamage)) ||
		peerSession.heroCharge != nil {
		r.registry.mutex.Unlock()
		return req.reject("charge definition or runtime unavailable")
	}
	target, isTargetFound := peerSession.zone.NPCs().NPC(targetObjectID)
	isTargetAvailable := isTargetFound && zoneability.IsHostileTarget(target)
	isCursorDirected := definition.Name == "EntanglingRush" ||
		definition.Name == "PhantomCharge" ||
		((definition.Name == "BeastCharge" || definition.Name == "BioRandom2") && !isTargetAvailable)
	if !isTargetAvailable && !isCursorDirected {
		r.registry.mutex.Unlock()
		return req.reject("charge target unavailable")
	}
	if !isTargetAvailable && definition.Name != "PhantomCharge" {
		targetObjectID = 0
	}
	projected, err := zoneability.ProjectTiming(creature, definition)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroChargeTiming: %w", err)
	}
	damage := game.DamageRange{}
	if projected.Name != "BioRandom2" {
		damage, err = zoneability.ProjectDamage(
			creature, projected, projected.MinimumDamage, projected.MaximumDamage,
		)
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroChargeDamage: %w", err)
		}
	}
	startPosition := peerSession.playerPosition
	targetPosition := req.command.Ability.CursorPosition
	if definition.Name == "BioRandom2" && isCursorDirected {
		targetObjectID = 0
		if isReportedZonePosition(req.command.Ability.TargetPosition) {
			targetPosition = req.command.Ability.TargetPosition
		}
	}
	if !isCursorDirected {
		targetPosition = raknet.Vector3(target.Plan.Position)
	} else if !isReportedZonePosition(targetPosition) {
		targetPosition = req.command.Ability.TargetPosition
	}
	if !isReportedZonePosition(targetPosition) || !isFiniteZonePosition(targetPosition) {
		r.registry.mutex.Unlock()
		return req.reject("charge position unavailable")
	}
	distance := chargeDistance(startPosition, targetPosition)
	admissionRange := heroAbilityAdmissionRange(creature, projected)
	if distance > admissionRange {
		r.registry.mutex.Unlock()
		return req.reject("charge target out of range")
	}
	stopDistance := projected.Distance
	if projected.Name == "BioRandom2" {
		stopDistance = peerSession.deployedCampaignActorFootprintRadius() * 0.5
		if isTargetAvailable {
			stopDistance = target.Plan.ActorFootprintRadius()
		}
	}
	if projected.Name == "BeastCharge" {
		stopDistance = peerSession.deployedCampaignActorFootprintRadius() * 0.5
		if isTargetAvailable {
			stopDistance = peerSession.deployedCampaignActorFootprintRadius() +
				max(float32(0.5), target.Plan.ActorFootprintRadius()) + 0.2
		}
	}
	destination := chargeDestination(startPosition, targetPosition, stopDistance)
	if (projected.Name == "BeastCharge" || projected.Name == "BioRandom2") && !isTargetAvailable {
		clipped, isReachable, clipErr := navigationClippedMovementDestination(
			peerSession.zone.Navigation(), game.Vec3(startPosition), game.Vec3(destination),
			peerSession.deployedCampaignNavigationRadius(),
		)
		if clipErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("beastChargeDestination: %w", clipErr)
		}
		if !isReachable {
			r.registry.mutex.Unlock()
			return req.reject("charge destination unreachable")
		}
		destination = raknet.Vector3(clipped)
	}
	if projected.Name == "PhantomCharge" {
		// The sliding branch of the client template uses the exact cursor point.
		destination = targetPosition
	}
	chargeSpeed := peerSession.chargeTravelSpeed(r.registry, projected)
	travelDelay := time.Duration(
		float64(chargeDistance(startPosition, destination)) /
			float64(chargeSpeed) *
			float64(time.Second),
	)
	relaxDelay, isPredicted := preparePredictedCharge(&projected, definition.ReleaseDelay, travelDelay)
	impactDelay := projected.HitDelay + max(travelDelay, 50*time.Millisecond)
	finishDelay := impactDelay + projected.ReleaseDelay
	if (projected.Name == "EntanglingRush" || projected.Name == "PhantomCharge") && peerSession.binding.Mode == game.ModeChain {
		projected.StatusDuration, err = projectRecipientModifierDuration(projected.StatusDuration, 1<<5,
			game.GameplayCreature{}, creature.PartAttribute[equipmentDebuffDurationIncrease])
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("chargeDebuffDuration: %w", err)
		}
	}
	cleanupDelay := impactDelay + projected.StatusDuration
	if projected.Name == "BioRandom2" && peerSession.binding.Mode == game.ModeChain {
		projected.TickDuration, err = projectRecipientModifierDuration(projected.TickDuration, 1<<5,
			game.GameplayCreature{}, creature.PartAttribute[equipmentDebuffDurationIncrease])
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("roarDuration: %w", err)
		}
		cleanupDelay = max(cleanupDelay, impactDelay+projected.TickDuration)
	}
	cleanupDelay = max(cleanupDelay, finishDelay)
	manaCost, err := game.ResolveAbilityManaCost(
		projected.ManaCost, creature.DamageProfile.PrimaryAttribute, projected.ManaCoefficient,
		peerSession.isOverdriveActiveAt(abilityStartTime),
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroChargeMana: %w", err)
	}
	if peerSession.deployedManaPoint() < manaCost {
		r.registry.mutex.Unlock()
		return req.reject("power unavailable")
	}
	cooldown := projected.Cooldown
	cooldownEnd := req.packet.SourceTime + uint64(cooldown/time.Millisecond)
	var payment *targetedAreaPayment
	if projected.Name == "PhantomCharge" && peerSession.binding.Mode != game.ModeArena {
		// Chunks 964 and 574 wait 100 ms before payment and movement.
		projected.GlobalCooldown.IsManual = true
		payment = newTargetedAreaPayment(projected, activeAbilityID, zoneability.HeroAbilityCooldown(activeAbilityID),
			manaCost, abilityStartTime, req.packet.SourceTime)
		cooldownEnd = req.packet.SourceTime
	}
	ackPacket, err := abilityraknet.Acknowledge(abilityraknet.AcknowledgeRequest{
		SyncStamp: req.command.Common.Unknown[0], ResponseType: raknet.ActionResponseAccepted,
		ObjectID: activeAbilityID, AbilityIndex: req.command.Ability.Index,
		SourceStartMilliseconds:  req.packet.SourceTime,
		SourceCommitMilliseconds: req.packet.SourceTime + uint64(finishDelay/time.Millisecond),
		SourceEndMilliseconds:    cooldownEnd,
	})
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroChargeAck: %w", err)
	}
	releasePacket, err := abilityraknet.ReleaseResponse(
		req.command.Common.Unknown[0], activeAbilityID, req.command.Ability.Index,
		req.packet.SourceTime, projected.HitDelay, finishDelay,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroChargeRelease: %w", err)
	}
	remainingManaPoint := peerSession.deployedManaPoint() - manaCost
	var cooldownPacket, manaPacket []byte
	if payment == nil {
		cooldownPacket, err = abilityraknet.Cooldown(abilityraknet.CooldownRequest{
			ObjectID: req.command.Common.ObjectID, AbilityID: activeAbilityID,
			Duration: cooldown, StartTime: req.packet.SourceTime,
		})
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroChargeCooldownMarshal: %w", err)
		}
		manaPacket, err = abilityraknet.Mana(req.command.Common.ObjectID, remainingManaPoint)
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroChargeManaMarshal: %w", err)
		}
	}
	animationPacket, err := abilityraknet.Animation(
		req.command.Common.ObjectID, projected.AnimationName, req.packet.SourceTime,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroChargeAnimation: %w", err)
	}
	movementTargetPosition := target.Plan.Position
	if isCursorDirected {
		movementTargetPosition = game.Vec3(targetPosition)
	}
	var movePackets [][]byte
	if projected.Name != "PhantomCharge" {
		movePackets, err = actionraknet.ChargeMove(
			req.command.Common.ObjectID, game.Vec3(startPosition),
			game.Vec3(destination), targetObjectID, movementTargetPosition,
		)
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroChargeMove: %w", err)
		}
	}
	peerSession.chargeMovement = &heroChargeMovement{objectID: req.command.Common.ObjectID, increase: projected.MovementSpeedMultiplier}
	speedPacket, err := peerSession.chargeMovementPacket(r.registry, req.command.Common.ObjectID)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroChargeSpeed: %w", err)
	}
	previousManaPoint := peerSession.deployedManaPoint()
	var cooldownReservation zoneability.CooldownReservation
	if payment == nil {
		var isCooldownReserved bool
		cooldownReservation, isCooldownReserved = peerSession.abilityCooldownSession().Reserve(
			zoneability.HeroAbilityCooldown(activeAbilityID), abilityStartTime, cooldown,
		)
		if !isCooldownReserved {
			r.registry.mutex.Unlock()
			return req.reject("charge cooldown unavailable")
		}
	}
	releaseReservation, isReleaseReserved := peerSession.abilityReleaseSession().Reserve(
		abilityStartTime, finishDelay,
	)
	if !isReleaseReserved {
		peerSession.abilityCooldownSession().Rollback(cooldownReservation)
		r.registry.mutex.Unlock()
		return req.reject("charge release unavailable")
	}
	err = peerSession.stopPlayerMovement(abilityStartTime)
	if err == nil && payment == nil {
		err = peerSession.setDeployedManaPoints(remainingManaPoint)
	}
	if err != nil {
		peerSession.abilityCooldownSession().Rollback(cooldownReservation)
		peerSession.abilityReleaseSession().Rollback(releaseReservation)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroChargeCommit: %w", err)
	}
	petPursuit := zonecompanion.Pursuit{}
	petDamage := game.DamageRange{}
	petPackets := make([][]byte, 0)
	if projected.Name == "BeastCharge" && isTargetAvailable {
		petPursuit, petDamage, petPackets, err = prepareBeastPetCharge(
			&peerSession, target, r.now(),
		)
		if err != nil {
			_ = peerSession.setDeployedManaPoints(previousManaPoint)
			peerSession.abilityCooldownSession().Rollback(cooldownReservation)
			peerSession.abilityReleaseSession().Rollback(releaseReservation)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroChargePet: %w", err)
		}
	}
	petImpactDelay := time.Duration(0)
	if petPursuit.ObjectID != 0 {
		petImpactDelay = 300*time.Millisecond + petPursuit.TravelDuration
		cleanupDelay = max(
			cleanupDelay, petImpactDelay+projected.StatusDuration,
		)
	}
	var chargeEffectPacket []byte
	var chargeEffectPackets [][]byte
	var chargeEffectSlot uint8
	if projected.Name == "PhantomCharge" {
		chargeEffectPacket, chargeEffectPackets, chargeEffectSlot, err =
			preparePhantomChargeEffect(
				r.effectPool, req.command.Common.ObjectID,
				projected.ActivationEffectName,
			)
		if err != nil {
			if payment == nil {
				restoreErr := peerSession.setDeployedManaPoints(previousManaPoint)
				if restoreErr != nil {
					err = errors.Join(err, fmt.Errorf("phantomRestore: %w", restoreErr))
				}
				peerSession.abilityCooldownSession().Rollback(cooldownReservation)
			}
			peerSession.abilityReleaseSession().Rollback(releaseReservation)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroChargePhantomEffect: %w", err)
		}
	}
	run := &heroChargeRun{
		npc: peerSession.zone.NPCs(), companion: peerSession.zone.Companion(),
		modifierPool: r.modifierPool, assetName: projected.Name,
		effectPool: r.effectPool, petPursuit: petPursuit,
		effectPackets:      chargeEffectPackets,
		effectObjectID:     req.command.Common.ObjectID,
		effectSlot:         chargeEffectSlot,
		isEffectAttached:   chargeEffectPacket != nil,
		isAnimationActive:  projected.Name == "PhantomCharge",
		isSpeedActive:      true,
		movement:           peerSession.chargeMovement,
		animationStartTime: abilityStartTime, animationTimestamp: req.packet.SourceTime,
		zone: peerSession.zone, userID: peerSession.binding.UserID,
		generation: peerSession.generation, ownerObjectID: req.command.Common.ObjectID,
		now: r.now, isPetPending: petPursuit.ObjectID != 0,
		petStartedAt: r.now().Add(300 * time.Millisecond),
		registry:     r.registry, timer: r.npc.timer,
	}
	if petPursuit.ObjectID != 0 {
		pet, isPetFound := peerSession.zone.Companion().Snapshot(petPursuit.ObjectID)
		if isPetFound {
			run.petFollowRevision = pet.FollowRevision
			run.petDestination = pet.PursuitPosition
		}
		run.petDeadline = run.petStartedAt.Add(petPursuit.TravelDuration)
		if peerSession.beastChargeRuns == nil {
			peerSession.beastChargeRuns = make(map[*heroChargeRun]struct{})
		}
		peerSession.beastChargeRuns[run] = struct{}{}
	}
	peerSession.heroCharge = run
	if peerSession.chargeRuns == nil {
		peerSession.chargeRuns = make(map[*heroChargeRun]struct{})
	}
	peerSession.chargeRuns[run] = struct{}{}
	if r.registry.chargeRuns == nil {
		r.registry.chargeRuns = make(map[*heroChargeRun]struct{})
	}
	r.registry.chargeRuns[run] = struct{}{}
	generation := peerSession.generation
	creatureIndex := peerSession.deployedCreatureIndex
	binding := peerSession.binding
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()

	schedulePacket := req.packet
	if projected.Name == "BeastCharge" {
		schedulePacket = req.packet.Autonomous()
	}
	schedule := heroChargeSchedule{
		payment: payment,
		runtime: r, packet: schedulePacket, sessionKey: sessionKey,
		generation: generation, sourceObjectID: req.command.Common.ObjectID,
		abilityID:      activeAbilityID,
		targetObjectID: targetObjectID, creatureIndex: creatureIndex,
		previousManaPoint: previousManaPoint, destination: destination,
		startPosition: startPosition, chargeSpeed: chargeSpeed, impactDelay: impactDelay,
		targetPosition: targetPosition,
		petImpactDelay: petImpactDelay, finishDelay: finishDelay, relaxDelay: relaxDelay,
		creature: creature, definition: projected, damage: damage,
		petDamage: petDamage, petPursuit: petPursuit, binding: binding,
		run: run, cooldownReservation: cooldownReservation,
		releaseReservation: releaseReservation, releasePacket: releasePacket,
	}
	producer := make([]raknet.ScheduledPacketProducer, 0, 5)
	if projected.Name == "PhantomCharge" {
		schedule.phantomSweep = newPhantomChargeSweep(startPosition)
		producer = append(producer, raknet.ScheduledPacketProducer{
			Delay: projected.HitDelay, Produce: schedule.beginPhantomSlide,
		})
		step := phantomChargeStep{campaign: &schedule}
		producer = step.appendSteps(producer, startPosition, destination, projected.HitDelay, impactDelay)
	}
	if projected.Name == "BeastCharge" {
		schedule.heroSweep = newBeastChargeSweep(game.Vec3(startPosition))
		if petPursuit.ObjectID != 0 {
			schedule.petSweep = newBeastChargeSweep(petPursuit.Position)
		}
		producer = schedule.appendBeastChargeSteps(producer)
	}
	if isPredicted && relaxDelay > 0 {
		producer = append(producer, raknet.ScheduledPacketProducer{Delay: relaxDelay, Produce: schedule.predictRelax})
	}
	producer = append(producer,
		raknet.ScheduledPacketProducer{Delay: impactDelay, Produce: schedule.impact},
		raknet.ScheduledPacketProducer{Delay: finishDelay, Produce: schedule.release},
	)
	if petPursuit.ObjectID != 0 {
		producer = append(producer, raknet.ScheduledPacketProducer{
			Delay: petImpactDelay, Produce: schedule.petImpact,
		})
	}
	producer = append(producer, raknet.ScheduledPacketProducer{
		Delay: cleanupDelay, Produce: schedule.finish,
	})
	sortScheduledPacketProducersByDelay(producer)
	producers := r.registry.producerGuard.scheduledProducers(sessionKey, producer)
	var cancel raknet.CancelSchedule
	if schedulePacket.ScheduleGroupResult != nil {
		cancel, err = schedulePacket.ScheduleGroupResult(producers, schedule.fail)
	} else if schedulePacket.ScheduleGroup != nil {
		cancel, err = schedulePacket.ScheduleGroup(producers)
	} else {
		err = errors.New("schedule unavailable")
	}
	if err != nil {
		schedule.fail(err)
		return nil, fmt.Errorf("heroChargeSchedule: %w", err)
	}
	run.mutex.Lock()
	run.cancel = cancel
	run.mutex.Unlock()
	if chargeEffectPacket != nil {
		expiry := chargeEffectExpiry{run: run, deadline: r.now().Add(finishDelay), packet: chargeEffectPacket}
		err = req.packet.AfterResponseCommit(expiry.arm)
		if err != nil {
			schedule.fail(err)
			return nil, fmt.Errorf("chargeEffectExpiry: %w", err)
		}
	}
	if projected.Name == "BeastCharge" && r.logger != nil {
		r.logger.Printf("RakNet Wild Charge source=%d target=%d start=%v cursor=%v reported=%v aim=%v destination=%v speed=%.2f travel=%s",
			req.command.Common.ObjectID, targetObjectID, startPosition, req.command.Ability.CursorPosition,
			req.command.Ability.TargetPosition, targetPosition, destination, chargeSpeed, travelDelay)
	}
	packets := [][]byte{ackPacket}
	if payment == nil {
		packets = append(packets, cooldownPacket, manaPacket)
	}
	packets = append(packets, animationPacket, speedPacket, chargeRepulsionPacket(req.command.Common.ObjectID, true))
	packets = append(packets, movePackets...)
	packets = append(packets, petPackets...)
	if projected.Name != "BioRandom2" && projected.Name != "EntanglingRush" &&
		projected.Name != "PhantomCharge" &&
		(projected.ActivationEffectName != "" || projected.MuzzleEffectName != "") {
		assetName := projected.ActivationEffectName
		if assetName == "" {
			assetName = projected.MuzzleEffectName
		}
		effectPacket, marshalErr := raknet.MarshalApplication(raknet.ServerEventMessage{
			Asset: util.HashID(assetName), ObjectID: req.command.Common.ObjectID,
			Position: startPosition,
		})
		if marshalErr != nil {
			schedule.fail(marshalErr)
			return nil, fmt.Errorf("heroChargeEffect: %w", marshalErr)
		}
		packets = append(packets, effectPacket)
	}
	return packets, nil
}

func preparePhantomChargeEffect(
	effectPool *attachedEffectPool, objectID uint32, effectName string,
) ([]byte, [][]byte, uint8, error) {
	if effectPool == nil || objectID == 0 || effectName == "" {
		return nil, nil, 0, errors.New("phantom charge effect unavailable")
	}
	effectSlot, isAllocated := effectPool.Allocate(objectID)
	if !isAllocated {
		return nil, nil, 0, errors.New("phantom charge effect slot unavailable")
	}
	startPacket, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
		Slot: effectSlot + 1, IsForceAttached: true,
		Asset: util.HashID(effectName), ObjectID: objectID,
	})
	if err != nil {
		effectPool.Release(objectID, effectSlot)
		return nil, nil, 0, fmt.Errorf("phantomEffectStart: %w", err)
	}
	removePacket, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
		Slot: effectSlot + 1, IsRemovalRequested: true,
		IsHardStop: true, ObjectID: objectID,
	})
	if err != nil {
		effectPool.Release(objectID, effectSlot)
		return nil, nil, 0, fmt.Errorf("phantomEffectRemove: %w", err)
	}
	return startPacket, [][]byte{removePacket}, effectSlot, nil
}

func heroChargeSpeedPacket(objectID uint32, speed float32) ([]byte, error) {
	return marshalHeroMovementSpeeds(objectID, speed, speed)
}

func marshalHeroMovementSpeeds(objectID uint32, nonCombatSpeed, combatSpeed float32) ([]byte, error) {
	if objectID == 0 || nonCombatSpeed <= 0 || combatSpeed <= 0 ||
		math.IsNaN(float64(nonCombatSpeed)) || math.IsNaN(float64(combatSpeed)) ||
		math.IsInf(float64(nonCombatSpeed), 0) || math.IsInf(float64(combatSpeed), 0) {
		return nil, errors.New("hero movement speeds invalid")
	}
	packet, err := raknet.MarshalApplication(raknet.AttributeDataUpdateMessage{
		ObjectID: objectID, Value: map[uint8]float32{11: nonCombatSpeed, 12: combatSpeed},
	})
	if err != nil {
		return nil, fmt.Errorf("heroMoveSpeedMarshal: %w", err)
	}
	return packet, nil
}

func chargeDestination(
	start raknet.Vector3, target raknet.Vector3, stopDistance float32,
) raknet.Vector3 {
	distance := chargeDistance(start, target)
	if distance <= stopDistance || distance == 0 {
		return start
	}
	ratio := stopDistance / distance
	return raknet.Vector3{
		X: target.X + (start.X-target.X)*ratio,
		Y: target.Y + (start.Y-target.Y)*ratio,
		Z: target.Z + (start.Z-target.Z)*ratio,
	}
}

func chargeThroughDestination(
	start raknet.Vector3, target raknet.Vector3, distanceAfterTarget float32,
) raknet.Vector3 {
	distance := chargeDistance(start, target)
	if distance == 0 || distanceAfterTarget <= 0 {
		return target
	}
	ratio := distanceAfterTarget / distance
	return raknet.Vector3{
		X: target.X + (target.X-start.X)*ratio,
		Y: target.Y + (target.Y-start.Y)*ratio,
		Z: target.Z + (target.Z-start.Z)*ratio,
	}
}

func chargeDistance(left raknet.Vector3, right raknet.Vector3) float32 {
	deltaX := left.X - right.X
	deltaY := left.Y - right.Y
	deltaZ := left.Z - right.Z
	return float32(math.Sqrt(float64(deltaX*deltaX + deltaY*deltaY + deltaZ*deltaZ)))
}

func chargeSegmentDistance(start game.Vec3, end game.Vec3, point game.Vec3) float32 {
	segment := end.Sub(start)
	lengthSquared := segment.X*segment.X + segment.Y*segment.Y + segment.Z*segment.Z
	if lengthSquared == 0 {
		return point.Sub(start).Length()
	}
	toPoint := point.Sub(start)
	ratio := (toPoint.X*segment.X + toPoint.Y*segment.Y + toPoint.Z*segment.Z) /
		lengthSquared
	ratio = min(max(ratio, 0), 1)
	closest := game.Vec3{
		X: start.X + segment.X*ratio,
		Y: start.Y + segment.Y*ratio,
		Z: start.Z + segment.Z*ratio,
	}
	return point.Sub(closest).Length()
}
