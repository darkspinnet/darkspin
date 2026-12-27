package gameplay

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
	companionraknet "github.com/darkspinnet/darkspin/server/zone/companion/raknet103"
	zonecontent "github.com/darkspinnet/darkspin/server/zone/content"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
	geometryraknet "github.com/darkspinnet/darkspin/server/zone/geometry/raknet103"
	zonenavigation "github.com/darkspinnet/darkspin/server/zone/navigation"
)

const fireTempestSpawnDelay = 700 * time.Millisecond
const fireTempestSpawnAnimationDuration = 2 * time.Second
const fireTempestOwnerPoll = 250 * time.Millisecond
const fireTempestEnrageWarmup = 1250 * time.Millisecond
const fireTempestEnrageDuration = 15 * time.Second
const fireTempestEnrageDamageBuff = float32(0.50)
const fireTempestEnrageBodyScale = float32(0.20)
const fireTempestBeamOutDuration = 800 * time.Millisecond
const fireTempestFallbackHitPoint = float32(50)
const fireTempestFallbackFootprint = float32(0.75)

type fireTempestActiveRun struct {
	runtime              campaignAbilityCommandRuntime
	packet               raknet.Packet
	arenaWorld           *arenaAbilityWorld
	arenaGameID          uint32
	sessionKey           string
	generation           uint64
	ownerObjectID        uint32
	petObjectID          uint32
	modifierInstanceID   uint32
	isSummonPaid         bool
	pendingCast          *fireTempestCast
	enrageInstanceID     uint32
	enrageEffect         *channelEffects
	isEnrageBuffApplied  bool
	isSpawned            bool
	cancel               raknet.CancelSchedule
	enrageCancel         raknet.CancelSchedule
	enrageCast           *fireTempestCast
	monitorCancel        raknet.CancelSchedule
	replacementCancel    raknet.CancelSchedule
	attack               *abilityraknet.ProjectileRun
	fireballs            map[uint32]*abilityraknet.ProjectileRun
	attackTargetObjectID uint32
	attackRevision       uint64
	ownerFollow          *zonecompanion.Follow
	nextOwnerFollowAt    time.Time
	isReturningToOwner   bool
	isAttackLaunched     bool
	isAttackResumeNeeded bool
	orientation          raknet.Quaternion
}

func (e *fireTempestActiveRun) isCurrent(
	peerSession gameplayPeerSession, isFound bool,
) bool {
	if e == nil || !isFound || peerSession.generation != e.generation {
		return false
	}
	if peerSession.fireTempestActive == e {
		return true
	}
	return false
}

type fireTempestStep struct {
	run        *fireTempestActiveRun
	cast       *fireTempestCast
	definition sim.AbilityDefinition
	creature   game.GameplayCreature
	binding    game.GameplayBinding
	timestamp  uint64
	position   game.Vec3
	deadline   time.Duration
	kind       uint8
}

type fireTempestCast struct {
	payment       manualAbilityPayment
	creatureIndex uint32
	release       zoneaction.ReleaseReservation
	releasePacket []byte
	cancel        raknet.CancelSchedule
	isResolved    bool
	isReleased    bool
}

const (
	fireTempestStepOwner uint8 = iota + 1
	fireTempestStepSpawn
	fireTempestStepSpawnRelease
	fireTempestStepExpire
	fireTempestStepEnrageStart
	fireTempestStepEnragePulse
	fireTempestStepEnrageExpire
	fireTempestStepMonitor
)

func (e fireTempestStep) produce() ([][]byte, error) {
	switch e.kind {
	case fireTempestStepOwner:
		return e.owner()
	case fireTempestStepSpawn:
		return e.spawn()
	case fireTempestStepSpawnRelease:
		return e.spawnRelease()
	case fireTempestStepExpire:
		return e.expire()
	case fireTempestStepEnrageStart:
		return e.enrageStart()
	case fireTempestStepEnragePulse:
		return e.enragePulse()
	case fireTempestStepEnrageExpire:
		return e.enrageExpire()
	case fireTempestStepMonitor:
		return e.monitor()
	default:
		return nil, errors.New("fire tempest step invalid")
	}
}

// Build 103 RangedElementalPet.Phase prioritizes FollowOwner over Fireball.
// Ability 975 blocks until the pet reaches five units, even during cooldown.
func (e *fireTempestActiveRun) followBeforeAttackLocked(member gameplayPeerSession, now time.Time) (bool, error) {
	companions := member.zone.Companion()
	pet, isFound := companions.RefreshMovement(e.petObjectID, now)
	if !isFound || pet.HitPoint <= 0 || pet.OwnerObjectID != e.ownerObjectID ||
		pet.UserID != member.binding.UserID || pet.PeerGeneration != member.generation {
		return true, nil
	}
	owner := game.Vec3(member.playerPosition)
	if member.playerMotion != nil {
		position, err := member.playerMotion.SamplePosition(now)
		if err != nil {
			return false, fmt.Errorf("elementalOwner: %w", err)
		}
		owner = game.Vec3(position)
	}
	distance := pet.Position.Sub(owner).Length()
	if plan := e.ownerFollow; plan != nil {
		remaining, isCurrent := companions.FollowRemaining(pet.ObjectID, plan.Revision, now)
		if isCurrent && remaining <= 0 {
			packets, err := companionraknet.FollowArrival(*plan)
			if err != nil {
				return false, fmt.Errorf("elementalArrival: %w", err)
			}
			if companions.ReleaseFollow(pet.ObjectID, plan.Revision, plan.Destination) {
				e.runtime.registry.queueChannelPresentationLocked(member.zone, packets)
			}
			e.ownerFollow = nil
			e.isReturningToOwner = distance > 5.001
			return true, nil
		}
		if isCurrent && distance > 5 && owner.Sub(plan.Goal).Length() <= 0.05 {
			return true, nil
		}
		e.ownerFollow = nil
	}
	if distance <= 5 {
		e.isReturningToOwner = false
		return false, nil
	}
	if !e.isReturningToOwner {
		if distance <= 8 || now.Before(e.nextOwnerFollowAt) {
			return false, nil
		}
		e.nextOwnerFollowAt = now.Add(5 * time.Second)
		e.isReturningToOwner = true
	}
	plans, err := companions.FollowActor(pet.UserID, pet.PeerGeneration, e.ownerObjectID, pet.ObjectID,
		owner, 5, zonecompanion.CompatibilityMovementSpeed, now)
	if err != nil {
		return false, fmt.Errorf("elementalFollow: %w", err)
	}
	if len(plans) == 0 {
		return true, nil
	}
	packets, err := companionraknet.Follow(plans)
	if err != nil {
		companions.CancelFollow(pet.ObjectID, plans[0].Revision, now)
		return false, fmt.Errorf("elementalMotion: %w", err)
	}
	e.ownerFollow = &plans[0]
	e.runtime.registry.queueChannelPresentationLocked(member.zone, packets)
	return true, nil
}

func (e fireTempestStep) monitor() ([][]byte, error) {
	if e.run.arenaWorld != nil {
		return e.arenaMonitor()
	}
	e.run.runtime.registry.mutex.Lock()
	peerSession, isFound := e.run.runtime.registry.sessions[e.run.sessionKey]
	if !e.run.isCurrent(peerSession, isFound) || peerSession.zone == nil ||
		peerSession.zone.Companion() == nil {
		e.run.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	e.run.monitorCancel = nil
	pet, isPetFound := peerSession.zone.Companion().Snapshot(e.run.petObjectID)
	if !isPetFound || pet.HitPoint <= 0 {
		e.run.runtime.registry.mutex.Unlock()
		return e.expire()
	}
	ownerPosition := game.Vec3(peerSession.playerPosition)
	if pet.PositionAt(e.run.runtime.now()).Sub(ownerPosition).Length() <= 50 {
		isAttackNeeded := e.run.attack == nil && !e.run.runtime.now().Before(pet.CooldownEnd)
		e.run.runtime.registry.mutex.Unlock()
		err := e.scheduleMonitor()
		if err != nil {
			return nil, fmt.Errorf("fireTempestMonitorContinue: %w", err)
		}
		if isAttackNeeded {
			packets, attackErr := e.run.runtime.damage.startFireTempestPetAttack(
				e.run.packet, e.run.sessionKey, e.run.generation,
				e.timestamp+uint64(e.deadline/time.Millisecond),
			)
			if attackErr != nil {
				return nil, fmt.Errorf("fireTempestResume: %w", attackErr)
			}
			return packets, nil
		}
		return nil, nil
	}
	oldPetObjectID := e.run.petObjectID
	e.run.stopFireballs()
	if e.run.attack != nil {
		e.run.attack.Stop()
		peerSession.zone.Companion().ReleaseAttack(
			oldPetObjectID, e.run.attackTargetObjectID,
		)
		e.run.attack = nil
		e.run.attackTargetObjectID = 0
	}
	newPetObjectID, err := peerSession.reserveCampaignObjectID()
	if err != nil {
		e.run.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("fireTempestReplacementObject: %w", err)
	}
	position, err := fireTempestSpawnPosition(peerSession, e.run.orientation)
	if err != nil {
		e.run.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("fireTempestReplacementPosition: %w", err)
	}
	peerSession.cancelPetPlasmaBurn(oldPetObjectID)
	peerSession.zone.Companion().Remove(oldPetObjectID)
	enrageInstanceID := e.run.enrageInstanceID
	e.run.retireEnrageEffect()
	if e.run.enrageCancel != nil {
		e.run.enrageCancel()
		e.run.enrageCancel = nil
	}
	e.run.enrageCast = nil
	e.run.enrageInstanceID = 0
	e.run.isEnrageBuffApplied = false
	e.run.isSpawned = false
	e.run.petObjectID = newPetObjectID
	e.run.ownerFollow = nil
	e.run.nextOwnerFollowAt = time.Time{}
	e.run.isReturningToOwner = false
	e.run.runtime.registry.sessions[e.run.sessionKey] = peerSession
	e.run.runtime.registry.mutex.Unlock()

	packets := make([][]byte, 0, 3)
	if enrageInstanceID != 0 {
		_ = e.run.runtime.modifierPool.Release(enrageInstanceID)
		packet, marshalErr := effectraknet.ModifierDelete(
			oldPetObjectID, enrageInstanceID,
		)
		if marshalErr != nil {
			return nil, fmt.Errorf("fireTempestReplacementEnrage: %w", marshalErr)
		}
		packets = append(packets, packet)
	}
	deletePacket, err := raknet.MarshalApplication(raknet.ObjectDeleteMessage{
		ObjectID: []uint32{oldPetObjectID},
	})
	if err != nil {
		return nil, fmt.Errorf("fireTempestReplacementDelete: %w", err)
	}
	effectPacket, err := raknet.MarshalApplication(raknet.DropPresentationMessage{
		Asset: util.HashID(e.definition.MuzzleEffectName), Position: raknet.Vector3(position),
	})
	if err != nil {
		return nil, fmt.Errorf("fireTempestReplacementEffect: %w", err)
	}
	packets = append(packets, deletePacket, effectPacket)
	err = e.scheduleReplacement(position)
	if err != nil {
		return nil, fmt.Errorf("fireTempestReplacementSchedule: %w", err)
	}
	return packets, nil
}

func (e fireTempestStep) scheduleMonitor() error {
	producer := raknet.ScheduledPacketProducer{
		Delay: fireTempestOwnerPoll,
		Produce: fireTempestStep{
			run: e.run, definition: e.definition, creature: e.creature,
			binding: e.binding, timestamp: e.timestamp,
			deadline: e.deadline + fireTempestOwnerPoll,
			kind:     fireTempestStepMonitor,
		}.produce,
	}
	producers := e.run.runtime.registry.producerGuard.scheduledProducers(
		e.run.sessionKey, []raknet.ScheduledPacketProducer{producer},
	)
	cancel, err := e.run.packet.ScheduleProducers(producers)
	if err != nil {
		return fmt.Errorf("schedule: %w", err)
	}
	e.run.monitorCancel = cancel
	return nil
}

func (e fireTempestStep) scheduleReplacement(position game.Vec3) error {
	steps := []raknet.ScheduledPacketProducer{
		{Delay: fireTempestSpawnDelay, Produce: fireTempestStep{
			run: e.run, definition: e.definition, creature: e.creature,
			binding: e.binding, timestamp: e.timestamp, position: position,
			deadline: e.deadline + fireTempestSpawnDelay,
			kind:     fireTempestStepSpawn,
		}.produce},
		{Delay: fireTempestSpawnDelay + fireTempestSpawnAnimationDuration,
			Produce: fireTempestStep{
				run: e.run, definition: e.definition, creature: e.creature,
				binding: e.binding, timestamp: e.timestamp, position: position,
				deadline: e.deadline + fireTempestSpawnDelay + fireTempestSpawnAnimationDuration,
				kind:     fireTempestStepSpawnRelease,
			}.produce},
		{Delay: fireTempestSpawnDelay + fireTempestSpawnAnimationDuration,
			Produce: fireTempestStep{
				run: e.run, definition: e.definition, creature: e.creature,
				binding: e.binding, timestamp: e.timestamp,
				deadline: e.deadline + fireTempestSpawnDelay + fireTempestSpawnAnimationDuration,
				kind:     fireTempestStepMonitor,
			}.produce},
	}
	steps = e.run.runtime.registry.producerGuard.scheduledProducers(e.run.sessionKey, steps)
	cancel, err := e.run.packet.ScheduleProducers(steps)
	if err != nil {
		return fmt.Errorf("schedule: %w", err)
	}
	e.run.replacementCancel = cancel
	return nil
}

func (e fireTempestStep) current() (gameplayPeerSession, bool) {
	e.run.runtime.registry.mutex.RLock()
	defer e.run.runtime.registry.mutex.RUnlock()
	peerSession, isFound := e.run.runtime.registry.sessions[e.run.sessionKey]
	return peerSession, e.run.isCurrent(peerSession, isFound)
}

func (e fireTempestStep) owner() ([][]byte, error) {
	registry := e.run.runtime.registry
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	member, isCurrent := e.castOwnerLocked()
	if !isCurrent {
		return nil, nil
	}
	modifierPacket, err := effectraknet.ModifierCreate(effectraknet.ModifierCreateRequest{
		SourceObjectID: e.run.ownerObjectID,
		TargetObjectID: e.run.ownerObjectID,
		ModifierID:     e.definition.RootModifierID,
		InstanceID:     e.run.modifierInstanceID,
		Duration:       e.definition.Duration,
		Timestamp:      e.timestamp + uint64(e.deadline/time.Millisecond),
	})
	if err != nil {
		return e.rejectCastLocked(member, true, fmt.Errorf("fireTempestOwnerModifier: %w", err)), nil
	}
	effectPacket, err := raknet.MarshalApplication(raknet.DropPresentationMessage{
		Asset: util.HashID(e.definition.MuzzleEffectName), Position: raknet.Vector3(e.position),
	})
	if err != nil {
		return e.rejectCastLocked(member, true, fmt.Errorf("fireTempestSummonEffect: %w", err)), nil
	}
	packets, err := e.payLocked(&member, false)
	if err != nil {
		return e.rejectCastLocked(member, true, fmt.Errorf("fireTempestSummonPayment: %w", err)), nil
	}
	e.cast.isResolved = true
	e.run.pendingCast = nil
	e.run.isSummonPaid = true
	registry.sessions[e.run.sessionKey] = member
	return append(packets, modifierPacket, effectPacket), nil
}

func (e fireTempestStep) spawn() ([][]byte, error) {
	if e.run.arenaWorld != nil {
		return e.arenaSpawn()
	}
	e.run.runtime.registry.mutex.Lock()
	peerSession, isFound := e.run.runtime.registry.sessions[e.run.sessionKey]
	if !e.run.isCurrent(peerSession, isFound) || !e.run.isSummonPaid || peerSession.zone == nil ||
		peerSession.zone.Companion() == nil {
		e.run.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	hitPoint := e.run.runtime.program.NonPlayerHitPoint[util.HashID("RangedElementalPet")]
	if hitPoint <= 0 {
		hitPoint = fireTempestFallbackHitPoint
	}
	mirror := peerSession.mirroredCompanionAttributes(e.run.runtime.program, util.HashID(e.definition.SpawnNoun), hitPoint)
	hitPoint = mirror.MaximumHitPoint
	footprint, err := e.run.runtime.program.FootprintRadius(e.definition.SpawnNoun)
	if err != nil || footprint <= 0 {
		footprint = fireTempestFallbackFootprint
	}
	err = peerSession.zone.Companion().Put(zonecompanion.Actor{
		UserID: peerSession.binding.UserID, PeerGeneration: peerSession.generation,
		ObjectID: e.run.petObjectID, OwnerObjectID: e.run.ownerObjectID,
		Noun:     util.HashID(e.definition.SpawnNoun),
		Position: e.position, FootprintRadius: footprint,
		HitPoint: hitPoint, MaximumHitPoint: hitPoint,
		MirroredAttributes: mirror,
		MovementSpeedBuff:  mirror.MovementSpeedBuff,
		IsTargetable:       true, IsCombatant: true, IsAbilityCooldown: true,
	})
	if err != nil {
		e.run.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("fireTempestCompanion: %w", err)
	}
	e.run.isSpawned = true
	e.run.runtime.registry.sessions[e.run.sessionKey] = peerSession
	e.run.runtime.registry.mutex.Unlock()
	return marshalFireTempestSpawn(e.run, e.definition, e.position, mirror)
}

func (e fireTempestStep) spawnRelease() ([][]byte, error) {
	if e.run.arenaWorld != nil {
		return e.arenaSpawnRelease()
	}
	peerSession, isCurrent := e.current()
	if !isCurrent || peerSession.zone == nil || peerSession.zone.Companion() == nil {
		return nil, nil
	}
	pet, isFound := peerSession.zone.Companion().Snapshot(e.run.petObjectID)
	if !isFound || pet.HitPoint <= 0 {
		return nil, nil
	}
	attributePacket, err := raknet.MarshalApplication(raknet.AttributeDataUpdateMessage{
		ObjectID: e.run.petObjectID,
		Value: map[uint8]float32{
			11: pet.NonCombatSpeed(zonecompanion.CompatibilityMovementSpeed),
			12: pet.CombatSpeed(zonecompanion.CompatibilityMovementSpeed),
			48: pet.MovementSpeedBuff,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("fireTempestSpawnReleaseAttribute: %w", err)
	}
	attackPackets, err := e.run.runtime.damage.startFireTempestPetAttack(
		e.run.packet, e.run.sessionKey, e.run.generation,
		e.timestamp+uint64(e.deadline/time.Millisecond),
	)
	if err != nil {
		return nil, fmt.Errorf("fireTempestSpawnReleaseAttack: %w", err)
	}
	return append([][]byte{attributePacket}, attackPackets...), nil
}

func (e fireTempestStep) expire() ([][]byte, error) {
	if e.run.arenaWorld != nil {
		return e.arenaExpire()
	}
	e.run.runtime.registry.mutex.Lock()
	peerSession, isFound := e.run.runtime.registry.sessions[e.run.sessionKey]
	if !e.run.isCurrent(peerSession, isFound) {
		e.run.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	peerSession.fireTempestActive = nil
	packets, err := peerSession.stopFireTempestRun(e.run)
	e.run.runtime.registry.sessions[e.run.sessionKey] = peerSession
	e.run.runtime.registry.mutex.Unlock()
	if err != nil {
		return nil, fmt.Errorf("fireTempestExpire: %w", err)
	}
	return packets, nil
}

func (e fireTempestStep) enrageStart() ([][]byte, error) {
	registry := e.run.runtime.registry
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	member, isCurrent := e.castOwnerLocked()
	if !isCurrent || !e.run.isSummonPaid {
		return nil, nil
	}
	_, isAlive := e.run.livingPet(member)
	if !isAlive {
		return e.rejectCastLocked(member, false, fmt.Errorf("elemental unavailable")), nil
	}
	packets, err := e.payLocked(&member, true)
	if err != nil {
		return e.rejectCastLocked(member, false, fmt.Errorf("fireTempestEnragePayment: %w", err)), nil
	}
	e.cast.isResolved = true
	e.run.pendingCast = nil
	registry.sessions[e.run.sessionKey] = member
	if e.run.enrageInstanceID != 0 {
		return packets, nil
	}
	instanceID, err := e.run.runtime.modifierPool.Allocate()
	if err != nil {
		e.run.runtime.logger.Printf("Fire Tempest enrage allocation failed: %v", err)
		return packets, nil
	}
	presentation, err := e.enrageStartPackets(instanceID)
	if err != nil {
		releaseErr := e.run.runtime.modifierPool.Release(instanceID)
		e.run.runtime.logger.Printf("Fire Tempest enrage presentation failed: %v", errors.Join(err, releaseErr))
		return packets, nil
	}
	e.run.enrageInstanceID = instanceID
	e.run.enrageCast = e.cast
	e.run.enrageCancel = e.cast.cancel
	err = e.attachEnrageEffectLocked(member)
	if err != nil && e.run.runtime.logger != nil {
		e.run.runtime.logger.Printf("Fire Tempest enrage aura failed pet=%d: %v", e.run.petObjectID, err)
	}
	return append(packets, presentation...), nil
}

func (e fireTempestStep) enrageStartPackets(instanceID uint32) ([][]byte, error) {
	modifierPacket, err := effectraknet.ModifierCreate(effectraknet.ModifierCreateRequest{
		SourceObjectID: e.run.ownerObjectID, TargetObjectID: e.run.petObjectID,
		ModifierID: e.definition.SecondaryModifierID,
		InstanceID: instanceID, Duration: fireTempestEnrageDuration,
		Timestamp: e.timestamp + uint64(e.deadline/time.Millisecond),
	})
	if err != nil {
		return nil, fmt.Errorf("fireTempestEnrageModifier: %w", err)
	}
	animationPacket, err := raknet.MarshalApplication(raknet.SetAnimationStateMessage{
		ObjectID: e.run.petObjectID, State: util.HashID("firetempest_pet_enraged"), Scale: 1,
	})
	if err != nil {
		return nil, fmt.Errorf("fireTempestEnrageAnimation: %w", err)
	}
	return [][]byte{modifierPacket, animationPacket}, nil
}

func (e fireTempestStep) castOwnerLocked() (gameplayPeerSession, bool) {
	member, isFound := e.run.runtime.registry.sessions[e.run.sessionKey]
	if e.cast.isResolved || e.run.pendingCast != e.cast || !e.run.isCurrent(member, isFound) ||
		member.deployedObjectID != e.run.ownerObjectID || member.deployedCreatureIndex != e.cast.creatureIndex ||
		member.deployedHitPoint() <= 0 {
		return gameplayPeerSession{}, false
	}
	if e.run.arenaWorld != nil {
		member, _, isCurrent := e.arenaCurrentLocked()
		return member, isCurrent
	}
	return member, member.zone != nil && member.zone.Companion() != nil && !member.isZoneTerminal()
}

func (e fireTempestStep) rejectCastLocked(member gameplayPeerSession, isSummon bool, cause error) [][]byte {
	e.cast.isResolved = true
	e.cast.isReleased = true
	e.run.pendingCast = nil
	member.abilityReleaseSession().Rollback(e.cast.release)
	if isSummon {
		member.fireTempestActive = nil
		if e.run.cancel != nil {
			e.run.cancel()
			e.run.cancel = nil
		}
		releaseErr := e.run.runtime.modifierPool.Release(e.run.modifierInstanceID)
		cause = errors.Join(cause, releaseErr)
	}
	e.run.runtime.registry.sessions[e.run.sessionKey] = member
	e.run.runtime.logger.Printf("Fire Tempest cast failed: %v", cause)
	reset, err := abilityraknet.AnimationReset(e.run.ownerObjectID, e.timestamp+uint64(e.deadline/time.Millisecond))
	if err != nil {
		e.run.runtime.logger.Printf("Fire Tempest cast reset failed: %v", err)
		return [][]byte{e.cast.releasePacket}
	}
	return [][]byte{e.cast.releasePacket, reset}
}

func fireTempestManaCost(definition sim.AbilityDefinition, primaryAttribute float32, isEnrage, isOverdrive bool) (float32, error) {
	baseCost := definition.ManaCost
	if isEnrage {
		// Build 103 chunk 22 halves the full cost then subtracts the Char
		// term. Native payment adds it back only for a nonzero script result.
		statCost := primaryAttribute * definition.ManaCoefficient
		baseCost = (baseCost+statCost)*0.5 - statCost
	}
	amount, err := game.ResolveAbilityManaCost(baseCost, primaryAttribute, definition.ManaCoefficient, isOverdrive)
	if err != nil {
		return 0, fmt.Errorf("resolveFireTempestMana: %w", err)
	}
	return amount, nil
}

func (e fireTempestStep) payLocked(member *gameplayPeerSession, isEnrage bool) ([][]byte, error) {
	now := e.run.runtime.now()
	creature := member.projectPassiveCreature(e.cast.creatureIndex, now)
	payment := e.cast.payment
	amount, err := fireTempestManaCost(e.definition, creature.DamageProfile.PrimaryAttribute,
		isEnrage, member.isOverdriveActiveAt(now))
	if err != nil {
		return nil, fmt.Errorf("fireTempestCost: %w", err)
	}
	payment.manaCost = amount
	packets, err := payment.pay(member, now)
	if err != nil {
		return nil, fmt.Errorf("fireTempestPay: %w", err)
	}
	return packets, nil
}

func (e fireTempestStep) release() ([][]byte, error) {
	registry := e.run.runtime.registry
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	member, isFound := registry.sessions[e.run.sessionKey]
	if e.cast.isReleased || !isFound || member.generation != e.run.generation ||
		member.deployedObjectID != e.run.ownerObjectID || member.deployedCreatureIndex != e.cast.creatureIndex {
		return nil, nil
	}
	e.cast.isReleased = true
	return [][]byte{e.cast.releasePacket}, nil
}

// Each enrage must release its own action lease, even though the pet outlives the summon command.
func (e fireTempestStep) schedule(packet raknet.Packet, steps []raknet.ScheduledPacketProducer) (raknet.CancelSchedule, error) {
	if packet.ScheduleGroupResult == nil {
		cancel, err := packet.ScheduleProducers(steps)
		if err != nil {
			return nil, fmt.Errorf("fireTempestScheduleFallback: %w", err)
		}
		return cancel, nil
	}
	cancel, err := packet.ScheduleGroupResult(steps, e.scheduleFailed)
	if err != nil {
		if cancel != nil {
			cancel()
		}
		return nil, fmt.Errorf("fireTempestScheduleGroup: %w", err)
	}
	return cancel, nil
}

func (e fireTempestStep) scheduleFailed(cause error) {
	registry := e.run.runtime.registry
	registry.mutex.Lock()
	member, isFound := registry.sessions[e.run.sessionKey]
	if !e.run.isCurrent(member, isFound) {
		registry.mutex.Unlock()
		return
	}
	if !e.cast.isResolved {
		packets := e.rejectCastLocked(member, e.kind == fireTempestStepOwner, cause)
		latest := registry.sessions[e.run.sessionKey]
		latest.queuePackets(packets)
		registry.sessions[e.run.sessionKey] = latest
		registry.mutex.Unlock()
		return
	}
	var packets [][]byte
	var err error
	if e.kind == fireTempestStepOwner {
		packets, err = member.stopFireTempestActive()
		registry.sessions[e.run.sessionKey] = member
		registry.mutex.Unlock()
	} else {
		registry.mutex.Unlock()
		packets, err = e.enrageExpire()
	}
	registry.mutex.Lock()
	latest, isFound := registry.sessions[e.run.sessionKey]
	if isFound && latest.generation == e.run.generation && latest.deployedObjectID == e.run.ownerObjectID {
		if !e.cast.isReleased {
			e.cast.isReleased = true
			packets = append(packets, e.cast.releasePacket)
		}
		latest.queuePackets(packets)
		registry.sessions[e.run.sessionKey] = latest
	}
	registry.mutex.Unlock()
	e.run.runtime.logger.Printf("Fire Tempest scheduled cast failed: %v", errors.Join(cause, err))
}

func (e fireTempestStep) enragePulseDefinition() sim.AbilityDefinition {
	// Build 103 FireElementalEnrageModifier owns the damage. The summon
	// ability's descriptors only describe Char's cast.
	definition := e.definition
	definition.Kind = sim.AbilityKindAuraArea
	definition.DescriptorMask, definition.IsDescriptorFound = 0, true
	definition.DamageType, definition.IsDamageTypeFound = 3, true     // Elements
	definition.DamageSource, definition.IsDamageSourceFound = 1, true // Energy
	definition.IsAreaRadiusScaled = false
	return definition
}

func (e fireTempestStep) enragePulse() ([][]byte, error) {
	if e.run.arenaWorld != nil {
		return e.arenaEnragePulse()
	}
	e.run.runtime.registry.mutex.Lock()
	peerSession, isFound := e.run.runtime.registry.sessions[e.run.sessionKey]
	if !e.run.isCurrent(peerSession, isFound) || e.run.enrageCast != e.cast || peerSession.zone == nil ||
		peerSession.zone.Companion() == nil || peerSession.zone.NPCs() == nil ||
		peerSession.zone.Population() == nil {
		e.run.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	pet, isPetFound := peerSession.zone.Companion().Snapshot(e.run.petObjectID)
	if !isPetFound || pet.HitPoint <= 0 {
		e.run.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	enrageInstanceID := e.run.enrageInstanceID
	var attributePacket []byte
	if enrageInstanceID == 0 {
		e.run.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	if !e.run.isEnrageBuffApplied {
		var err error
		attributePacket, err = raknet.MarshalApplication(
			raknet.AttributeDataUpdateMessage{
				ObjectID: e.run.petObjectID,
				Value:    map[uint8]float32{113: fireTempestEnrageBodyScale},
			},
		)
		if err != nil {
			e.run.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("fireTempestEnrageScale: %w", err)
		}
	}
	creature := e.creature
	creature.DamageProfile = fireTempestPetDamageProfile(creature)
	// Build 103 modifier 493 snapshots pulse damage before applying the pet's attack buff.
	damageDefinition := e.enragePulseDefinition()
	plan, err := zoneability.PlanFixedArea(
		peerSession.zone.NPCs(), e.run.petObjectID, pet.Position,
		creature, damageDefinition,
	)
	if err != nil {
		e.run.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("fireTempestEnragePlan: %w", err)
	}
	results, err := zoneability.CommitArea(
		peerSession.zone.Population().Random(), peerSession.zone.NPCs(), plan,
		creature, peerSession.binding.Difficulty, e.run.runtime.program.Critical,
	)
	if err != nil {
		e.run.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("fireTempestEnrageDamage: %w", err)
	}
	transitions := make([]campaignDamageTransition, 0, len(results))
	for index, result := range results {
		transition, transitionErr := peerSession.applyCampaignDamageTransition(result.Damage)
		if transitionErr != nil {
			e.run.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("fireTempestEnrageTransition[%d]: %w", index, transitionErr)
		}
		transitions = append(transitions, transition)
	}
	e.run.runtime.registry.sessions[e.run.sessionKey] = peerSession
	e.run.runtime.registry.mutex.Unlock()
	effect := func(result zoneability.AreaResult) ([]byte, error) {
		packet, marshalErr := raknet.MarshalApplication(raknet.ServerEventMessage{
			Asset:    util.HashID(e.definition.ImpactEffectName),
			ObjectID: result.Snapshot.Plan.ObjectID,
		})
		if marshalErr != nil {
			return nil, fmt.Errorf("fireTempestEnrageImpact: %w", marshalErr)
		}
		return packet, nil
	}
	packets, err := e.run.runtime.damage.publishAreaResults(
		e.run.packet, e.run.sessionKey, e.run.generation, e.run.petObjectID,
		e.timestamp+uint64(e.deadline/time.Millisecond), e.binding,
		results, transitions, effect, true,
	)
	if err != nil {
		return nil, fmt.Errorf("fireTempestEnragePublish: %w", err)
	}
	if len(attributePacket) != 0 {
		e.run.runtime.registry.mutex.Lock()
		latest, isFound := e.run.runtime.registry.sessions[e.run.sessionKey]
		if !e.run.isCurrent(latest, isFound) || e.run.enrageCast != e.cast || latest.zone != peerSession.zone ||
			e.run.petObjectID != pet.ObjectID || e.run.enrageInstanceID != enrageInstanceID {
			e.run.runtime.registry.mutex.Unlock()
			return packets, nil
		}
		if !e.run.isEnrageBuffApplied {
			currentPet, isPetFound := latest.zone.Companion().Snapshot(pet.ObjectID)
			if !isPetFound || currentPet.HitPoint <= 0 {
				e.run.runtime.registry.mutex.Unlock()
				return packets, nil
			}
			err = latest.zone.Companion().ApplyBuffModifier(
				pet.ObjectID, enrageInstanceID, zonecompanion.Buff{DamageBuff: fireTempestEnrageDamageBuff},
			)
			if err != nil {
				currentPet, isPetFound = latest.zone.Companion().Snapshot(pet.ObjectID)
				e.run.runtime.registry.mutex.Unlock()
				if !isPetFound || currentPet.HitPoint <= 0 {
					return packets, nil
				}
				return nil, fmt.Errorf("fireTempestEnrageDamageBuff: %w", err)
			}
			err = latest.zone.Companion().SetBodyScale(pet.ObjectID, fireTempestEnrageBodyScale)
			if err != nil {
				latest.zone.Companion().ClearBuffModifier(
					pet.ObjectID, enrageInstanceID,
				)
				currentPet, isPetFound = latest.zone.Companion().Snapshot(pet.ObjectID)
				e.run.runtime.registry.mutex.Unlock()
				if !isPetFound || currentPet.HitPoint <= 0 {
					return packets, nil
				}
				return nil, fmt.Errorf("fireTempestEnrageScaleCommit: %w", err)
			}
			e.run.isEnrageBuffApplied = true
		}
		e.run.runtime.registry.mutex.Unlock()
		packets = append([][]byte{attributePacket}, packets...)
	}
	return packets, nil
}

func (e fireTempestStep) enrageExpire() ([][]byte, error) {
	if e.run.arenaWorld != nil {
		return e.arenaEnrageExpire()
	}
	e.run.runtime.registry.mutex.Lock()
	peerSession, isFound := e.run.runtime.registry.sessions[e.run.sessionKey]
	if !e.run.isCurrent(peerSession, isFound) || e.run.enrageCast != e.cast || e.run.enrageInstanceID == 0 {
		e.run.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	instanceID := e.run.enrageInstanceID
	e.run.retireEnrageEffect()
	e.run.enrageInstanceID = 0
	e.run.enrageCancel = nil
	e.run.enrageCast = nil
	isEnrageBuffApplied := e.run.isEnrageBuffApplied
	if isEnrageBuffApplied && peerSession.zone != nil &&
		peerSession.zone.Companion() != nil {
		peerSession.zone.Companion().ClearBodyScale(e.run.petObjectID)
		peerSession.zone.Companion().ClearBuffModifier(
			e.run.petObjectID, instanceID,
		)
	}
	e.run.isEnrageBuffApplied = false
	e.run.runtime.registry.sessions[e.run.sessionKey] = peerSession
	e.run.runtime.registry.mutex.Unlock()
	_ = e.run.runtime.modifierPool.Release(instanceID)
	modifierPacket, err := effectraknet.ModifierDelete(e.run.petObjectID, instanceID)
	if err != nil {
		return nil, fmt.Errorf("fireTempestEnrageDelete: %w", err)
	}
	if !isEnrageBuffApplied {
		return [][]byte{modifierPacket}, nil
	}
	attributePacket, err := raknet.MarshalApplication(raknet.AttributeDataUpdateMessage{
		ObjectID: e.run.petObjectID,
		Value:    map[uint8]float32{113: 0},
	})
	if err != nil {
		return nil, fmt.Errorf("fireTempestEnrageScaleReset: %w", err)
	}
	return [][]byte{modifierPacket, attributePacket}, nil
}

func marshalFireTempestSpawn(
	run *fireTempestActiveRun, definition sim.AbilityDefinition, position game.Vec3, mirror zonecompanion.MirroredAttributes,
) ([][]byte, error) {
	packets, err := companionraknet.Create(raknet.ObjectCreateMessage{
		ObjectID: run.petObjectID, Noun: util.HashID(definition.SpawnNoun),
		PositionX: position.X, PositionY: position.Y, PositionZ: position.Z,
		Scale: 1, Team: 1, OwnerID: run.ownerObjectID, IsCollisionEnabled: true,
	})
	if err != nil {
		return nil, fmt.Errorf("fireTempestCreate: %w", err)
	}
	messages := []raknet.ApplicationMessage{
		raknet.AttributeDataUpdateMessage{
			ObjectID: run.petObjectID,
			Value:    companionraknet.AttributesWithMirror(map[uint8]float32{11: 0, 12: 0, 48: 0}, mirror),
		},
		raknet.CombatantDataDeltaMessage{ObjectID: run.petObjectID, HitPoints: mirror.MaximumHitPoint, IsHitPointChanged: true},
		raknet.SetAnimationStateMessage{
			ObjectID: run.petObjectID, State: util.HashID("cast_firetempest_pet_spawn"), Scale: 1,
		},
		raknet.ServerEventMessage{Asset: util.HashID(definition.HitEffectName), ObjectID: run.petObjectID},
	}
	for index, message := range messages {
		packet, err := raknet.MarshalApplication(message)
		if err != nil {
			return nil, fmt.Errorf("fireTempestSpawnMarshal[%d]: %w", index, err)
		}
		packets = append(packets, packet)
	}
	return packets, nil
}

func fireTempestSpawnPosition(
	peerSession gameplayPeerSession, orientation raknet.Quaternion,
) (game.Vec3, error) {
	facing, err := geometryraknet.Forward(orientation)
	if err != nil {
		return game.Vec3{}, fmt.Errorf("fireTempestFacing: %w", err)
	}
	angle := math.Atan2(float64(facing.Y), float64(facing.X))
	angle += (peerSession.zone.Population().Random().Float64() - 0.5) * math.Pi
	desired := game.Vec3(peerSession.playerPosition).Add(game.Vec3{
		X: float32(math.Cos(angle)) * 5,
		Y: float32(math.Sin(angle)) * 5,
	})
	position, isProjected, err := zonenavigation.DirectMovementDestination(
		peerSession.zone.Navigation(), game.Vec3(peerSession.playerPosition),
		desired, fireTempestFallbackFootprint,
	)
	if err != nil {
		return game.Vec3{}, fmt.Errorf("fireTempestProjection: %w", err)
	}
	if isProjected {
		return position, nil
	}
	return desired, nil
}

func (e *fireTempestActiveRun) stopFireballs() {
	for id, flight := range e.fireballs {
		if flight != e.attack {
			flight.Stop()
		}
		delete(e.fireballs, id)
	}
}

func (e *gameplayPeerSession) stopFireTempestRun(
	run *fireTempestActiveRun,
) ([][]byte, error) {
	if run == nil {
		return nil, nil
	}
	if run.pendingCast != nil {
		cast := run.pendingCast
		run.pendingCast = nil
		if cast.cancel != nil {
			cast.cancel()
		}
		if e.deployedObjectID == run.ownerObjectID && e.deployedCreatureIndex == cast.creatureIndex {
			e.abilityReleaseSession().Rollback(cast.release)
			if run.isSummonPaid && !cast.isReleased {
				cast.isReleased = true
				e.queuePackets([][]byte{cast.releasePacket})
			}
		}
	}
	if !run.isSummonPaid {
		if run.cancel != nil {
			run.cancel()
			run.cancel = nil
		}
		err := run.runtime.modifierPool.Release(run.modifierInstanceID)
		if err != nil {
			return nil, fmt.Errorf("fireTempestUnpaidRelease: %w", err)
		}
		return nil, nil
	}
	if run.arenaWorld != nil {
		return e.stopArenaFireTempestRun(run)
	}
	run.retireEnrageEffect()
	if run.cancel != nil {
		run.cancel()
		run.cancel = nil
	}
	if run.enrageCancel != nil {
		run.enrageCancel()
		run.enrageCancel = nil
	}
	if run.monitorCancel != nil {
		run.monitorCancel()
		run.monitorCancel = nil
	}
	if run.replacementCancel != nil {
		run.replacementCancel()
		run.replacementCancel = nil
	}
	run.stopFireballs()
	if run.attack != nil {
		run.attack.Stop()
		if e.zone != nil && e.zone.Companion() != nil {
			e.zone.Companion().ReleaseAttack(
				run.petObjectID, run.attackTargetObjectID,
			)
		}
		run.attack = nil
		run.attackTargetObjectID = 0
	}
	_ = run.runtime.modifierPool.Release(run.modifierInstanceID)
	if run.enrageInstanceID != 0 {
		_ = run.runtime.modifierPool.Release(run.enrageInstanceID)
	}
	pet, isAlive := run.livingPet(*e)
	if isAlive && e.zone != nil && e.zone.Companion() != nil {
		e.cancelPetPlasmaBurn(run.petObjectID)
		e.zone.Companion().Remove(pet.ObjectID)
	}
	packets := make([][]byte, 0, 4)
	if run.enrageInstanceID != 0 {
		packet, err := effectraknet.ModifierDelete(run.petObjectID, run.enrageInstanceID)
		if err != nil {
			return nil, fmt.Errorf("fireTempestStopEnrage: %w", err)
		}
		packets = append(packets, packet)
		run.enrageInstanceID = 0
	}
	ownerPacket, err := effectraknet.ModifierDelete(
		run.ownerObjectID, run.modifierInstanceID,
	)
	if err != nil {
		return nil, fmt.Errorf("fireTempestStopOwner: %w", err)
	}
	if !isAlive {
		return append(packets, ownerPacket), nil
	}
	beamPacket, err := raknet.MarshalApplication(raknet.SetAnimationStateMessage{
		ObjectID: run.petObjectID, State: util.HashID("firetempest_pet_beamout"), Scale: 1,
	})
	if err != nil {
		return nil, fmt.Errorf("fireTempestStopBeam: %w", err)
	}
	deletePacket, err := raknet.MarshalApplication(raknet.ObjectDeleteMessage{
		ObjectID: []uint32{run.petObjectID},
	})
	if err != nil {
		return nil, fmt.Errorf("fireTempestStopDelete: %w", err)
	}
	packets = append(packets, ownerPacket, beamPacket)
	identity := gameplayProducerIdentityFromSession(run.sessionKey, *e, true)
	producers := run.runtime.registry.producerGuard.scheduledProducersForIdentity(identity,
		[]raknet.ScheduledPacketProducer{{
			Delay:   fireTempestBeamOutDuration,
			Produce: fireTempestStaticProducer{packet: deletePacket}.produce,
		}})
	_, scheduleErr := run.packet.ScheduleProducers(producers)
	if scheduleErr != nil {
		packets = append(packets, deletePacket)
	}
	return packets, nil
}

type fireTempestStaticProducer struct{ packet []byte }

func (e fireTempestStaticProducer) produce() ([][]byte, error) {
	return [][]byte{e.packet}, nil
}

func (e *fireTempestActiveRun) livingPet(member gameplayPeerSession) (zonecompanion.Actor, bool) {
	var companion *zonecompanion.Session
	if e.arenaWorld != nil {
		companion = e.arenaWorld.companion
	} else if member.zone != nil {
		companion = member.zone.Companion()
	}
	if companion == nil {
		return zonecompanion.Actor{}, false
	}
	pet, isFound := companion.Snapshot(e.petObjectID)
	return pet, isFound && pet.HitPoint > 0
}

func (e *gameplayPeerSession) stopFireTempestActive() ([][]byte, error) {
	if e == nil || e.fireTempestActive == nil {
		return nil, nil
	}
	run := e.fireTempestActive
	e.fireTempestActive = nil
	return e.stopFireTempestRun(run)
}

func (r campaignAbilityCommandRuntime) handleFireTempestActive(
	req campaignCharacterAbilityRequest,
	peerSession gameplayPeerSession,
	creature game.GameplayCreature,
	ability zonecontent.HeroAbility,
	sessionKey string,
	abilityStartTime time.Time,
) ([][]byte, error) {
	definition := ability.Definition
	if ability.ID == 0 || definition.Name != "FireTempestActive" ||
		definition.Kind != sim.AbilityKindSummonBuff || definition.SpawnNoun == "" ||
		definition.Duration <= 0 || definition.TickDuration <= 0 || definition.PlacementDistance <= 0 {
		r.registry.mutex.Unlock()
		return req.reject("fire tempest definition unavailable")
	}
	if peerSession.binding.Mode == game.ModeArena {
		world, worldErr := r.registry.arenaAbilityWorldLocked(peerSession.binding.GameID)
		if worldErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("fireArenaWorld: %w", worldErr)
		}
		if world.companion == nil {
			r.registry.mutex.Unlock()
			return req.reject("fire tempest companion unavailable")
		}
	}
	definition, err := zoneability.ProjectTiming(creature, definition)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("fireTempestTiming: %w", err)
	}
	// A cast can arrive between the elemental's death and the next owner poll.
	if run := peerSession.fireTempestActive; run != nil && run.isSpawned {
		if _, isAlive := run.livingPet(peerSession); !isAlive {
			removals, stopErr := peerSession.stopFireTempestActive()
			peerSession.queuePackets(removals)
			r.registry.sessions[sessionKey] = peerSession
			if stopErr != nil {
				r.registry.mutex.Unlock()
				return nil, fmt.Errorf("elementalDeath: %w", stopErr)
			}
		}
	}
	isExisting := peerSession.fireTempestActive != nil
	if isExisting && peerSession.fireTempestActive.pendingCast != nil {
		r.registry.mutex.Unlock()
		return req.reject("fire tempest wind-up in progress")
	}
	animationName := definition.AnimationName
	if isExisting {
		animationName = definition.SecondaryAnimationName
	}
	manaCost, err := fireTempestManaCost(definition, creature.DamageProfile.PrimaryAttribute,
		isExisting, peerSession.isOverdriveActiveAt(abilityStartTime))
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("elementalMana: %w", err)
	}
	if peerSession.deployedManaPoint() < manaCost {
		r.registry.mutex.Unlock()
		return req.reject("power unavailable")
	}
	key := zoneability.HeroAbilityCooldown(ability.ID)
	if !peerSession.abilityCooldownSession().IsReady(key, abilityStartTime) {
		r.registry.mutex.Unlock()
		return req.reject("fire tempest cooldown unavailable")
	}
	releaseReservation, isReleaseReserved := peerSession.abilityReleaseSession().Reserve(
		abilityStartTime, definition.ReleaseDelay,
	)
	if !isReleaseReserved {
		r.registry.mutex.Unlock()
		return req.reject("fire tempest release unavailable")
	}
	ackPacket, err := abilityraknet.Acknowledge(abilityraknet.AcknowledgeRequest{
		SyncStamp: req.command.Common.Unknown[0], ResponseType: raknet.ActionResponseAccepted,
		ObjectID: ability.ID, AbilityIndex: req.command.Ability.Index,
		SourceStartMilliseconds:  req.packet.SourceTime,
		SourceCommitMilliseconds: req.packet.SourceTime + uint64(definition.ReleaseDelay/time.Millisecond),
		SourceEndMilliseconds:    req.packet.SourceTime + uint64(definition.ReleaseDelay/time.Millisecond),
	})
	if err != nil {
		peerSession.abilityReleaseSession().Rollback(releaseReservation)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("fireTempestAck: %w", err)
	}
	animationPacket, err := abilityraknet.Animation(req.command.Common.ObjectID, animationName, req.packet.SourceTime)
	if err != nil {
		peerSession.abilityReleaseSession().Rollback(releaseReservation)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("fireTempestStart: %w", err)
	}
	releasePacket, err := abilityraknet.ReleaseResponse(
		req.command.Common.Unknown[0], ability.ID, req.command.Ability.Index,
		req.packet.SourceTime, definition.HitDelay, definition.ReleaseDelay,
	)
	if err != nil {
		peerSession.abilityReleaseSession().Rollback(releaseReservation)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("fireTempestRelease: %w", err)
	}
	err = peerSession.stopPlayerMovement(abilityStartTime)
	if err != nil {
		peerSession.abilityReleaseSession().Rollback(releaseReservation)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("fireTempestCommit: %w", err)
	}
	cast := &fireTempestCast{
		payment: manualAbilityPayment{abilityID: ability.ID, key: key, duration: definition.Cooldown,
			activation: abilityStartTime, sourceStart: req.packet.SourceTime,
			isManaClamped: true, isGlobalCooldownExempt: definition.GlobalCooldown.IsExempt},
		creatureIndex: peerSession.deployedCreatureIndex, release: releaseReservation, releasePacket: releasePacket,
	}
	packets := [][]byte{ackPacket, animationPacket}
	if isExisting {
		return r.startFireTempestEnrage(
			req, peerSession, creature, definition, sessionKey, cast, packets,
		)
	}
	return r.startFireTempestSummon(
		req, peerSession, creature, definition, sessionKey, cast, packets,
	)
}

func (r campaignAbilityCommandRuntime) startFireTempestSummon(
	req campaignCharacterAbilityRequest, peerSession gameplayPeerSession,
	creature game.GameplayCreature, definition sim.AbilityDefinition,
	sessionKey string, cast *fireTempestCast, packets [][]byte,
) ([][]byte, error) {
	var objectID uint32
	var err error
	if peerSession.binding.Mode == game.ModeArena {
		objectID, err = r.registry.reserveAbilityObjectIDsLocked(&peerSession, 1, 1000)
	} else {
		objectID, err = peerSession.reserveCampaignObjectID()
	}
	if err != nil {
		return r.rollbackFireTempest(
			peerSession, sessionKey, cast.release, "fireTempestObjectID", err,
		)
	}
	instanceID, err := r.modifierPool.Allocate()
	if err != nil {
		return r.rollbackFireTempest(
			peerSession, sessionKey, cast.release, "fireTempestModifier", err,
		)
	}
	position := game.Vec3{}
	if peerSession.binding.Mode == game.ModeArena {
		position, err = r.arenaFireTempestSpawnPosition(peerSession, req.command.Common.Orientation)
	} else {
		position, err = fireTempestSpawnPosition(peerSession, req.command.Common.Orientation)
	}
	if err != nil {
		releaseErr := r.modifierPool.Release(instanceID)
		return r.rollbackFireTempest(
			peerSession, sessionKey, cast.release, "fireTempestPosition", errors.Join(err, releaseErr),
		)
	}
	run := &fireTempestActiveRun{
		runtime: r, packet: req.packet, sessionKey: sessionKey,
		generation: peerSession.generation, ownerObjectID: req.command.Common.ObjectID,
		petObjectID: objectID, modifierInstanceID: instanceID,
		pendingCast: cast, orientation: req.command.Common.Orientation,
	}
	if peerSession.binding.Mode == game.ModeArena {
		run.arenaWorld = r.registry.arenaMatches[peerSession.binding.GameID].abilityWorld
		run.arenaGameID = peerSession.binding.GameID
	}
	peerSession.fireTempestActive = run
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()
	steps := []raknet.ScheduledPacketProducer{
		{Delay: definition.HitDelay, Produce: fireTempestStep{
			run: run, cast: cast, definition: definition, creature: creature,
			binding: peerSession.binding, timestamp: req.packet.SourceTime,
			position: position, deadline: definition.HitDelay,
			kind: fireTempestStepOwner,
		}.produce},
		{Delay: definition.HitDelay + fireTempestSpawnDelay, Produce: fireTempestStep{
			run: run, definition: definition, creature: creature,
			binding: peerSession.binding, timestamp: req.packet.SourceTime,
			position: position, deadline: definition.HitDelay + fireTempestSpawnDelay,
			kind: fireTempestStepSpawn,
		}.produce},
		{Delay: definition.HitDelay + fireTempestSpawnDelay + fireTempestSpawnAnimationDuration,
			Produce: fireTempestStep{
				run: run, definition: definition, creature: creature,
				binding: peerSession.binding, timestamp: req.packet.SourceTime,
				position: position,
				deadline: definition.HitDelay + fireTempestSpawnDelay +
					fireTempestSpawnAnimationDuration,
				kind: fireTempestStepSpawnRelease,
			}.produce},
		{Delay: definition.HitDelay + fireTempestSpawnDelay + fireTempestSpawnAnimationDuration,
			Produce: fireTempestStep{
				run: run, definition: definition, creature: creature,
				binding: peerSession.binding, timestamp: req.packet.SourceTime,
				deadline: definition.HitDelay + fireTempestSpawnDelay + fireTempestSpawnAnimationDuration,
				kind:     fireTempestStepMonitor,
			}.produce},
		{Delay: definition.ReleaseDelay, Produce: fireTempestStep{run: run, cast: cast}.release},
		{Delay: definition.HitDelay + definition.Duration, Produce: fireTempestStep{
			run: run, definition: definition, creature: creature,
			binding: peerSession.binding, timestamp: req.packet.SourceTime,
			position: position, deadline: definition.HitDelay + definition.Duration,
			kind: fireTempestStepExpire,
		}.produce},
	}
	steps = r.registry.producerGuard.scheduledProducers(sessionKey, steps)
	castStep := fireTempestStep{run: run, cast: cast, kind: fireTempestStepOwner,
		timestamp: req.packet.SourceTime, deadline: definition.HitDelay}
	cancel, err := castStep.schedule(req.packet, steps)
	r.registry.mutex.Lock()
	latest, isFound := r.registry.sessions[sessionKey]
	if err != nil {
		if run.isCurrent(latest, isFound) {
			latest.fireTempestActive = nil
			latest.abilityReleaseSession().Rollback(cast.release)
			r.registry.sessions[sessionKey] = latest
			err = errors.Join(err, r.modifierPool.Release(instanceID))
		}
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("fireTempestSchedule: %w", err)
	}
	if !run.isCurrent(latest, isFound) {
		r.registry.mutex.Unlock()
		if cancel != nil {
			cancel()
		}
		return nil, nil
	}
	run.cancel = cancel
	r.registry.mutex.Unlock()
	return packets, nil
}

func (r campaignAbilityCommandRuntime) startFireTempestEnrage(
	req campaignCharacterAbilityRequest, peerSession gameplayPeerSession,
	creature game.GameplayCreature, definition sim.AbilityDefinition,
	sessionKey string, cast *fireTempestCast, packets [][]byte,
) ([][]byte, error) {
	run := peerSession.fireTempestActive
	run.pendingCast = cast
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()
	startDelay := definition.HitDelay
	pulseDelay := startDelay + fireTempestEnrageWarmup
	steps := []raknet.ScheduledPacketProducer{{
		Delay: startDelay, Produce: fireTempestStep{
			run: run, cast: cast, definition: definition, creature: creature,
			binding: peerSession.binding, timestamp: req.packet.SourceTime,
			deadline: startDelay, kind: fireTempestStepEnrageStart,
		}.produce,
	}}
	for delay := pulseDelay; delay < definition.HitDelay+fireTempestEnrageDuration; delay += definition.TickDuration {
		steps = append(steps, raknet.ScheduledPacketProducer{
			Delay: delay, Produce: fireTempestStep{
				run: run, cast: cast, definition: definition, creature: creature,
				binding: peerSession.binding, timestamp: req.packet.SourceTime,
				deadline: delay, kind: fireTempestStepEnragePulse,
			}.produce,
		})
	}
	steps = append(steps,
		raknet.ScheduledPacketProducer{Delay: definition.ReleaseDelay, Produce: fireTempestStep{run: run, cast: cast}.release},
		raknet.ScheduledPacketProducer{
			Delay: definition.HitDelay + fireTempestEnrageDuration,
			Produce: fireTempestStep{
				run: run, cast: cast, definition: definition, creature: creature,
				binding: peerSession.binding, timestamp: req.packet.SourceTime,
				deadline: definition.HitDelay + fireTempestEnrageDuration,
				kind:     fireTempestStepEnrageExpire,
			}.produce,
		},
	)
	steps = r.registry.producerGuard.scheduledProducers(sessionKey, steps)
	castStep := fireTempestStep{run: run, cast: cast, kind: fireTempestStepEnrageStart,
		timestamp: req.packet.SourceTime, deadline: definition.HitDelay}
	cancel, err := castStep.schedule(req.packet, steps)
	if err != nil {
		r.registry.mutex.Lock()
		latest, isFound := r.registry.sessions[sessionKey]
		if run.isCurrent(latest, isFound) && run.pendingCast == cast {
			run.pendingCast = nil
			latest.abilityReleaseSession().Rollback(cast.release)
			r.registry.sessions[sessionKey] = latest
		}
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("fireTempestEnrageSchedule: %w", err)
	}
	r.registry.mutex.Lock()
	latest, isFound := r.registry.sessions[sessionKey]
	if !run.isCurrent(latest, isFound) {
		r.registry.mutex.Unlock()
		if cancel != nil {
			cancel()
		}
		return nil, nil
	}
	cast.cancel = cancel
	if run.enrageCast == cast {
		run.enrageCancel = cancel
	}
	r.registry.mutex.Unlock()
	return packets, nil
}

func (r campaignAbilityCommandRuntime) rollbackFireTempest(
	peerSession gameplayPeerSession, sessionKey string,
	releaseReservation zoneaction.ReleaseReservation,
	step string, cause error,
) ([][]byte, error) {
	peerSession.abilityReleaseSession().Rollback(releaseReservation)
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()
	return nil, fmt.Errorf("%s: %w", step, cause)
}
