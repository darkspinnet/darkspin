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
	"github.com/darkspinnet/darkspin/server/sporenet"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	actionraknet "github.com/darkspinnet/darkspin/server/zone/action/raknet103"
	zonecontent "github.com/darkspinnet/darkspin/server/zone/content"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
	zonehero "github.com/darkspinnet/darkspin/server/zone/hero"
)

var errCampaignAbilityNotSpecial = errors.New("campaign ability is not special")

const tutorialAbilityLessonObjectiveID = uint32(0xac4273f3)

type plasmaWreathSchedule struct {
	admission           *plasmaWreathAdmission
	runtime             campaignAbilityCommandRuntime
	packet              raknet.Packet
	sessionKey          string
	generation          uint64
	sourceObjectID      uint32
	sourceTime          uint64
	creatureIndex       uint32
	previousManaPoint   float32
	creature            game.GameplayCreature
	definition          sim.AbilityDefinition
	binding             game.GameplayBinding
	run                 *abilityraknet.PlasmaWreathRun
	cooldownReservation zoneability.CooldownReservation
	releaseReservation  zoneaction.ReleaseReservation
	releasePacket       []byte
}

func (e plasmaWreathSchedule) isCurrent(
	peerSession gameplayPeerSession, isFound bool,
) bool {
	return isFound && peerSession.generation == e.generation &&
		peerSession.plasmaWreathRun == e.run
}

func (e plasmaWreathSchedule) retire(reason string) [][]byte {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	packets := make([][]byte, 0)
	if isCurrent {
		peerSession.plasmaWreathState.cancel()
		var stopErr error
		packets, stopErr = e.run.Stop()
		if stopErr != nil {
			e.runtime.logger.Printf("Plasma Wreath retire source=%d: %v", e.sourceObjectID, stopErr)
		}
		peerSession.plasmaWreathRun = nil
		attributePacket, attributeErr := e.runtime.registry.plasmaWreathAttributePacket(peerSession, e.runtime.now())
		if attributeErr != nil {
			e.runtime.logger.Printf("Plasma Wreath attributes source=%d: %v", e.sourceObjectID, attributeErr)
		} else {
			packets = append(packets, attributePacket)
		}
		e.runtime.registry.sessions[e.sessionKey] = peerSession
		e.runtime.registry.queuePlasmaWreathRemovalsLocked(&peerSession, e.run, packets)
		e.runtime.registry.sessions[e.sessionKey] = peerSession
		packets = nil
	}
	e.runtime.registry.mutex.Unlock()
	if isCurrent {
		e.runtime.logger.Printf(
			"RakNet campaign Plasma Wreath retired source=%d reason=%s",
			e.sourceObjectID, reason,
		)
	}
	return packets
}

func (e plasmaWreathSchedule) produceExpiry() ([][]byte, error) {
	return e.retire("duration expired"), nil
}

func (e plasmaWreathSchedule) rollback() {
	e.runtime.registry.mutex.Lock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	if isFound && member.generation == e.generation && member.plasmaWreathPending == e.admission {
		member.rollbackPendingPlasmaWreath()
		e.runtime.registry.sessions[e.sessionKey] = member
	}
	e.runtime.registry.mutex.Unlock()
	e.run.Abort()
}

func (e plasmaWreathSchedule) produceRelease() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	e.runtime.registry.mutex.Unlock()
	if !isCurrent {
		return nil, nil
	}
	return [][]byte{e.releasePacket}, nil
}

func (e plasmaWreathSchedule) fireTarget(targetObjectID uint32, timestamp uint64, isReactive bool) ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound) &&
		peerSession.deployedObjectID == e.sourceObjectID
	if !isCurrent {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	if !peerSession.plasmaWreathState.expiresAt.IsZero() &&
		!e.runtime.now().Before(peerSession.plasmaWreathState.expiresAt) {
		e.runtime.registry.mutex.Unlock()
		return e.retire("duration expired"), nil
	}
	if !e.isWreathTargetLocked(peerSession, targetObjectID, isReactive) {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	if peerSession.binding.Mode == game.ModeArena {
		return e.fireArenaWreathLocked(peerSession, targetObjectID, timestamp)
	}
	plan, err := zoneability.PlanProjected(
		peerSession.zone.NPCs(), e.sourceObjectID,
		targetObjectID,
		game.Vec3{
			X: peerSession.playerPosition.X,
			Y: peerSession.playerPosition.Y,
			Z: peerSession.playerPosition.Z,
		},
		e.creature, e.definition, zoneability.PlasmaWreathRadius,
	)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignPlasmaWreathPlan: %w", err)
	}
	if plan.TargetObjectID == 0 {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	snapshot, isFound := peerSession.zone.NPCs().NPC(plan.TargetObjectID)
	if !isFound {
		e.runtime.registry.mutex.Unlock()
		return nil, errors.New("campaignPlasmaWreathTarget: missing")
	}
	err = zoneability.ValidateBasicCommit(
		peerSession.zone.Population().Random(),
		peerSession.zone.NPCs(), plan, e.creature,
		peerSession.binding.Difficulty, e.runtime.program.Critical,
	)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignPlasmaWreathValidate: %w", err)
	}
	// Lua TryToFireLightningOrb requires successful effect removal before
	// TakeDamage. Failed removal cannot damage a target or spend an orb.
	orbPacket, isEmpty, err := e.run.ConsumeOrb()
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignPlasmaWreathOrb: %w", err)
	}
	// Reliable deletion ownership precedes releasing the native attachment slot.
	e.runtime.registry.queuePlasmaWreathRemovalsLocked(&peerSession, e.run, [][]byte{orbPacket})
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	result, err := zoneability.CommitBasic(
		peerSession.zone.Population().Random(), peerSession.zone.NPCs(),
		plan, e.creature, peerSession.binding.Difficulty, e.runtime.program.Critical,
	)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignPlasmaWreathDamage: %w", err)
	}
	transition, err := peerSession.applyCampaignDamageTransition(result.Damage)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignPlasmaWreathTransition: %w", err)
	}
	cleanupPackets := make([][]byte, 0)
	if isEmpty {
		peerSession.plasmaWreathState.cancel()
		cleanupPackets, err = e.run.Stop()
		peerSession.plasmaWreathRun = nil
		e.runtime.registry.queuePlasmaWreathRemovalsLocked(&peerSession, e.run, cleanupPackets)
		cleanupPackets = nil
		if err == nil {
			var attributePacket []byte
			attributePacket, err = e.runtime.registry.plasmaWreathAttributePacket(peerSession, e.runtime.now())
			if err == nil {
				cleanupPackets = append(cleanupPackets, attributePacket)
			}
		}
	}
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	if err != nil {
		return nil, fmt.Errorf("campaignPlasmaWreathCleanup: %w", err)
	}
	resultPackets, err := e.runtime.damage.publishAreaResults(
		e.packet, e.sessionKey, e.generation, e.sourceObjectID,
		timestamp, e.binding,
		[]zoneability.AreaResult{{
			Snapshot: snapshot, Damage: result.Damage,
			IsCritical: result.IsCritical, Definition: plan.Definition,
		}},
		[]campaignDamageTransition{transition}, nil, false,
	)
	if err != nil {
		return nil, fmt.Errorf("campaignPlasmaWreathPublish: %w", err)
	}
	effectPackets, err := abilityraknet.PlasmaWreathHitPackets(
		e.sourceObjectID, plan.TargetObjectID,
	)
	if err != nil {
		return nil, fmt.Errorf("campaignPlasmaWreathEffect: %w", err)
	}
	packets := append([][]byte(nil), resultPackets...)
	packets = append(packets, effectPackets...)
	packets = append(packets, cleanupPackets...)
	return packets, nil
}

type areaSpecialSchedule struct {
	runtime             campaignAbilityCommandRuntime
	packet              raknet.Packet
	sessionKey          string
	generation          uint64
	areaGeneration      uint64
	sourceObjectID      uint32
	targetObjectID      uint32
	targetPosition      game.Vec3
	creatureIndex       uint32
	previousManaPoint   float32
	creature            game.GameplayCreature
	definition          sim.AbilityDefinition
	plan                zoneability.AreaPlan
	binding             game.GameplayBinding
	cooldownReservation zoneability.CooldownReservation
	releaseReservation  zoneaction.ReleaseReservation
	releaseAnimation    []byte
	releaseResponse     []byte
	isArcWeld           bool
	isZetawatt          bool
}

type areaSpecialHitStep struct {
	schedule areaSpecialSchedule
	index    int
}

type areaSpecialEffect struct {
	assetID      uint32
	isObjectOnly bool
}

func (e areaSpecialSchedule) isCurrent(
	peerSession gameplayPeerSession, isFound bool,
) bool {
	return isFound && peerSession.generation == e.generation &&
		peerSession.areaBasicGeneration == e.areaGeneration
}

func (e areaSpecialSchedule) hitProducer(index int) raknet.ScheduledPacketProducer {
	step := areaSpecialHitStep{schedule: e, index: index}
	return raknet.ScheduledPacketProducer{
		Delay: e.plan.Definition.HitDelay +
			time.Duration(index)*zoneability.ArcWeldTimeBetweenChain,
		Produce: step.produce,
	}
}

func (e areaSpecialSchedule) releaseProducer() raknet.ScheduledPacketProducer {
	return raknet.ScheduledPacketProducer{
		Delay:   e.plan.Definition.ReleaseDelay,
		Produce: e.produceRelease,
	}
}

func (e areaSpecialSchedule) produceRelease() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound) &&
		peerSession.deployedObjectID == e.sourceObjectID
	e.runtime.registry.mutex.Unlock()
	if !isCurrent {
		return nil, nil
	}
	return [][]byte{e.releaseAnimation, e.releaseResponse}, nil
}

func (e areaSpecialSchedule) fail(scheduleErr error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	if isCurrent {
		peerSession.queuePackets([][]byte{e.releaseAnimation, e.releaseResponse})
		_ = peerSession.setCampaignCharacterManaPoints(
			e.creatureIndex, e.previousManaPoint,
		)
		peerSession.abilityCooldownSession().Rollback(e.cooldownReservation)
		peerSession.abilityReleaseSession().Rollback(e.releaseReservation)
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	}
	e.runtime.registry.mutex.Unlock()
	if isCurrent {
		e.runtime.registry.queuePeerPresentation(
			gameplayProducerIdentityFromSession(e.sessionKey, peerSession, true),
			[][]byte{e.releaseAnimation},
		)
		e.runtime.logger.Printf(
			"RakNet campaign Shockwave stopped after schedule failure for %s: %v",
			e.sessionKey, scheduleErr,
		)
	}
}

func (e areaSpecialEffect) produce(
	result zoneability.AreaResult,
) ([]byte, error) {
	if e.isObjectOnly {
		packet, err := raknet.MarshalApplication(raknet.ObjectPresentationMessage{
			Asset: e.assetID, ObjectID: result.Damage.ObjectID,
		})
		if err != nil {
			return nil, fmt.Errorf("beamHitEffect: %w", err)
		}
		return packet, nil
	}
	packet, err := effectraknet.Event(effectraknet.EventRequest{
		AssetID: e.assetID, ObjectID: result.Damage.ObjectID,
	})
	if err != nil {
		return nil, fmt.Errorf("shockwaveEffect: %w", err)
	}
	return packet, nil
}

func (e areaSpecialHitStep) produce() ([][]byte, error) {
	schedule := e.schedule
	schedule.runtime.registry.mutex.Lock()
	peerSession, isFound := schedule.runtime.registry.sessions[schedule.sessionKey]
	if !schedule.isCurrent(peerSession, isFound) {
		schedule.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	if peerSession.binding.Mode == game.ModeArena && schedule.definition.Name == "EnergySentinelSupport" {
		schedule.runtime.registry.mutex.Unlock()
		return e.produceArenaShockwave()
	}
	livePlan := zoneability.AreaPlan{}
	var err error
	if schedule.isArcWeld {
		livePlan, err = zoneability.ArcWeldHitPlan(schedule.plan, e.index)
		if err != nil {
			schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("zoneability.ArcWeldHitPlan: %w", err)
		}
		liveTarget, isTargetFound := peerSession.zone.NPCs().NPC(
			livePlan.Target[0].Plan.ObjectID,
		)
		if !isTargetFound || liveTarget.IsDefeated || liveTarget.HitPoint <= 0 {
			schedule.runtime.registry.mutex.Unlock()
			return nil, nil
		}
		livePlan.Target[0] = liveTarget
	} else {
		livePlan, err = zoneability.PlanShockwave(
			peerSession.zone.NPCs(), schedule.sourceObjectID,
			schedule.targetObjectID,
			game.Vec3{
				X: peerSession.playerPosition.X,
				Y: peerSession.playerPosition.Y,
				Z: peerSession.playerPosition.Z,
			},
			schedule.targetPosition, peerSession.deployedCampaignActorFootprintRadius(),
			schedule.creature, schedule.definition,
		)
	}
	if schedule.isZetawatt {
		livePlan, err = zoneability.PlanZetawattBeam(
			peerSession.zone.NPCs(), schedule.sourceObjectID, schedule.targetObjectID,
			game.Vec3{
				X: peerSession.playerPosition.X,
				Y: peerSession.playerPosition.Y,
				Z: peerSession.playerPosition.Z,
			},
			schedule.targetPosition, schedule.creature, schedule.definition,
		)
	}
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignShockwaveLivePlan: %w", err)
	}
	results, err := zoneability.CommitArea(
		peerSession.zone.Population().Random(),
		peerSession.zone.NPCs(), livePlan, schedule.creature,
		peerSession.binding.Difficulty, schedule.runtime.program.Critical,
	)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignShockwaveDamage: %w", err)
	}
	transitions := make([]campaignDamageTransition, 0, len(results))
	for _, result := range results {
		transition, transitionErr := peerSession.applyCampaignDamageTransition(
			result.Damage,
		)
		if transitionErr != nil {
			schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf(
				"campaignShockwaveTransition: %w", transitionErr,
			)
		}
		transitions = append(transitions, transition)
	}
	schedule.runtime.registry.sessions[schedule.sessionKey] = peerSession
	schedule.runtime.registry.mutex.Unlock()
	hitTimestamp := schedule.packet.SourceTime + uint64(
		(schedule.plan.Definition.HitDelay+
			time.Duration(e.index)*zoneability.ArcWeldTimeBetweenChain)/
			time.Millisecond,
	)
	effect := areaSpecialEffect{
		assetID: util.HashID(livePlan.Definition.HitEffectName), isObjectOnly: schedule.isZetawatt,
	}
	packets, err := schedule.runtime.damage.publishAreaResults(
		schedule.packet, schedule.sessionKey, schedule.generation,
		schedule.sourceObjectID, hitTimestamp, schedule.binding,
		results, transitions, effect.produce, !schedule.isZetawatt,
	)
	if err != nil {
		return nil, fmt.Errorf("campaignShockwavePublish: %w", err)
	}
	if !schedule.isArcWeld && !schedule.isZetawatt {
		stunPackets, stunErr := schedule.runtime.damage.publishShockwaveStuns(
			schedule.packet, schedule.sessionKey, schedule.generation,
			schedule.sourceObjectID, hitTimestamp, results, livePlan.Definition.StatusDuration,
		)
		if stunErr != nil {
			return nil, fmt.Errorf("campaignShockwaveStun: %w", stunErr)
		}
		packets = append(packets, stunPackets...)
	}
	if schedule.isArcWeld && len(results) != 0 {
		previousObjectID := schedule.sourceObjectID
		if e.index > 0 {
			previousObjectID = schedule.plan.Target[e.index-1].Plan.ObjectID
		}
		beamPacket, beamErr := effectraknet.Chain(
			zoneability.ArcWeldBeamAsset(e.index), previousObjectID,
			results[0].Damage.ObjectID,
		)
		if beamErr != nil {
			return nil, fmt.Errorf("arcWeldBeamEffect: %w", beamErr)
		}
		packets = append([][]byte{beamPacket}, packets...)
	}
	if schedule.isZetawatt {
		beamPacket, beamErr := schedule.runtime.zetawattBeamPresentation(
			schedule.sourceObjectID, game.Vec3(peerSession.playerPosition), schedule.creature, livePlan,
		)
		if beamErr != nil {
			return nil, fmt.Errorf("zetawattBeamEffect: %w", beamErr)
		}
		packets = append([][]byte{beamPacket}, packets...)
	}
	return packets, nil
}

type wraithActiveSchedule struct {
	runtime             campaignAbilityCommandRuntime
	packet              raknet.Packet
	sessionKey          string
	generation          uint64
	activeGeneration    uint64
	sourceObjectID      uint32
	creatureIndex       uint32
	previousManaPoint   float32
	creature            game.GameplayCreature
	plan                zoneability.AreaPlan
	binding             game.GameplayBinding
	cooldownReservation zoneability.CooldownReservation
	releaseReservation  zoneaction.ReleaseReservation
	releaseResponse     []byte
}

func (e wraithActiveSchedule) isCurrent(
	peerSession gameplayPeerSession, isFound bool,
) bool {
	return isFound && peerSession.generation == e.generation &&
		peerSession.wraithActiveGeneration == e.activeGeneration
}

func (e wraithActiveSchedule) produceHit() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !e.isCurrent(peerSession, isFound) {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	if peerSession.binding.Mode == game.ModeArena {
		return e.produceArenaHitLocked(peerSession)
	}
	livePlan, err := zoneability.PlanArea(
		peerSession.zone.NPCs(), e.sourceObjectID,
		game.Vec3{
			X: peerSession.playerPosition.X,
			Y: peerSession.playerPosition.Y,
			Z: peerSession.playerPosition.Z,
		},
		e.creature, e.plan.Definition,
	)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignWraithLivePlan: %w", err)
	}
	results, err := zoneability.CommitArea(
		peerSession.zone.Population().Random(),
		peerSession.zone.NPCs(), livePlan, e.creature,
		peerSession.binding.Difficulty, e.runtime.program.Critical,
	)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignWraithDamage: %w", err)
	}
	transitions := make([]campaignDamageTransition, 0, len(results))
	for _, result := range results {
		transition, transitionErr :=
			peerSession.applyCampaignDamageTransition(result.Damage)
		if transitionErr != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf(
				"campaignWraithTransition: %w", transitionErr,
			)
		}
		transitions = append(transitions, transition)
	}
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()

	var effect func(zoneability.AreaResult) ([]byte, error)
	if e.plan.Definition.ImpactEffectName != "" {
		effect = areaSpecialEffect{
			assetID: util.HashID(
				e.plan.Definition.ImpactEffectName,
			),
		}.produce
	}
	timestamp := e.packet.SourceTime + uint64(
		e.plan.Definition.HitDelay/time.Millisecond,
	)
	packets, err := e.runtime.damage.publishAreaResults(
		e.packet, e.sessionKey, e.generation, e.sourceObjectID,
		timestamp, e.binding, results, transitions, effect, false,
	)
	if err != nil {
		return nil, fmt.Errorf("campaignWraithPublish: %w", err)
	}
	if e.plan.Definition.StatusKind != sim.AbilityStatusKindFear ||
		e.plan.Definition.StatusDuration <= 0 {
		return packets, nil
	}
	for index, result := range results {
		isFeared := !result.Damage.IsDefeated &&
			!result.Damage.IsShieldStarted &&
			!result.Damage.IsTurtleStarted &&
			!result.Damage.IsDamageImmune
		if !isFeared {
			continue
		}
		fearPackets, fearErr := e.runtime.applyHeroNPCFear(
			e.packet, e.sessionKey, e.generation, result.Damage.ObjectID,
			e.sourceObjectID, e.plan.Definition.StatusDuration, timestamp,
		)
		if fearErr != nil {
			return nil, fmt.Errorf("campaignWraithFear[%d]: %w", index, fearErr)
		}
		packets = append(packets, fearPackets...)
	}
	return packets, nil
}

func (e wraithActiveSchedule) produceRelease() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	e.runtime.registry.mutex.Unlock()
	if !isCurrent {
		return nil, nil
	}
	return [][]byte{e.releaseResponse}, nil
}

func (e wraithActiveSchedule) fail(scheduleErr error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	if isCurrent {
		_ = peerSession.setCampaignCharacterManaPoints(
			e.creatureIndex, e.previousManaPoint,
		)
		peerSession.abilityCooldownSession().Rollback(
			e.cooldownReservation,
		)
		peerSession.abilityReleaseSession().Rollback(
			e.releaseReservation,
		)
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	}
	e.runtime.registry.mutex.Unlock()
	if isCurrent {
		e.runtime.logger.Printf(
			"RakNet campaign Death's Embrace stopped after schedule failure for %s: %v",
			e.sessionKey, scheduleErr,
		)
	}
}

type treeOfLifeSchedule struct {
	startedAt           time.Duration
	runtime             campaignAbilityCommandRuntime
	sessionKey          string
	generation          uint64
	objectID            uint32
	actorObjectID       uint32
	creatureIndex       uint32
	previousManaPoint   float32
	position            raknet.Vector3
	creature            game.GameplayCreature
	definition          sim.AbilityDefinition
	run                 *abilityraknet.AreaHealingRun
	cooldownReservation zoneability.CooldownReservation
	releaseReservation  zoneaction.ReleaseReservation
	releaseResponse     []byte
}

type treeOfLifeStep struct {
	schedule treeOfLifeSchedule
	deadline time.Duration
}

func (e treeOfLifeSchedule) isCurrent(
	peerSession gameplayPeerSession, isFound bool,
) bool {
	return isFound && peerSession.generation == e.generation &&
		peerSession.treeOfLifeRun == e.run &&
		peerSession.treeOfLifeObjectID == e.objectID &&
		(peerSession.binding.Mode != game.ModeArena || peerSession.isArenaCombatActive)
}

func (e treeOfLifeSchedule) producer(
	deadline time.Duration,
) raknet.ScheduledPacketProducer {
	step := treeOfLifeStep{schedule: e, deadline: deadline}
	return raknet.ScheduledPacketProducer{
		Delay: deadline, Produce: step.produce,
	}
}

func (e treeOfLifeSchedule) fail(scheduleErr error) {
	if scheduleErr == nil {
		return
	}
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	if isCurrent {
		e.runtime.registry.retireCampaignTreeOfLifeLocked(&peerSession)
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	}
	e.runtime.registry.mutex.Unlock()
	// Only the matching run may retire the retained tree. A late failure from
	// an older activation cannot clear or remove a replacement activation.
	e.run.Stop()
	if isCurrent {
		e.runtime.logger.Printf(
			"RakNet campaign Tree of Life stopped after schedule failure for %s: %v",
			e.sessionKey, scheduleErr,
		)
	}
}

func (e treeOfLifeSchedule) rollbackAdmission() {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	if isFound && peerSession.generation == e.generation {
		peerSession.abilityCooldownSession().Rollback(
			e.cooldownReservation,
		)
		peerSession.abilityReleaseSession().Rollback(
			e.releaseReservation,
		)
		_ = peerSession.setCampaignCharacterManaPoints(
			e.creatureIndex, e.previousManaPoint,
		)
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	}
	e.runtime.registry.mutex.Unlock()
}

func (e treeOfLifeStep) produce() ([][]byte, error) {
	schedule := e.schedule
	schedule.runtime.registry.mutex.Lock()
	peerSession, isFound :=
		schedule.runtime.registry.sessions[schedule.sessionKey]
	if !schedule.isCurrent(peerSession, isFound) {
		schedule.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	treeSession, err := schedule.runtime.registry.abilityTreeSessionLocked(peerSession)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("healingWorld: %w", err)
	}
	output, err := schedule.run.Advance(context.Background(), e.deadline)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignTreeAdvance: %w", err)
	}
	if output.IsSpawned {
		err = treeSession.Commit(zoneability.TreeOfLifePresentation{
			ObjectID: schedule.objectID, SourceObjectID: schedule.actorObjectID,
			NounName: schedule.definition.SpawnNoun,
			Position: game.Vec3{X: schedule.position.X, Y: schedule.position.Y, Z: schedule.position.Z},
			Radius:   schedule.definition.Radius,
			Team:     abilityActorTeam(peerSession), Phase: zoneability.TreeOfLifeSpawned,
			SpawnedAt: schedule.startedAt + schedule.definition.HitDelay,
			ExpiresAt: schedule.startedAt + schedule.definition.HitDelay + schedule.definition.Duration,
		})
		if err != nil {
			schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignTreePresentation: %w", err)
		}
	}
	if e.deadline >= schedule.definition.ReleaseDelay {
		treeSession.Release(schedule.objectID)
	}
	healing := make([]zoneSquadHealing, 0)
	resourcePackets := make([][]byte, 0)
	statDelta := sporenet.PlayerStatDelta{}
	for _, pulse := range output.Pulse {
		pulseHealing, pulsePackets, healErr := schedule.healPartyLocked(&peerSession, pulse)
		if healErr != nil {
			schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignTreeHeal: %w", healErr)
		}
		for _, healed := range pulseHealing {
			statDelta.PVEHealing += float64(healed.amount)
		}
		healing = append(healing, pulseHealing...)
		resourcePackets = append(resourcePackets, pulsePackets...)
	}
	isFinal := len(output.Cleanup) != 0
	if isFinal {
		treeSession.Retire(schedule.objectID)
		// Queue removal before clearing ownership or performing fallible stats
		// publication. A failed final producer must not strand its tree.
		schedule.runtime.registry.queueCampaignTreeRemovalLocked(&peerSession, output.Cleanup)
		output.Cleanup = nil
		peerSession.treeOfLifeObjectID = 0
		peerSession.treeOfLifeRun = nil
		schedule.run.ClearCancel()
	}
	binding := peerSession.binding
	schedule.runtime.registry.sessions[schedule.sessionKey] = peerSession
	schedule.runtime.registry.queueArenaAbilityResourcesLocked(peerSession, resourcePackets)
	schedule.runtime.registry.mutex.Unlock()

	if binding.Mode != game.ModeArena {
		err = schedule.runtime.stats.Record(context.Background(), binding, statDelta)
		if err != nil {
			return nil, fmt.Errorf("campaignTreeStats: %w", err)
		}
	}
	packets := output.Packet
	if e.deadline == schedule.definition.ReleaseDelay {
		packets = append(packets, schedule.releaseResponse)
	}
	if len(output.Pulse) != 0 {
		projectedHealing := make([]abilityraknet.Healing, 0, len(healing))
		for _, healedCharacter := range healing {
			projectedHealing = append(
				projectedHealing,
				abilityraknet.Healing{
					SourceObjectID:  schedule.actorObjectID,
					ObjectID:        healedCharacter.objectID,
					HitPoint:        healedCharacter.hitPoint,
					Amount:          healedCharacter.amount,
					RequestedAmount: healedCharacter.requestedAmount,
					IsCritical:      healedCharacter.isCritical,
				},
			)
		}
		healPackets, healErr := abilityraknet.MarshalTreeOfLifeHealing(
			schedule.definition, schedule.position,
			projectedHealing, isFinal,
		)
		if healErr != nil {
			return nil, fmt.Errorf("campaignTreeMarshal: %w", healErr)
		}
		packets = append(packets, healPackets...)
	}
	packets = append(packets, resourcePackets...)
	return append(packets, output.Cleanup...), nil
}

type enrageSchedule struct {
	runtime             campaignAbilityCommandRuntime
	packet              raknet.Packet
	sessionKey          string
	generation          uint64
	instanceID          uint32
	creatureIndex       uint32
	previousManaPoint   float32
	definition          sim.AbilityDefinition
	binding             game.GameplayBinding
	run                 *abilityraknet.EnrageRun
	recipient           *enrageRecipient
	previousRun         *abilityraknet.EnrageRun
	previousRecipient   *enrageRecipient
	cooldownReservation zoneability.CooldownReservation
	releaseReservation  zoneaction.ReleaseReservation
	releasePacket       []byte
	isReplacingApplied  bool
}

type enrageTickStep struct {
	schedule enrageSchedule
	index    int
	deadline time.Duration
}

func (e enrageSchedule) isCurrent(
	peerSession gameplayPeerSession, isFound bool,
) bool {
	return isFound && peerSession.generation == e.generation &&
		peerSession.enrageRuns[e.run.TargetObjectID()].run == e.run &&
		(peerSession.binding.Mode != game.ModeArena || peerSession.isArenaCombatActive)
}

func (e enrageSchedule) tickProducer(
	index int, deadline time.Duration,
) raknet.ScheduledPacketProducer {
	step := enrageTickStep{
		schedule: e, index: index, deadline: deadline,
	}
	return raknet.ScheduledPacketProducer{
		Delay: deadline, Produce: step.produce,
	}
}

func (e enrageSchedule) produceRelease() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	e.runtime.registry.mutex.Unlock()
	if !isCurrent {
		return nil, nil
	}
	return [][]byte{e.releasePacket}, nil
}

func (e enrageTickStep) produce() ([][]byte, error) {
	schedule := e.schedule
	schedule.runtime.registry.mutex.Lock()
	peerSession, isFound :=
		schedule.runtime.registry.sessions[schedule.sessionKey]
	if !schedule.isCurrent(peerSession, isFound) {
		schedule.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	packets, healedAmount, err := schedule.run.Apply(
		campaignEnrageAdapter(&peerSession, schedule.recipient, true),
		schedule.definition,
		schedule.packet.SourceTime+uint64(e.deadline/time.Millisecond),
	)
	recipientSession := peerSession
	if schedule.recipient != nil {
		state := sharedEnrageState{source: &peerSession, recipient: schedule.recipient, isRegistryLocked: true}
		member, isRecipientFound := state.open()
		if isRecipientFound {
			recipientSession = member.session
			member.close()
		}
	}
	if err == nil && peerSession.binding.Mode == game.ModeArena && healedAmount > 0 {
		match := schedule.runtime.registry.arenaMatches[peerSession.binding.GameID]
		if match != nil && match.isCombatActive {
			match.result.recordHealing(schedule.binding.UserID, recipientSession.binding.UserID, healedAmount)
		}
		for index := uint32(0); index < uint32(len(recipientSession.binding.Creatures)); index++ {
			if zonehero.ObjectID(recipientSession.binding.Slot, index) != schedule.run.TargetObjectID() {
				continue
			}
			resourcePacket, resourceErr := recipientSession.marshalCampaignCharacterResource(index)
			if resourceErr != nil {
				schedule.runtime.registry.mutex.Unlock()
				return nil, fmt.Errorf("enrageResource: %w", resourceErr)
			}
			packets = append(packets, resourcePacket)
		}
	}
	schedule.runtime.registry.sessions[schedule.sessionKey] = peerSession
	schedule.runtime.registry.queueArenaAbilityResourcesLocked(recipientSession, packets)
	schedule.runtime.registry.mutex.Unlock()
	if err != nil {
		return nil, fmt.Errorf("campaignEnrageTick[%d]: %w", e.index, err)
	}
	if healedAmount <= 0 {
		return packets, nil
	}
	if schedule.binding.Mode == game.ModeArena {
		return packets, nil
	}
	delta := sporenet.PlayerStatDelta{PVEHealing: float64(healedAmount)}
	if recipientSession.binding.UserID == schedule.binding.UserID {
		delta.PVEHealingReceived = float64(healedAmount)
	}
	err = schedule.runtime.stats.Record(
		context.Background(), schedule.binding,
		delta,
	)
	if err != nil {
		return nil, fmt.Errorf("campaignEnrageStats: %w", err)
	}
	if recipientSession.binding.UserID != schedule.binding.UserID {
		err = schedule.runtime.stats.Record(context.Background(), recipientSession.binding,
			sporenet.PlayerStatDelta{PVEHealingReceived: float64(healedAmount)})
		if err != nil {
			return nil, fmt.Errorf("enrageRecipientStats: %w", err)
		}
	}
	return packets, nil
}

func (e enrageSchedule) produceExpiry() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !e.isCurrent(peerSession, isFound) {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	expiryPackets, err := e.run.Expire(
		campaignEnrageAdapter(&peerSession, e.recipient, true),
	)
	if err != nil {
		e.run.ReleaseEffect()
	}
	delete(peerSession.enrageRuns, e.run.TargetObjectID())
	e.run.ClearCancel()
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	releaseErr := e.runtime.modifierPool.Release(e.instanceID)
	if releaseErr != nil {
		e.runtime.logger.Printf("RakNet Enrage expiry instance release failed instance=%d: %v", e.instanceID, releaseErr)
	}
	if err != nil {
		return nil, fmt.Errorf("campaignEnrageExpire: %w", err)
	}
	return expiryPackets, nil
}

func (e enrageSchedule) fail(scheduleErr error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	if isCurrent {
		var expiryPackets [][]byte
		if e.isReplacingApplied {
			e.run.ReleaseEffect()
			peerSession.enrageRuns[e.run.TargetObjectID()] = enrageTargetRun{
				run: e.previousRun, recipient: e.previousRecipient,
			}
		} else {
			var expiryErr error
			expiryPackets, expiryErr = e.run.Expire(
				campaignEnrageAdapter(&peerSession, e.recipient, true),
			)
			if expiryErr != nil {
				e.run.ReleaseEffect()
				e.runtime.logger.Printf("RakNet Enrage failure cleanup failed target=%d: %v", e.run.TargetObjectID(), expiryErr)
			}
			delete(peerSession.enrageRuns, e.run.TargetObjectID())
		}
		manaErr := peerSession.setCampaignCharacterManaPoints(
			e.creatureIndex, e.previousManaPoint,
		)
		if manaErr != nil {
			e.runtime.logger.Printf("RakNet Enrage failure mana restore failed user=%d: %v", peerSession.binding.UserID, manaErr)
		}
		peerSession.abilityCooldownSession().Rollback(
			e.cooldownReservation,
		)
		peerSession.abilityReleaseSession().Rollback(
			e.releaseReservation,
		)
		e.runtime.registry.sessions[e.sessionKey] = peerSession
		if peerSession.binding.Mode == game.ModeArena {
			e.runtime.registry.queueArenaForcePulsePacketsLocked(peerSession.binding.GameID, expiryPackets)
		} else {
			e.runtime.registry.queueChannelReleaseLocked(peerSession.zone, e.sessionKey, e.generation, expiryPackets)
		}
	}
	e.runtime.registry.mutex.Unlock()
	if isCurrent {
		releaseErr := e.runtime.modifierPool.Release(e.instanceID)
		if releaseErr != nil {
			e.runtime.logger.Printf("RakNet Enrage failure instance release failed instance=%d: %v", e.instanceID, releaseErr)
		}
		e.runtime.logger.Printf(
			"RakNet campaign Enrage stopped after schedule failure for %s: %v",
			e.sessionKey, scheduleErr,
		)
	}
}

type targetedAOESchedule struct {
	rank                 int32
	runtime              campaignAbilityCommandRuntime
	packet               raknet.Packet
	sessionKey           string
	generation           uint64
	sourceObjectID       uint32
	effectObjectID       uint32
	creatureIndex        uint32
	previousManaPoint    float32
	previousNextObjectID uint32
	finalDeadline        time.Duration
	creature             game.GameplayCreature
	definition           sim.AbilityDefinition
	binding              game.GameplayBinding
	run                  *abilityraknet.TargetedAOERun
	payment              *targetedAreaPayment
	cooldownReservation  zoneability.CooldownReservation
	releaseReservation   zoneaction.ReleaseReservation
	releaseResponse      []byte
}

type targetedAOEStep struct {
	schedule targetedAOESchedule
	deadline time.Duration
}

func (e targetedAOESchedule) isCurrent(
	peerSession gameplayPeerSession, isFound bool,
) bool {
	return isFound && peerSession.generation == e.generation &&
		peerSession.sphereAttack == e.run &&
		peerSession.sphereObjectID == e.effectObjectID
}

func (e targetedAOESchedule) producer(
	deadline time.Duration,
) raknet.ScheduledPacketProducer {
	step := targetedAOEStep{schedule: e, deadline: deadline}
	return raknet.ScheduledPacketProducer{
		Delay: deadline, Produce: step.produce,
	}
}

func (e targetedAOEStep) produce() ([][]byte, error) {
	schedule := e.schedule
	schedule.runtime.registry.mutex.Lock()
	peerSession, isFound :=
		schedule.runtime.registry.sessions[schedule.sessionKey]
	if !schedule.isCurrent(peerSession, isFound) {
		schedule.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	var paymentPackets [][]byte
	if schedule.payment != nil && !schedule.payment.isPaid && e.deadline == schedule.definition.HitDelay {
		var payErr error
		paymentPackets, payErr = schedule.payment.payAtImpact(schedule.runtime, &peerSession, schedule.sourceObjectID, schedule.creatureIndex)
		if payErr != nil {
			peerSession.sphereAttack = nil
			peerSession.sphereObjectID = 0
			peerSession.abilityReleaseSession().Rollback(schedule.releaseReservation)
			schedule.runtime.registry.sessions[schedule.sessionKey] = peerSession
			schedule.runtime.registry.mutex.Unlock()
			schedule.run.Stop()
			schedule.runtime.logger.Printf("RakNet %s impact payment stopped: %v", schedule.definition.Name, payErr)
			return targetedAreaInterruptedPackets(schedule.sourceObjectID,
				schedule.packet.SourceTime+uint64(e.deadline/time.Millisecond), schedule.releaseResponse)
		}
		schedule.runtime.registry.sessions[schedule.sessionKey] = peerSession
	}
	if peerSession.binding.Mode == game.ModeArena && schedule.definition.Name == fireTempestSupportName {
		packets, err := schedule.produceArenaFireSupportLocked(peerSession, e.deadline)
		return append(paymentPackets, packets...), err
	}
	if peerSession.binding.Mode == game.ModeArena && schedule.definition.Name == supportHealerName {
		packets, err := schedule.produceArenaSupportHealerLocked(peerSession, e.deadline)
		return append(paymentPackets, packets...), err
	}
	if peerSession.zone == nil || peerSession.zone.NPCs() == nil ||
		peerSession.zone.Population() == nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, errors.New("targetedAOEZone: unavailable")
	}
	outputPackets, pulses, err := schedule.run.Advance(
		context.Background(), e.deadline,
	)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignSupportAdvance: %w", err)
	}
	outputPackets = append(paymentPackets, outputPackets...)
	results := make([]zoneability.AreaResult, 0)
	transitions := make([]campaignDamageTransition, 0)
	callbackPackets := make([][]byte, 0)
	healingReductionTarget := make(map[uint32]struct{})
	for _, pulse := range pulses {
		plan, planErr := zoneability.PlanTargetedAOEPulse(
			peerSession.zone.NPCs(), schedule.sourceObjectID,
			game.Vec3{
				X: pulse.Position.X,
				Y: pulse.Position.Y,
				Z: pulse.Position.Z,
			},
			schedule.creature, schedule.definition,
			pulse.DamageMinimum, pulse.DamageMaximum,
			pulse.DamageCoefficient,
		)
		if planErr != nil {
			schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignSupportPlan: %w", planErr)
		}
		if schedule.definition.Name == fireTempestSupportName {
			for _, target := range plan.Target {
				healingReductionTarget[target.Plan.ObjectID] = struct{}{}
			}
		}
		if pulse.IsFirstTargetOnly && len(plan.Target) > 1 {
			plan.Target = plan.Target[:1]
		}
		var pulseResults []zoneability.AreaResult
		var commitErr error
		if schedule.definition.Name == supportHealerName {
			var supportPackets [][]byte
			pulseResults, supportPackets, commitErr = schedule.commitSupportHealerPulseLocked(peerSession, plan,
				schedule.packet.SourceTime+uint64(e.deadline/time.Millisecond))
			callbackPackets = append(callbackPackets, supportPackets...)
		} else {
			pulseResults, commitErr = zoneability.CommitArea(
				peerSession.zone.Population().Random(),
				peerSession.zone.NPCs(), plan, schedule.creature,
				peerSession.binding.Difficulty,
				schedule.runtime.program.Critical,
			)
		}
		if commitErr != nil {
			if schedule.definition.Name != supportHealerName {
				schedule.runtime.registry.mutex.Unlock()
				return nil, fmt.Errorf("campaignSupportDamage: %w", commitErr)
			}
			schedule.runtime.logger.Printf("Strangling Briars partial pulse: %v", commitErr)
		}
		healingPackets, healingErr := schedule.healSupportHealerPartyLocked(&peerSession, pulse)
		callbackPackets = append(callbackPackets, healingPackets...)
		if healingErr != nil {
			schedule.runtime.logger.Printf("Strangling Briars healing callback: %v", healingErr)
		}
		for _, result := range pulseResults {
			transition, transitionErr :=
				peerSession.applyCampaignDamageTransition(result.Damage)
			if transitionErr != nil {
				if schedule.definition.Name != supportHealerName {
					schedule.runtime.registry.mutex.Unlock()
					return nil, fmt.Errorf("campaignSupportTransition: %w", transitionErr)
				}
				schedule.runtime.logger.Printf("Strangling Briars transition: %v", transitionErr)
			}
			results = append(results, result)
			transitions = append(transitions, transition)
		}
	}
	if e.deadline == schedule.finalDeadline {
		peerSession.sphereAttack = nil
		peerSession.sphereObjectID = 0
		schedule.run.ClearCancel()
	}
	schedule.runtime.registry.sessions[schedule.sessionKey] = peerSession
	if schedule.definition.Name == supportHealerName {
		// Transfer committed callback feedback before an expiry or disconnect
		// can queue its deletion. Each recipient retains this ordered batch.
		schedule.queueSupportHealerPacketsLocked(peerSession.zone.NPCs(), callbackPackets)
		callbackPackets = nil
	}
	schedule.runtime.registry.mutex.Unlock()

	resultPackets, err := schedule.runtime.damage.publishAreaResults(
		schedule.packet, schedule.sessionKey, schedule.generation,
		schedule.sourceObjectID,
		schedule.packet.SourceTime+uint64(e.deadline/time.Millisecond),
		schedule.binding, results, transitions, nil, false,
	)
	if err != nil {
		return nil, fmt.Errorf("campaignSupportPublish: %w", err)
	}
	outputPackets = append(outputPackets, resultPackets...)
	outputPackets = append(outputPackets, callbackPackets...)
	for targetObjectID := range healingReductionTarget {
		isDefeated := false
		for _, result := range results {
			if result.Damage.ObjectID == targetObjectID && result.Damage.IsDefeated {
				isDefeated = true
				break
			}
		}
		if isDefeated {
			continue
		}
		modifierPackets, modifierErr :=
			schedule.runtime.damage.applyHeroHealingReduction(
				schedule.packet, schedule.sessionKey, schedule.generation,
				schedule.sourceObjectID,
				schedule.packet.SourceTime+uint64(e.deadline/time.Millisecond),
				schedule.definition, targetObjectID,
			)
		if modifierErr != nil {
			return nil, fmt.Errorf("campaignSupportHealingReduction: %w", modifierErr)
		}
		outputPackets = append(outputPackets, modifierPackets...)
	}
	if e.deadline == schedule.definition.ReleaseDelay {
		if len(schedule.releaseResponse) != 0 {
			outputPackets = append(outputPackets, schedule.releaseResponse)
		}
	}
	return outputPackets, nil
}

func (e targetedAOESchedule) fail(scheduleErr error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	if isCurrent {
		peerSession.sphereAttack = nil
		peerSession.sphereObjectID = 0
		if e.payment != nil && !e.payment.isPaid {
			peerSession.abilityReleaseSession().Rollback(e.releaseReservation)
		}
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	}
	e.runtime.registry.mutex.Unlock()
	if isCurrent {
		e.run.Stop()
		e.runtime.logger.Printf(
			"RakNet campaign support stopped after schedule failure for %s: %v",
			e.sessionKey, scheduleErr,
		)
	}
}

func (e targetedAOESchedule) rollbackAdmission() error {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !isFound || peerSession.generation != e.generation {
		return nil
	}
	if e.payment == nil {
		err := peerSession.setCampaignCharacterManaPoints(e.creatureIndex, e.previousManaPoint)
		if err != nil {
			return fmt.Errorf("campaignSupportRollback: %w", err)
		}
		peerSession.abilityCooldownSession().Rollback(e.cooldownReservation)
	}
	peerSession.abilityReleaseSession().Rollback(e.releaseReservation)
	peerSession.restoreCampaignProjectileID(e.previousNextObjectID)
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	return nil
}

func (r campaignAbilityCommandRuntime) handleSpecial(
	request campaignCharacterAbilityRequest,
) ([][]byte, error) {
	var err error
	packet := request.packet
	command := request.command
	commandSession := request.commandSession
	abilityStartTime := request.startTime
	targetObjectID := request.targetObjectID
	deployedCreature := request.deployedCreature
	specialTwoAbility, isSpecialTwoFound := r.program.HeroAbility(
		deployedCreature.Noun, zonecontent.HeroAbilitySpecialTwo,
	)
	isSupportCreatureFound := command.Ability.Index >= 6 && command.Ability.Index <= 8
	supportCreatureIndex := uint32(0)
	if isSupportCreatureFound {
		supportCreatureIndex = command.Ability.Index - 6
		isSupportCreatureFound = supportCreatureIndex <
			uint32(len(commandSession.binding.Creatures))
	}
	supportCreature := game.GameplayCreature{}
	if isSupportCreatureFound {
		supportCreature = commandSession.binding.Creatures[supportCreatureIndex]
	}
	supportAbility, isSupportAbilityFound := r.program.HeroAbility(
		supportCreature.Noun, zonecontent.HeroAbilitySpecialOne,
	)
	isPlasmaWreathRequest := isSupportCreatureFound && isSupportAbilityFound &&
		supportAbility.AssetName == "LightningRogueSupport"
	isArcWeldRequest := isSupportCreatureFound && isSupportAbilityFound &&
		supportAbility.AssetName == "EnergySentinelActive" &&
		commandSession.binding.Mode != game.ModeArena
	isShockwaveRequest := command.Ability.Index == 2 && isSpecialTwoFound &&
		specialTwoAbility.AssetName == "EnergySentinelSupport"
	isTeleportStrikeRequest := command.Ability.Index == 2 &&
		isSpecialTwoFound && specialTwoAbility.ID != 0 &&
		specialTwoAbility.Definition.Kind == sim.AbilityKindTeleportStrike
	isWraithActiveRequest := command.Ability.Index == 2 && isSpecialTwoFound &&
		specialTwoAbility.AssetName == "DeathsEmbrace"
	isTreeOfLifeRequest := command.Ability.Index == 2 && isSpecialTwoFound &&
		specialTwoAbility.AssetName == "TreeOfLife"
	randomAbility, isRandomAbilityFound := r.program.HeroAbility(
		deployedCreature.Noun, zonecontent.HeroAbilityRandom,
	)
	isEnrageRequest := command.Ability.Index == 3 && isRandomAbilityFound &&
		randomAbility.AssetName == "CastEnrage"
	isZetawattRequest := command.Ability.Index == 3 && isRandomAbilityFound &&
		randomAbility.AssetName == "TechRandom" && commandSession.binding.Mode != game.ModeArena
	specialTwoCooldownKey := zoneability.HeroAbilityCooldown(specialTwoAbility.ID)
	supportCooldownKey := zoneability.HeroAbilityCooldown(supportAbility.ID)
	randomCooldownKey := zoneability.HeroAbilityCooldown(randomAbility.ID)
	isArborealMightRequest := isSupportCreatureFound && isSupportAbilityFound &&
		supportAbility.AssetName == "ArborealMight"
	isSummonBeastRequest := isSupportCreatureFound && isSupportAbilityFound &&
		supportAbility.AssetName == "SummonBeast"
	if isSummonBeastRequest {
		return r.handleSummonBeast(request, supportAbility, supportCreature)
	}
	if isArborealMightRequest {
		return r.handleHeroSelfModifier(
			request, supportAbility, supportCooldownKey,
		)
	}
	if isPlasmaWreathRequest {
		if packet.ScheduleGroupResult == nil && packet.ScheduleGroup == nil {
			return request.reject("Plasma Wreath schedule unavailable")
		}
		sessionKey := packet.Address.String()
		r.registry.mutex.Lock()
		peerSession, isFound := r.registry.sessions[sessionKey]
		isWorldReady := peerSession.zone != nil && peerSession.zone.NPCs() != nil && peerSession.zone.Population() != nil
		if peerSession.binding.Mode == game.ModeArena {
			match := r.registry.arenaMatches[peerSession.binding.GameID]
			isWorldReady = match != nil && match.isCombatActive && match.random != nil && peerSession.isArenaCombatActive
		}
		isFound = isFound && peerSession.generation == commandSession.generation &&
			command.Common.ObjectID == peerSession.deployedObjectID &&
			peerSession.deployedCreatureIndex < uint32(len(peerSession.binding.Creatures)) &&
			isWorldReady &&
			peerSession.plasmaWreathPending == nil &&
			peerSession.abilityCooldownSession().IsReady(
				supportCooldownKey, abilityStartTime,
			) &&
			peerSession.isAbilityReleaseReady(abilityStartTime)
		if !isFound {
			r.registry.mutex.Unlock()
			return request.reject("session, cooldown, release, or Plasma Wreath modifier unavailable")
		}
		creatureIndex := peerSession.deployedCreatureIndex
		// The ability snapshots its initiator before RequestModifier performs
		// Unique replacement. The child's flat defense reads the agent afterward.
		creature := r.registry.projectPassiveCreature(peerSession, creatureIndex, abilityStartTime)
		snapshotSession := peerSession
		snapshotSession.plasmaWreathRun = nil
		defenseCreature := r.registry.projectPassiveCreature(snapshotSession, creatureIndex, abilityStartTime)
		profile := zoneability.PlasmaWreathProfileForRank(command.Ability.Rank)
		definition, projectionErr := zoneability.ProjectTiming(
			creature, profile.Definition,
		)
		if projectionErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignPlasmaWreathTiming: %w", projectionErr)
		}
		manaCost, manaErr := game.ResolveAbilityManaCost(
			definition.ManaCost, creature.DamageProfile.PrimaryAttribute,
			definition.ManaCoefficient,
			peerSession.isOverdriveActiveAt(abilityStartTime),
		)
		if manaErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignPlasmaWreathMana: %w", manaErr)
		}
		if peerSession.deployedManaPoint() < manaCost {
			r.registry.mutex.Unlock()
			return request.reject("power unavailable")
		}
		instanceID, allocateErr := r.modifierPool.Allocate()
		if allocateErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignPlasmaWreathModifier: %w", allocateErr)
		}
		r.registry.commitPlasmaWreathPublicationsLocked()
		r.registry.commitOmniShieldRemovalsLocked()
		r.registry.commitChannelRemovalsLocked()
		run, modifierPackets, runErr := abilityraknet.NewPlasmaWreathRunForRank(
			instanceID, command.Common.ObjectID, r.effectPool, r.modifierPool,
			command.Ability.Rank,
		)
		if runErr != nil {
			releaseErr := r.modifierPool.Release(instanceID)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignPlasmaWreathRun: %w", errors.Join(runErr, releaseErr))
		}
		remainingManaPoint := peerSession.deployedManaPoint() - manaCost
		ackPacket, marshalErr := abilityraknet.Acknowledge(abilityraknet.AcknowledgeRequest{
			SyncStamp: command.Common.Unknown[0], ResponseType: raknet.ActionResponseAccepted,
			ObjectID: util.HashID(definition.Name), AbilityIndex: command.Ability.Index,
			SourceStartMilliseconds:  packet.SourceTime,
			SourceCommitMilliseconds: packet.SourceTime + uint64(definition.ReleaseDelay/time.Millisecond),
			SourceEndMilliseconds:    packet.SourceTime + uint64(definition.Cooldown/time.Millisecond),
		})
		if marshalErr != nil {
			run.Abort()
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignPlasmaWreathAck: %w", marshalErr)
		}
		releasePacket, marshalErr := abilityraknet.ReleaseResponse(
			command.Common.Unknown[0], util.HashID(definition.Name),
			command.Ability.Index, packet.SourceTime,
			definition.HitDelay, definition.ReleaseDelay,
		)
		if marshalErr != nil {
			run.Abort()
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignPlasmaWreathRelease: %w", marshalErr)
		}
		startPackets, marshalErr := abilityraknet.StartSpendPresentation(
			command.Common.ObjectID, util.HashID(definition.Name),
			definition.AnimationName, definition.Cooldown,
			packet.SourceTime, remainingManaPoint,
		)
		if marshalErr != nil {
			run.Abort()
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignPlasmaWreathStart: %w", marshalErr)
		}
		previousManaPoint := peerSession.deployedManaPoint()
		err = peerSession.stopPlayerMovement(abilityStartTime)
		if err == nil {
			err = peerSession.setDeployedManaPoints(remainingManaPoint)
		}
		if err != nil {
			run.Abort()
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignPlasmaWreathCommit: %w", err)
		}
		cooldownReservation, isCooldownReserved :=
			peerSession.abilityCooldownSession().Reserve(
				supportCooldownKey,
				abilityStartTime, definition.Cooldown,
			)
		if !isCooldownReserved {
			manaErr := peerSession.setCampaignCharacterManaPoints(
				creatureIndex, previousManaPoint,
			)
			if manaErr != nil {
				r.logger.Printf("Plasma Wreath cooldown mana rollback source=%d: %v", command.Common.ObjectID, manaErr)
			}
			run.Abort()
			r.registry.mutex.Unlock()
			return request.reject("Plasma Wreath cooldown unavailable")
		}
		releaseReservation, isReleaseReserved :=
			peerSession.abilityReleaseSession().Reserve(
				abilityStartTime, definition.ReleaseDelay,
			)
		if !isReleaseReserved {
			peerSession.abilityCooldownSession().Rollback(cooldownReservation)
			manaErr := peerSession.setCampaignCharacterManaPoints(
				creatureIndex, previousManaPoint,
			)
			if manaErr != nil {
				r.logger.Printf("Plasma Wreath release mana rollback source=%d: %v", command.Common.ObjectID, manaErr)
			}
			run.Abort()
			r.registry.mutex.Unlock()
			return request.reject("Plasma Wreath release unavailable")
		}
		defensePercent := float32(1)
		if command.Ability.Rank >= 1 && command.Ability.Rank <= 8 && command.Ability.Rank%2 == 0 {
			defensePercent = 0.5
		}
		state := plasmaWreathState{
			rank:                  command.Ability.Rank,
			energyDefenseIncrease: defenseCreature.EnergyDefense * defensePercent,
			attackSpeedIncrease:   profile.AttackSpeedIncrease,
		}
		if definition.Duration > 0 {
			state.expiresAt = abilityStartTime.Add(definition.Duration)
		}
		admission := &plasmaWreathAdmission{
			run: run, state: state, creatureIndex: creatureIndex, previousManaPoint: previousManaPoint,
			cooldownReservation: cooldownReservation, releaseReservation: releaseReservation,
		}
		peerSession.plasmaWreathPending = admission
		generation := peerSession.generation
		binding := peerSession.binding
		r.registry.sessions[sessionKey] = peerSession
		r.registry.mutex.Unlock()

		schedule := plasmaWreathSchedule{
			admission: admission,
			runtime:   r, packet: packet, sessionKey: sessionKey,
			generation: generation, sourceObjectID: command.Common.ObjectID,
			sourceTime: packet.SourceTime, creatureIndex: creatureIndex,
			previousManaPoint: previousManaPoint, creature: creature,
			binding: binding, run: run, definition: definition,
			cooldownReservation: cooldownReservation,
			releaseReservation:  releaseReservation,
			releasePacket:       releasePacket,
		}
		admission.state.schedule = &schedule
		producers := []raknet.ScheduledPacketProducer{
			{Delay: definition.ReleaseDelay, Produce: schedule.produceRelease},
		}
		if command.Ability.Rank != 5 && command.Ability.Rank != 6 {
			producers = append(producers, raknet.ScheduledPacketProducer{
				Delay: 0, Produce: schedule.produceTick, AfterCommit: schedule.commitTick,
			})
		}
		if definition.Duration > 0 {
			producers = append(producers, raknet.ScheduledPacketProducer{
				Delay: definition.Duration, Produce: schedule.produceExpiry,
			})
		}
		cancel, scheduleErr := schedule.scheduleProducers(producers)
		if scheduleErr != nil {
			schedule.rollback()
			return nil, fmt.Errorf("campaignPlasmaWreathSchedule: %w", scheduleErr)
		}
		r.registry.mutex.Lock()
		attributeSession, isAttributeSessionFound := r.registry.sessions[sessionKey]
		var attributePacket []byte
		var replacementPackets [][]byte
		if isAttributeSessionFound && attributeSession.generation == generation && attributeSession.plasmaWreathPending == admission {
			admission.state.initialCancel = cancel
			attributeSession, replacementPackets, attributePacket, err = schedule.acceptRecastLocked(attributeSession, cancel)
			if err == nil {
				r.registry.sessions[sessionKey] = attributeSession
			}
		} else {
			cancel()
			err = errors.New("Plasma Wreath admission no longer current")
		}
		r.registry.mutex.Unlock()
		if err != nil {
			schedule.rollback()
			return nil, fmt.Errorf("campaignPlasmaWreathAttributes: %w", err)
		}
		r.logger.Printf(
			"RakNet campaign Plasma Wreath accepted source=%d index=%d orbs=%d",
			command.Common.ObjectID, command.Ability.Index, definition.ShotCount,
		)
		packets := append([][]byte{ackPacket}, startPackets...)
		packets = append(packets, replacementPackets...)
		if len(attributePacket) != 0 {
			packets = append(packets, attributePacket)
		}
		packets = append(packets, modifierPackets...)
		return packets, nil
	}
	if isArcWeldRequest || isShockwaveRequest || isZetawattRequest {
		if packet.ScheduleGroup == nil && packet.ScheduleGroupResult == nil {
			return request.reject("schedule unavailable")
		}
		sessionKey := packet.Address.String()
		r.registry.mutex.Lock()
		peerSession, isFound := r.registry.sessions[sessionKey]
		cooldownKey := specialTwoCooldownKey
		if isArcWeldRequest {
			cooldownKey = supportCooldownKey
		}
		if isZetawattRequest {
			cooldownKey = randomCooldownKey
		}
		isCooldownReady := isFound && peerSession.abilityCooldownSession().IsReady(
			cooldownKey, abilityStartTime,
		)
		isArenaShockwave := isShockwaveRequest && peerSession.binding.Mode == game.ModeArena
		isCampaignWorldReady := peerSession.zone != nil && peerSession.zone.NPCs() != nil && peerSession.zone.Population() != nil
		isFound = isFound && peerSession.generation == commandSession.generation &&
			command.Common.ObjectID == peerSession.deployedObjectID &&
			peerSession.deployedCreatureIndex < uint32(len(peerSession.binding.Creatures)) &&
			(isCampaignWorldReady || isArenaShockwave) &&
			isCooldownReady &&
			peerSession.isAbilityReleaseReady(abilityStartTime)
		if !isFound {
			r.registry.mutex.Unlock()
			return request.reject("session, cooldown, or release unavailable")
		}
		creatureIndex := peerSession.deployedCreatureIndex
		creature := r.registry.projectPassiveCreature(
			peerSession, creatureIndex, abilityStartTime,
		)
		definition := specialTwoAbility.Definition
		if isArcWeldRequest {
			definition = supportAbility.Definition
		}
		if isZetawattRequest {
			definition = randomAbility.Definition
		}
		definition = projectHeroAbilityRank(definition, command.Ability.Rank)
		targetPosition := command.Ability.TargetPosition
		if definition.IsAlwaysUseCursorPosition ||
			!isReportedZonePosition(targetPosition) {
			targetPosition = command.Ability.CursorPosition
		}
		err = peerSession.advancePlayerPosition(abilityStartTime, command.Common.Position)
		if err != nil {
			r.registry.mutex.Unlock()
			return request.reject("position unavailable")
		}
		sourcePosition := game.Vec3{
			X: peerSession.playerPosition.X, Y: peerSession.playerPosition.Y, Z: peerSession.playerPosition.Z,
		}
		storedTargetPosition := game.Vec3{X: targetPosition.X, Y: targetPosition.Y, Z: targetPosition.Z}
		planTargets := r.registry.abilityTargetsLocked(r, peerSession, definition, packet.SourceTime)
		plan, planErr := zoneability.PlanShockwave(
			planTargets, command.Common.ObjectID, targetObjectID,
			sourcePosition, storedTargetPosition, peerSession.deployedCampaignActorFootprintRadius(), creature, definition,
		)
		if isArcWeldRequest {
			plan, planErr = zoneability.PlanArcWeld(
				peerSession.zone.NPCs(), command.Common.ObjectID, targetObjectID,
				sourcePosition, peerSession.deployedCampaignActorFootprintRadius(),
				creature, definition,
			)
		}
		if isZetawattRequest {
			plan, planErr = zoneability.PlanZetawattBeam(
				peerSession.zone.NPCs(), command.Common.ObjectID, targetObjectID,
				sourcePosition, storedTargetPosition, creature, definition,
			)
		}
		if planErr != nil {
			r.registry.mutex.Unlock()
			return request.reject(planErr.Error())
		}
		manaCost, manaErr := game.ResolveAbilityManaCost(
			plan.Definition.ManaCost, creature.DamageProfile.PrimaryAttribute,
			plan.Definition.ManaCoefficient,
			peerSession.isOverdriveActiveAt(abilityStartTime),
		)
		if manaErr != nil {
			r.registry.mutex.Unlock()
			return request.reject("power projection unavailable")
		}
		if peerSession.deployedManaPoint() < manaCost {
			r.registry.mutex.Unlock()
			return request.reject("power unavailable")
		}
		remainingManaPoint := peerSession.deployedManaPoint() - manaCost
		ackPacket, marshalErr := abilityraknet.Acknowledge(abilityraknet.AcknowledgeRequest{
			SyncStamp: command.Common.Unknown[0], ResponseType: raknet.ActionResponseAccepted,
			ObjectID: plan.AbilityID, AbilityIndex: command.Ability.Index,
			SourceStartMilliseconds:  packet.SourceTime,
			SourceCommitMilliseconds: packet.SourceTime + uint64(plan.Definition.ReleaseDelay/time.Millisecond),
			SourceEndMilliseconds:    packet.SourceTime + uint64(plan.Definition.Cooldown/time.Millisecond),
		})
		if marshalErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignShockwaveAck: %w", marshalErr)
		}
		releaseResponsePacket, marshalErr := abilityraknet.ReleaseResponse(
			command.Common.Unknown[0], plan.AbilityID, command.Ability.Index,
			packet.SourceTime, plan.Definition.HitDelay, plan.Definition.ReleaseDelay,
		)
		if marshalErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignShockwaveReleaseResponse: %w", marshalErr)
		}
		// Spend presentation does not start an animation. Each of these
		// abilities needs its authored animation at the server start time;
		// the scheduled reset and release response end its authority.
		startPackets, marshalErr := abilityraknet.SpendPresentation(
			command.Common.ObjectID, plan.AbilityID, plan.Definition.Cooldown,
			packet.SourceTime, remainingManaPoint,
		)
		if marshalErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignShockwaveStart: %w", marshalErr)
		}
		animationPacket, animationErr := abilityraknet.Animation(
			command.Common.ObjectID, plan.Definition.AnimationName, packet.SourceTime,
		)
		if animationErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("areaAnimation: %w", animationErr)
		}
		startPackets = append(startPackets, animationPacket)
		releaseAnimationPacket, marshalErr := abilityraknet.AnimationReset(
			command.Common.ObjectID,
			packet.SourceTime+uint64(plan.Definition.ReleaseDelay/time.Millisecond),
		)
		if marshalErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignShockwaveRelease: %w", marshalErr)
		}
		previousManaPoint := peerSession.deployedManaPoint()
		err = peerSession.stopPlayerMovement(abilityStartTime)
		if err == nil {
			err = peerSession.setDeployedManaPoints(remainingManaPoint)
		}
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignShockwaveCommit: %w", err)
		}
		cooldownReservation, isCooldownReserved :=
			peerSession.abilityCooldownSession().Reserve(
				cooldownKey, abilityStartTime, plan.Definition.Cooldown,
			)
		if !isCooldownReserved {
			_ = peerSession.setCampaignCharacterManaPoints(
				creatureIndex, previousManaPoint,
			)
			r.registry.mutex.Unlock()
			return request.reject("cooldown unavailable")
		}
		releaseReservation, isReleaseReserved :=
			peerSession.abilityReleaseSession().Reserve(
				abilityStartTime, plan.Definition.ReleaseDelay,
			)
		if !isReleaseReserved {
			peerSession.abilityCooldownSession().Rollback(cooldownReservation)
			_ = peerSession.setCampaignCharacterManaPoints(
				creatureIndex, previousManaPoint,
			)
			r.registry.mutex.Unlock()
			return request.reject("release unavailable")
		}
		peerSession.areaBasicGeneration++
		areaGeneration := peerSession.areaBasicGeneration
		generation := peerSession.generation
		binding := peerSession.binding
		r.registry.sessions[sessionKey] = peerSession
		r.registry.mutex.Unlock()

		schedule := areaSpecialSchedule{
			runtime: r, packet: packet, sessionKey: sessionKey,
			generation: generation, areaGeneration: areaGeneration,
			sourceObjectID: command.Common.ObjectID,
			targetObjectID: targetObjectID, targetPosition: storedTargetPosition,
			creatureIndex: creatureIndex, previousManaPoint: previousManaPoint,
			creature: creature, definition: definition, plan: plan,
			binding: binding, cooldownReservation: cooldownReservation,
			releaseReservation: releaseReservation,
			releaseAnimation:   releaseAnimationPacket,
			releaseResponse:    releaseResponsePacket,
			isArcWeld:          isArcWeldRequest, isZetawatt: isZetawattRequest,
		}
		abilityProducers := []raknet.ScheduledPacketProducer{
			schedule.hitProducer(0),
		}
		if isArcWeldRequest {
			for hitIndex := 1; hitIndex < len(plan.Target); hitIndex++ {
				abilityProducers = append(
					abilityProducers, schedule.hitProducer(hitIndex),
				)
			}
		}
		abilityProducers = append(
			abilityProducers, schedule.releaseProducer(),
		)
		producers := r.registry.producerGuard.scheduledProducers(sessionKey, abilityProducers)
		if packet.ScheduleGroupResult != nil {
			_, err = packet.ScheduleGroupResult(producers, schedule.fail)
		} else {
			_, err = packet.ScheduleGroup(producers)
		}
		if err != nil {
			schedule.fail(err)
			return nil, fmt.Errorf("campaignShockwaveSchedule: %w", err)
		}
		r.logger.Printf("RakNet campaign %s accepted source=%d targets=%d cooldown=%s",
			plan.Definition.Name, command.Common.ObjectID, len(plan.Target), plan.Definition.Cooldown)
		return append([][]byte{ackPacket}, startPackets...), nil
	}
	if isWraithActiveRequest {
		if packet.ScheduleGroup == nil && packet.ScheduleGroupResult == nil {
			return request.reject("schedule unavailable")
		}
		sessionKey := packet.Address.String()
		r.registry.mutex.Lock()
		peerSession, isFound := r.registry.sessions[sessionKey]
		isWorldReady := peerSession.zone != nil && peerSession.zone.NPCs() != nil && peerSession.zone.Population() != nil
		if peerSession.binding.Mode == game.ModeArena {
			match := r.registry.arenaMatches[peerSession.binding.GameID]
			isWorldReady = match != nil && match.isCombatActive && match.random != nil && peerSession.isArenaCombatActive
		}
		isFound = isFound && peerSession.generation == commandSession.generation &&
			command.Common.ObjectID == peerSession.deployedObjectID &&
			peerSession.deployedCreatureIndex < uint32(len(peerSession.binding.Creatures)) &&
			isWorldReady
		if !isFound {
			r.registry.mutex.Unlock()
			return request.reject("session unavailable")
		}
		creatureIndex := peerSession.deployedCreatureIndex
		creature := r.registry.projectPassiveCreature(
			peerSession, creatureIndex, abilityStartTime,
		)
		err = peerSession.advancePlayerPosition(abilityStartTime, command.Common.Position)
		if err != nil {
			r.registry.mutex.Unlock()
			return request.reject("position unavailable")
		}
		areaTargets := r.registry.abilityTargetsLocked(r, peerSession, specialTwoAbility.Definition, packet.SourceTime)
		plan, planErr := zoneability.PlanArea(
			areaTargets, command.Common.ObjectID,
			game.Vec3{X: peerSession.playerPosition.X, Y: peerSession.playerPosition.Y, Z: peerSession.playerPosition.Z},
			creature, specialTwoAbility.Definition,
		)
		if planErr != nil {
			r.registry.mutex.Unlock()
			return request.reject(planErr.Error())
		}
		isCooldownReady := peerSession.abilityCooldownSession().IsReady(
			specialTwoCooldownKey, abilityStartTime,
		) &&
			peerSession.isAbilityReleaseReady(abilityStartTime)
		manaCost, manaErr := game.ResolveAbilityManaCost(
			plan.Definition.ManaCost, creature.DamageProfile.PrimaryAttribute,
			plan.Definition.ManaCoefficient,
			peerSession.isOverdriveActiveAt(abilityStartTime),
		)
		if manaErr != nil {
			r.registry.mutex.Unlock()
			return request.reject("power projection unavailable")
		}
		if !isCooldownReady || peerSession.deployedManaPoint() < manaCost {
			r.registry.mutex.Unlock()
			return request.reject("cooldown or power unavailable")
		}
		remainingManaPoint := peerSession.deployedManaPoint() - manaCost
		ackPacket, marshalErr := abilityraknet.Acknowledge(abilityraknet.AcknowledgeRequest{
			SyncStamp: command.Common.Unknown[0], ResponseType: raknet.ActionResponseAccepted,
			ObjectID: plan.AbilityID, AbilityIndex: command.Ability.Index,
			SourceStartMilliseconds:  packet.SourceTime,
			SourceCommitMilliseconds: packet.SourceTime + uint64(plan.Definition.ReleaseDelay/time.Millisecond),
			SourceEndMilliseconds:    packet.SourceTime + uint64(plan.Definition.Cooldown/time.Millisecond),
		})
		if marshalErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignWraithAck: %w", marshalErr)
		}
		releaseResponsePacket, marshalErr := abilityraknet.ReleaseResponse(
			command.Common.Unknown[0], plan.AbilityID, command.Ability.Index,
			packet.SourceTime, plan.Definition.HitDelay, plan.Definition.ReleaseDelay,
		)
		if marshalErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignWraithReleaseResponse: %w", marshalErr)
		}
		startPackets, marshalErr := abilityraknet.StartSpendPresentation(
			command.Common.ObjectID, plan.AbilityID, plan.Definition.AnimationName,
			plan.Definition.Cooldown, packet.SourceTime, remainingManaPoint,
		)
		if marshalErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignWraithStart: %w", marshalErr)
		}
		previousManaPoint := peerSession.deployedManaPoint()
		err = peerSession.stopPlayerMovement(abilityStartTime)
		if err == nil {
			err = peerSession.setDeployedManaPoints(remainingManaPoint)
		}
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignWraithCommit: %w", err)
		}
		cooldownReservation, isCooldownReserved :=
			peerSession.abilityCooldownSession().Reserve(
				specialTwoCooldownKey,
				abilityStartTime, plan.Definition.Cooldown,
			)
		if !isCooldownReserved {
			_ = peerSession.setCampaignCharacterManaPoints(
				creatureIndex, previousManaPoint,
			)
			r.registry.mutex.Unlock()
			return request.reject("cooldown unavailable")
		}
		releaseReservation, isReleaseReserved :=
			peerSession.abilityReleaseSession().Reserve(
				abilityStartTime, plan.Definition.ReleaseDelay,
			)
		if !isReleaseReserved {
			peerSession.abilityCooldownSession().Rollback(cooldownReservation)
			_ = peerSession.setCampaignCharacterManaPoints(
				creatureIndex, previousManaPoint,
			)
			r.registry.mutex.Unlock()
			return request.reject("release unavailable")
		}
		peerSession.wraithActiveGeneration++
		activeGeneration := peerSession.wraithActiveGeneration
		generation := peerSession.generation
		binding := peerSession.binding
		r.registry.sessions[sessionKey] = peerSession
		r.registry.mutex.Unlock()

		schedule := wraithActiveSchedule{
			runtime: r, packet: packet, sessionKey: sessionKey,
			generation: generation, activeGeneration: activeGeneration,
			sourceObjectID: command.Common.ObjectID,
			creatureIndex:  creatureIndex, previousManaPoint: previousManaPoint,
			creature: creature, plan: plan,
			binding: binding, cooldownReservation: cooldownReservation,
			releaseReservation: releaseReservation,
			releaseResponse:    releaseResponsePacket,
		}
		producers := r.registry.producerGuard.scheduledProducers(
			sessionKey,
			[]raknet.ScheduledPacketProducer{
				{
					Delay:   plan.Definition.HitDelay,
					Produce: schedule.produceHit,
				},
				{
					Delay:   plan.Definition.ReleaseDelay,
					Produce: schedule.produceRelease,
				},
			},
		)
		var cancel raknet.CancelSchedule
		if packet.ScheduleGroupResult != nil {
			cancel, err = packet.ScheduleGroupResult(producers, schedule.fail)
		} else {
			cancel, err = packet.ScheduleGroup(producers)
		}
		if err != nil {
			schedule.fail(err)
			return nil, fmt.Errorf("campaignWraithSchedule: %w", err)
		}
		_ = cancel
		r.logger.Printf("RakNet campaign Wraith active accepted source=%d targets=%d cooldown=%s",
			command.Common.ObjectID, len(plan.Target), plan.Definition.Cooldown)
		return append([][]byte{ackPacket}, startPackets...), nil
	}
	if isTreeOfLifeRequest {
		if packet.ScheduleGroup == nil && packet.ScheduleGroupResult == nil {
			return nil, errors.New("campaignTreeSchedule: unavailable")
		}
		sessionKey := packet.Address.String()
		r.registry.mutex.Lock()
		peerSession, isFound := r.registry.sessions[sessionKey]
		isFound = isFound && peerSession.generation == commandSession.generation &&
			command.Common.ObjectID == peerSession.deployedObjectID &&
			peerSession.deployedCreatureIndex < uint32(len(peerSession.binding.Creatures)) &&
			peerSession.treeOfLifeRun == nil
		if !isFound {
			r.registry.mutex.Unlock()
			return request.reject("session unavailable or busy")
		}
		creature := r.registry.projectPassiveCreature(peerSession,
			peerSession.deployedCreatureIndex, abilityStartTime,
		)
		position := command.Ability.TargetPosition
		if !isReportedZonePosition(position) {
			position = command.Ability.CursorPosition
		}
		err = peerSession.advancePlayerPosition(abilityStartTime, command.Common.Position)
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignTreePosition: %w", err)
		}
		rankedDefinition := projectHeroAbilityRank(specialTwoAbility.Definition, command.Ability.Rank)
		definition, definitionErr := zoneability.ProjectTreeOfLife(rankedDefinition)
		if definitionErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignTreeDefinition: %w", definitionErr)
		}
		admissionRange := heroAbilityAdmissionRange(creature, definition)
		isPositionAccepted := isReportedZonePosition(position) &&
			isFiniteZonePosition(position) && isInsideZoneTrigger(
			peerSession.playerPosition, position, admissionRange,
		)
		if !isPositionAccepted {
			r.registry.mutex.Unlock()
			return request.reject("position unavailable")
		}
		if !peerSession.abilityCooldownSession().IsReady(
			specialTwoCooldownKey, abilityStartTime,
		) {
			r.registry.mutex.Unlock()
			return request.reject("Tree of Life cooldown unavailable")
		}
		if !peerSession.isAbilityReleaseReady(abilityStartTime) {
			r.registry.mutex.Unlock()
			return request.reject("action release unavailable")
		}
		manaCost, manaErr := game.ResolveAbilityManaCost(
			definition.ManaCost, creature.DamageProfile.PrimaryAttribute, definition.ManaCoefficient,
			peerSession.isOverdriveActiveAt(abilityStartTime),
		)
		if manaErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignTreeManaProjection: %w", manaErr)
		}
		if peerSession.deployedManaPoint() < manaCost {
			r.registry.mutex.Unlock()
			return request.reject("power unavailable")
		}
		cooldown, cooldownErr := zoneability.ProjectCooldown(creature, definition)
		if cooldownErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignTreeCooldown: %w", cooldownErr)
		}
		definition.Cooldown = cooldown
		objectID, objectIDErr := r.registry.reserveAbilityObjectIDsLocked(&peerSession, 1, 1000)
		if objectIDErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignTreeObjectID: %w", objectIDErr)
		}
		remainingManaPoint := peerSession.deployedManaPoint() - manaCost
		treeRun, immediatePackets, runErr := abilityraknet.NewAreaHealingRun(abilityraknet.AreaHealingInput{
			Ability: definition, ActorObjectID: command.Common.ObjectID, EffectObjectID: objectID,
			Position: toSimPosition(position), ManaPoint: remainingManaPoint,
			Team: abilityActorTeam(peerSession), SourceTime: packet.SourceTime,
		})
		if runErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignTreeRun: %w", runErr)
		}
		ackPacket, marshalErr := abilityraknet.Acknowledge(abilityraknet.AcknowledgeRequest{
			SyncStamp: command.Common.Unknown[0], ResponseType: raknet.ActionResponseAccepted,
			ObjectID: util.HashID(definition.Name), AbilityIndex: command.Ability.Index,
			SourceStartMilliseconds:  packet.SourceTime,
			SourceCommitMilliseconds: packet.SourceTime + uint64(definition.ReleaseDelay/time.Millisecond),
			SourceEndMilliseconds:    packet.SourceTime + uint64(definition.Cooldown/time.Millisecond),
		})
		if marshalErr != nil {
			treeRun.Stop()
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignTreeAck: %w", marshalErr)
		}
		releaseResponsePacket, marshalErr := abilityraknet.ReleaseResponse(
			command.Common.Unknown[0], util.HashID(definition.Name),
			command.Ability.Index, packet.SourceTime,
			definition.HitDelay, definition.ReleaseDelay,
		)
		if marshalErr != nil {
			treeRun.Stop()
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignTreeReleaseResponse: %w", marshalErr)
		}
		previousManaPoint := peerSession.deployedManaPoint()
		cooldownReservation, isCooldownReserved :=
			peerSession.abilityCooldownSession().Reserve(
				specialTwoCooldownKey,
				abilityStartTime,
				cooldown,
			)
		if !isCooldownReserved {
			treeRun.Stop()
			r.registry.mutex.Unlock()
			return request.reject("cooldown unavailable")
		}
		releaseReservation, isReleaseReserved :=
			peerSession.abilityReleaseSession().Reserve(
				abilityStartTime, definition.ReleaseDelay,
			)
		if !isReleaseReserved {
			peerSession.abilityCooldownSession().Rollback(cooldownReservation)
			treeRun.Stop()
			r.registry.mutex.Unlock()
			return request.reject("release unavailable")
		}
		err = peerSession.setDeployedManaPoints(remainingManaPoint)
		if err != nil {
			peerSession.abilityCooldownSession().Rollback(cooldownReservation)
			peerSession.abilityReleaseSession().Rollback(releaseReservation)
			treeRun.Stop()
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignTreeMana: %w", err)
		}
		peerSession.treeOfLifeObjectID = objectID
		peerSession.treeOfLifeRun = treeRun
		effectStartedAt := r.registry.abilityElapsedLocked(peerSession, abilityStartTime)
		generation := peerSession.generation
		r.registry.sessions[sessionKey] = peerSession
		r.registry.mutex.Unlock()

		deadlines := []time.Duration{definition.HitDelay, definition.ReleaseDelay}
		tickCount := int(definition.Duration / definition.TickDuration)
		for tickIndex := 1; tickIndex <= tickCount; tickIndex++ {
			deadlines = append(deadlines, definition.HitDelay+time.Duration(tickIndex)*definition.TickDuration)
		}
		slices.Sort(deadlines)
		deadlines = slices.Compact(deadlines)
		schedule := treeOfLifeSchedule{
			startedAt: effectStartedAt,
			runtime:   r, sessionKey: sessionKey,
			generation: generation, objectID: objectID,
			actorObjectID:     command.Common.ObjectID,
			creatureIndex:     peerSession.deployedCreatureIndex,
			previousManaPoint: previousManaPoint,
			position:          position, creature: creature, definition: definition,
			run: treeRun, cooldownReservation: cooldownReservation,
			releaseReservation: releaseReservation,
			releaseResponse:    releaseResponsePacket,
		}
		producers := make([]raknet.ScheduledPacketProducer, 0, len(deadlines))
		for _, deadline := range deadlines {
			producers = append(producers, schedule.producer(deadline))
		}
		producers = r.registry.producerGuard.scheduledProducers(sessionKey, producers)
		var cancel raknet.CancelSchedule
		if packet.ScheduleGroupResult != nil {
			cancel, err = packet.ScheduleGroupResult(producers, schedule.fail)
		} else {
			cancel, err = packet.ScheduleGroup(producers)
		}
		if err != nil {
			schedule.fail(err)
			schedule.rollbackAdmission()
			return nil, fmt.Errorf("campaignTreeSchedule: %w", err)
		}
		treeRun.SetCancel(cancel)
		r.logger.Printf("RakNet campaign Tree accepted source=%d object=%d position=(%g,%g,%g)",
			command.Common.ObjectID, objectID, position.X, position.Y, position.Z)
		return append([][]byte{ackPacket}, immediatePackets...), nil
	}
	if isEnrageRequest {
		if packet.ScheduleGroup == nil && packet.ScheduleGroupResult == nil {
			return nil, errors.New("campaignEnrageSchedule: unavailable")
		}
		sessionKey := packet.Address.String()
		r.registry.mutex.Lock()
		peerSession, isFound := r.registry.sessions[sessionKey]
		isFound = isFound && peerSession.generation == commandSession.generation &&
			command.Common.ObjectID == peerSession.deployedObjectID &&
			peerSession.deployedCreatureIndex < uint32(len(peerSession.binding.Creatures)) &&
			peerSession.abilityCooldownSession().IsReady(
				randomCooldownKey, abilityStartTime,
			) &&
			peerSession.isAbilityReleaseReady(abilityStartTime)
		if !isFound {
			r.registry.mutex.Unlock()
			return request.reject("session, cooldown, or Enrage modifier unavailable")
		}
		creatureIndex := peerSession.deployedCreatureIndex
		creature := r.registry.projectPassiveCreature(
			peerSession, creatureIndex, abilityStartTime,
		)
		targetObjectID := command.Ability.TargetID
		targetSession, targetCreatureIndex, isCompanionTarget, recipient, isTargetFound := r.enrageRecipientLocked(peerSession, targetObjectID)
		if !isTargetFound {
			position := command.Ability.TargetPosition
			if position == (raknet.Vector3{}) {
				position = command.Ability.CursorPosition
			}
			targetObjectID = r.nearestEnrageTargetLocked(peerSession, game.Vec3(position))
			targetSession, targetCreatureIndex, isCompanionTarget, recipient, isTargetFound = r.enrageRecipientLocked(peerSession, targetObjectID)
		}
		if !isTargetFound {
			r.registry.mutex.Unlock()
			return request.reject("living allied Enrage target unavailable")
		}
		targetState := campaignEnrageState{session: &targetSession, companions: r.enrageCompanionsLocked(peerSession)}
		target, isTargetAvailable := targetState.EnrageTarget(targetCreatureIndex, targetObjectID, isCompanionTarget)
		if !isTargetAvailable {
			r.registry.mutex.Unlock()
			return request.reject("living allied Enrage target unavailable")
		}
		targetCreature := target.Creature
		previous := peerSession.enrageRuns[targetObjectID]
		previousRecipient := previous.recipient
		previousEnrageRun := previous.run
		definition := randomAbility.Definition
		rank := game.GameplayAbilityRank(peerSession.binding.Creatures[:], creatureIndex, command.Ability.Index)
		tickDuration := abilityraknet.EnrageTick
		if rank > 1 {
			tickDuration = 5 * time.Second
		}
		manaCost, manaErr := game.ResolveAbilityManaCost(
			definition.ManaCost, creature.DamageProfile.PrimaryAttribute, definition.ManaCoefficient,
			peerSession.isOverdriveActiveAt(abilityStartTime),
		)
		if manaErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignEnrageManaProjection: %w", manaErr)
		}
		if peerSession.deployedManaPoint() < manaCost {
			r.registry.mutex.Unlock()
			return request.reject("power unavailable")
		}
		instanceID, allocateErr := r.modifierPool.Allocate()
		if allocateErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignEnrageModifierAllocate: %w", allocateErr)
		}
		run, runErr := abilityraknet.NewEnrageRun(
			targetCreatureIndex, targetObjectID, isCompanionTarget,
			instanceID, command.Common.ObjectID,
			targetCreature, r.effectPool,
		)
		if runErr != nil {
			_ = r.modifierPool.Release(instanceID)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignEnrageRun: %w", runErr)
		}
		isReplacingAppliedEnrage := run.Replace(previousEnrageRun)
		remainingManaPoint := peerSession.deployedManaPoint() - manaCost
		ackPacket, marshalErr := abilityraknet.Acknowledge(abilityraknet.AcknowledgeRequest{
			SyncStamp: command.Common.Unknown[0], ResponseType: raknet.ActionResponseAccepted,
			ObjectID: util.HashID(definition.Name), AbilityIndex: command.Ability.Index,
			SourceStartMilliseconds:  packet.SourceTime,
			SourceCommitMilliseconds: packet.SourceTime + uint64(definition.ReleaseDelay/time.Millisecond),
			SourceEndMilliseconds:    packet.SourceTime + uint64(definition.Cooldown/time.Millisecond),
		})
		if marshalErr != nil {
			_ = r.modifierPool.Release(instanceID)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignEnrageAck: %w", marshalErr)
		}
		releasePacket, marshalErr := abilityraknet.ReleaseResponse(
			command.Common.Unknown[0], util.HashID(definition.Name),
			command.Ability.Index, packet.SourceTime,
			definition.HitDelay, definition.ReleaseDelay,
		)
		if marshalErr != nil {
			_ = r.modifierPool.Release(instanceID)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignEnrageRelease: %w", marshalErr)
		}
		animationName := definition.AnimationName
		if targetObjectID == command.Common.ObjectID {
			animationName = definition.OutAnimationName
		}
		startPackets, marshalErr := abilityraknet.StartSpendPresentation(
			command.Common.ObjectID, util.HashID(definition.Name),
			animationName, definition.Cooldown,
			packet.SourceTime, remainingManaPoint,
		)
		if marshalErr != nil {
			_ = r.modifierPool.Release(instanceID)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignEnrageStart: %w", marshalErr)
		}
		previousManaPoint := peerSession.deployedManaPoint()
		err = peerSession.stopPlayerMovement(abilityStartTime)
		if err == nil {
			err = peerSession.setDeployedManaPoints(remainingManaPoint)
		}
		if err != nil {
			_ = r.modifierPool.Release(instanceID)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignEnrageCommit: %w", err)
		}
		cooldownReservation, isCooldownReserved :=
			peerSession.abilityCooldownSession().Reserve(
				randomCooldownKey,
				abilityStartTime, definition.Cooldown,
			)
		if !isCooldownReserved {
			_ = peerSession.setCampaignCharacterManaPoints(
				creatureIndex, previousManaPoint,
			)
			_ = r.modifierPool.Release(instanceID)
			r.registry.mutex.Unlock()
			return request.reject("Enrage cooldown unavailable")
		}
		releaseReservation, isReleaseReserved :=
			peerSession.abilityReleaseSession().Reserve(
				abilityStartTime, definition.ReleaseDelay,
			)
		if !isReleaseReserved {
			peerSession.abilityCooldownSession().Rollback(cooldownReservation)
			_ = peerSession.setCampaignCharacterManaPoints(
				creatureIndex, previousManaPoint,
			)
			_ = r.modifierPool.Release(instanceID)
			r.registry.mutex.Unlock()
			return request.reject("Enrage release unavailable")
		}
		if peerSession.enrageRuns == nil {
			peerSession.enrageRuns = make(map[uint32]enrageTargetRun)
		}
		peerSession.enrageRuns[targetObjectID] = enrageTargetRun{run: run, recipient: recipient}
		generation := peerSession.generation
		binding := peerSession.binding
		r.registry.sessions[sessionKey] = peerSession
		r.registry.mutex.Unlock()

		schedule := enrageSchedule{
			runtime: r, packet: packet, sessionKey: sessionKey,
			generation: generation, instanceID: instanceID,
			creatureIndex: creatureIndex, previousManaPoint: previousManaPoint,
			definition: definition, binding: binding, run: run, recipient: recipient,
			previousRun:         previousEnrageRun,
			previousRecipient:   previousRecipient,
			cooldownReservation: cooldownReservation,
			releaseReservation:  releaseReservation,
			releasePacket:       releasePacket,
			isReplacingApplied:  isReplacingAppliedEnrage,
		}
		producers := []raknet.ScheduledPacketProducer{{
			Delay: definition.ReleaseDelay, Produce: schedule.produceRelease,
		}}
		tickCount := int(abilityraknet.EnrageDuration / tickDuration)
		for tickIndex := 0; tickIndex < tickCount; tickIndex++ {
			deadline := definition.HitDelay + time.Duration(tickIndex)*tickDuration
			producers = append(
				producers, schedule.tickProducer(tickIndex, deadline),
			)
		}
		expiryDeadline := definition.HitDelay + abilityraknet.EnrageDuration
		producers = append(producers, raknet.ScheduledPacketProducer{
			Delay: expiryDeadline, Produce: schedule.produceExpiry,
		})
		producers = r.registry.producerGuard.scheduledProducers(sessionKey, producers)
		var cancel raknet.CancelSchedule
		if packet.ScheduleGroupResult != nil {
			cancel, err = packet.ScheduleGroupResult(producers, schedule.fail)
		} else {
			cancel, err = packet.ScheduleGroup(producers)
		}
		if err != nil {
			schedule.fail(err)
			return nil, fmt.Errorf("campaignEnrageSchedule: %w", err)
		}
		run.SetCancel(cancel)
		if previousEnrageRun != nil {
			previousEnrageRun.Cancel()
			_ = r.modifierPool.Release(previousEnrageRun.InstanceID())
		}
		r.logger.Printf("RakNet campaign Enrage accepted source=%d target=%d cooldown=%s",
			command.Common.ObjectID, targetObjectID, definition.Cooldown)
		return append([][]byte{ackPacket}, startPackets...), nil
	}
	if isTeleportStrikeRequest {
		return r.handleRideLightning(request, specialTwoAbility)
	}
	return nil, errCampaignAbilityNotSpecial
}

type campaignGhostReleaseStep struct {
	runtime    campaignAbilityCommandRuntime
	sessionKey string
	generation uint64
	run        *abilityraknet.GhostFormRun
	packet     []byte
}

func (s campaignGhostReleaseStep) produce() ([][]byte, error) {
	s.runtime.registry.mutex.RLock()
	peerSession, isFound := s.runtime.registry.sessions[s.sessionKey]
	isCurrent := isFound && peerSession.generation == s.generation &&
		peerSession.ghostFormRun == s.run
	s.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	return [][]byte{s.packet}, nil
}

type campaignGhostExpiryStep struct {
	runtime    campaignAbilityCommandRuntime
	sessionKey string
	generation uint64
	timestamp  uint64
	run        *abilityraknet.GhostFormRun
}

func (s campaignGhostExpiryStep) produce() ([][]byte, error) {
	s.runtime.registry.mutex.Lock()
	peerSession, isFound := s.runtime.registry.sessions[s.sessionKey]
	isCurrent := isFound && peerSession.generation == s.generation &&
		peerSession.ghostFormRun == s.run
	if isCurrent {
		peerSession.ghostFormRun = nil
		s.runtime.registry.sessions[s.sessionKey] = peerSession
	}
	s.runtime.registry.mutex.Unlock()
	if !isCurrent {
		return nil, nil
	}
	_ = s.runtime.modifierPool.Release(s.run.InstanceID())
	packets, err := s.run.ExpiryPackets(s.timestamp)
	if err != nil {
		return nil, fmt.Errorf("campaignGhostFormExpire: %w", err)
	}
	s.runtime.logger.Printf(
		"RakNet campaign Ghost Form expired object=%d instance=%d",
		s.run.ObjectID(), s.run.InstanceID(),
	)
	return packets, nil
}

type campaignGhostScheduleFailure struct {
	runtime             campaignAbilityCommandRuntime
	sessionKey          string
	generation          uint64
	run                 *abilityraknet.GhostFormRun
	creatureIndex       uint32
	previousManaPoint   float32
	cooldownReservation zoneability.CooldownReservation
	releaseReservation  zoneaction.ReleaseReservation
}

func (f campaignGhostScheduleFailure) handle(scheduleErr error) {
	f.runtime.registry.mutex.Lock()
	peerSession, isFound := f.runtime.registry.sessions[f.sessionKey]
	isCurrent := isFound && peerSession.generation == f.generation &&
		peerSession.ghostFormRun == f.run
	if isCurrent {
		peerSession.retireGhostForm(f.runtime.modifierPool)
		manaErr := peerSession.setCampaignCharacterManaPoints(
			f.creatureIndex, f.previousManaPoint,
		)
		if manaErr != nil {
			f.runtime.logger.Printf("RakNet Ghost Form failure mana rollback failed user=%d: %v",
				peerSession.binding.UserID, manaErr)
		}
		peerSession.abilityCooldownSession().Rollback(f.cooldownReservation)
		peerSession.abilityReleaseSession().Rollback(f.releaseReservation)
		f.runtime.registry.sessions[f.sessionKey] = peerSession
	}
	f.runtime.registry.mutex.Unlock()
	if !isCurrent {
		return
	}
	f.runtime.logger.Printf(
		"RakNet campaign Ghost Form stopped after schedule failure for %s: %v",
		f.sessionKey, scheduleErr,
	)
}

func (e campaignAbilityCommandRuntime) rejectSquadAbility(
	command raknet.ActionCommandData, reason string,
) ([][]byte, error) {
	ackPacket, err := actionraknet.Reject(command)
	if err != nil {
		return nil, fmt.Errorf("campaignSupportReject: %w", err)
	}
	e.logger.Printf(
		"RakNet campaign support rejected source=%d index=%d reason=%s",
		command.Common.ObjectID, command.Ability.Index, reason,
	)
	return [][]byte{ackPacket}, nil
}

func (r campaignAbilityCommandRuntime) handleSquad(
	packet raknet.Packet, command raknet.ActionCommandData,
	commandSession gameplayPeerSession,
) ([][]byte, error) {
	var err error
	if packet.ScheduleGroup == nil && packet.ScheduleGroupResult == nil {
		return nil, errors.New("campaignSupportSchedule: unavailable")
	}
	abilityStartTime := r.now()
	sessionKey := packet.Address.String()
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isSessionAvailable := isFound &&
		peerSession.generation == commandSession.generation &&
		command.Common.ObjectID == peerSession.deployedObjectID &&
		peerSession.deployedCreatureIndex < uint32(len(peerSession.binding.Creatures))
	if !isSessionAvailable {
		r.registry.mutex.Unlock()
		return r.rejectSquadAbility(command, "session unavailable")
	}
	if peerSession.isEnemySilenceActive(abilityStartTime) {
		r.registry.mutex.Unlock()
		return r.rejectSquadAbility(command, "silenced")
	}
	if peerSession.isEnemySleepActive(abilityStartTime) {
		r.registry.mutex.Unlock()
		return r.rejectSquadAbility(command, "asleep")
	}
	if peerSession.isEnemyStunActive(abilityStartTime) {
		r.registry.mutex.Unlock()
		return r.rejectSquadAbility(command, "stunned")
	}
	if peerSession.isScarabDazed() {
		r.registry.mutex.Unlock()
		return r.rejectSquadAbility(command, "dazed")
	}
	if peerSession.isEnemyFearActive(abilityStartTime) {
		r.registry.mutex.Unlock()
		return r.rejectSquadAbility(command, "terrified")
	}
	if !peerSession.isAbilityReleaseReady(abilityStartTime) {
		r.registry.mutex.Unlock()
		return r.rejectSquadAbility(command, "action release unavailable")
	}
	creatureIndex := peerSession.deployedCreatureIndex
	creature := r.registry.projectPassiveCreature(
		peerSession, creatureIndex, abilityStartTime,
	)
	if command.Ability.Index < 6 || command.Ability.Index > 8 {
		r.registry.mutex.Unlock()
		return r.rejectSquadAbility(command, "support index unavailable")
	}
	supportCreatureIndex := command.Ability.Index - 6
	if supportCreatureIndex >= uint32(len(peerSession.binding.Creatures)) {
		r.registry.mutex.Unlock()
		return r.rejectSquadAbility(command, "support creature unavailable")
	}
	supportCreature := peerSession.binding.Creatures[supportCreatureIndex]
	supportAbility, isSupportAbilityFound := r.program.HeroAbility(
		supportCreature.Noun, zonecontent.HeroAbilitySpecialOne,
	)
	isCampaignWorldAvailable := peerSession.zone != nil &&
		peerSession.zone.NPCs() != nil && peerSession.zone.Population() != nil
	match := r.registry.arenaMatches[peerSession.binding.GameID]
	isArenaGhostFormAvailable := peerSession.binding.Mode == game.ModeArena &&
		peerSession.isArenaCombatActive && match != nil && match.isCombatActive &&
		isSupportAbilityFound && supportAbility.AssetName == "Ghostform"
	isArenaFireSupportAvailable := peerSession.binding.Mode == game.ModeArena &&
		peerSession.isArenaCombatActive && match != nil && match.isCombatActive &&
		isSupportAbilityFound && supportAbility.AssetName == fireTempestSupportName
	isArenaSupportHealerAvailable := peerSession.binding.Mode == game.ModeArena &&
		peerSession.isArenaCombatActive && match != nil && match.isCombatActive &&
		isSupportAbilityFound && supportAbility.AssetName == supportHealerName
	if !isCampaignWorldAvailable && !isArenaGhostFormAvailable && !isArenaFireSupportAvailable && !isArenaSupportHealerAvailable {
		r.registry.mutex.Unlock()
		return r.rejectSquadAbility(command, "support world unavailable")
	}
	supportCooldownKey := zoneability.HeroAbilityCooldown(supportAbility.ID)
	isSharedSelfModifier := isSupportAbilityFound &&
		supportAbility.Definition.Kind == sim.AbilityKindModifier &&
		supportAbility.AssetName != "Ghostform"
	if isSharedSelfModifier {
		r.registry.mutex.Unlock()
		return r.handleHeroSelfModifier(campaignCharacterAbilityRequest{
			runtime: r, packet: packet, command: command,
			commandSession: commandSession, startTime: abilityStartTime,
			deployedCreature: creature,
		}, supportAbility, supportCooldownKey)
	}
	isWraithGhostForm := isSupportAbilityFound &&
		supportAbility.AssetName == "Ghostform"
	if isWraithGhostForm {
		definition := projectHeroAbilityRank(supportAbility.Definition, min(command.Ability.Rank, 8))
		if !peerSession.abilityCooldownSession().IsReady(
			supportCooldownKey, abilityStartTime,
		) {
			r.registry.mutex.Unlock()
			return r.rejectSquadAbility(
				command, "Ghost Form cooldown unavailable",
			)
		}
		manaCost, manaErr := game.ResolveAbilityManaCost(
			definition.ManaCost, creature.DamageProfile.PrimaryAttribute,
			definition.ManaCoefficient,
			peerSession.isOverdriveActiveAt(abilityStartTime),
		)
		if manaErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignGhostFormMana: %w", manaErr)
		}
		if peerSession.deployedManaPoint() < manaCost {
			r.registry.mutex.Unlock()
			return r.rejectSquadAbility(command, "power unavailable")
		}
		instanceID, allocateErr := r.modifierPool.Allocate()
		if allocateErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignGhostFormModifier: %w", allocateErr)
		}
		run, runErr := abilityraknet.NewGhostFormRun(
			creatureIndex, instanceID, command.Common.ObjectID, r.effectPool,
		)
		if runErr != nil {
			_ = r.modifierPool.Release(instanceID)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignGhostFormRun: %w", runErr)
		}
		remainingManaPoint := peerSession.deployedManaPoint() - manaCost
		ackPacket, marshalErr := abilityraknet.Acknowledge(abilityraknet.AcknowledgeRequest{
			SyncStamp: command.Common.Unknown[0], ResponseType: raknet.ActionResponseAccepted,
			ObjectID: util.HashID(definition.Name), AbilityIndex: command.Ability.Index,
			SourceStartMilliseconds:  packet.SourceTime,
			SourceCommitMilliseconds: packet.SourceTime + uint64(definition.ReleaseDelay/time.Millisecond),
			SourceEndMilliseconds:    packet.SourceTime + uint64(definition.Cooldown/time.Millisecond),
		})
		if marshalErr != nil {
			run.ReleaseEffect()
			_ = r.modifierPool.Release(instanceID)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignGhostFormAck: %w", marshalErr)
		}
		startPackets, marshalErr := abilityraknet.GhostFormStartPackets(
			command.Common.ObjectID, instanceID, definition,
			remainingManaPoint, packet.SourceTime, run.EffectSlot(),
		)
		if marshalErr != nil {
			run.ReleaseEffect()
			_ = r.modifierPool.Release(instanceID)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignGhostFormStart: %w", marshalErr)
		}
		releasePacket, marshalErr := abilityraknet.ReleaseResponse(
			command.Common.Unknown[0], util.HashID(definition.Name),
			command.Ability.Index, packet.SourceTime,
			definition.HitDelay, definition.ReleaseDelay,
		)
		if marshalErr != nil {
			run.ReleaseEffect()
			_ = r.modifierPool.Release(instanceID)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignGhostFormRelease: %w", marshalErr)
		}
		previousManaPoint := peerSession.deployedManaPoint()
		err = peerSession.stopPlayerMovement(abilityStartTime)
		if err == nil {
			err = peerSession.setDeployedManaPoints(remainingManaPoint)
		}
		if err != nil {
			run.ReleaseEffect()
			_ = r.modifierPool.Release(instanceID)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("campaignGhostFormCommit: %w", err)
		}
		cooldownReservation, isCooldownReserved :=
			peerSession.abilityCooldownSession().Reserve(
				supportCooldownKey,
				abilityStartTime, definition.Cooldown,
			)
		if !isCooldownReserved {
			_ = peerSession.setCampaignCharacterManaPoints(
				creatureIndex, previousManaPoint,
			)
			run.ReleaseEffect()
			_ = r.modifierPool.Release(instanceID)
			r.registry.mutex.Unlock()
			return r.rejectSquadAbility(
				command, "Ghost Form cooldown unavailable",
			)
		}
		releaseReservation, isReleaseReserved :=
			peerSession.abilityReleaseSession().Reserve(
				abilityStartTime, definition.ReleaseDelay,
			)
		if !isReleaseReserved {
			peerSession.abilityCooldownSession().Rollback(cooldownReservation)
			_ = peerSession.setCampaignCharacterManaPoints(
				creatureIndex, previousManaPoint,
			)
			run.ReleaseEffect()
			_ = r.modifierPool.Release(instanceID)
			r.registry.mutex.Unlock()
			return r.rejectSquadAbility(
				command, "Ghost Form release unavailable",
			)
		}
		peerSession.ghostFormRun = run
		generation := peerSession.generation
		r.registry.sessions[sessionKey] = peerSession
		r.registry.mutex.Unlock()

		releaseStep := campaignGhostReleaseStep{
			runtime: r, sessionKey: sessionKey, generation: generation,
			run: run, packet: releasePacket,
		}
		expiryStep := campaignGhostExpiryStep{
			runtime: r, sessionKey: sessionKey, generation: generation,
			timestamp: packet.SourceTime + uint64(definition.Duration/time.Millisecond),
			run:       run,
		}
		producers := []raknet.ScheduledPacketProducer{
			{Delay: definition.ReleaseDelay, Produce: releaseStep.produce},
			{Delay: definition.Duration, Produce: expiryStep.produce},
		}
		scheduleFailure := campaignGhostScheduleFailure{
			runtime: r, sessionKey: sessionKey, generation: generation,
			run: run, creatureIndex: creatureIndex,
			previousManaPoint:   previousManaPoint,
			cooldownReservation: cooldownReservation,
			releaseReservation:  releaseReservation,
		}
		producers = r.registry.producerGuard.scheduledProducers(sessionKey, producers)
		var cancel raknet.CancelSchedule
		var scheduleErr error
		if packet.ScheduleGroupResult != nil {
			cancel, scheduleErr = packet.ScheduleGroupResult(
				producers, scheduleFailure.handle,
			)
		} else {
			cancel, scheduleErr = packet.ScheduleGroup(producers)
		}
		if scheduleErr != nil {
			scheduleFailure.handle(scheduleErr)
			return nil, fmt.Errorf("campaignGhostFormSchedule: %w", scheduleErr)
		}
		run.SetCancel(cancel)
		r.logger.Printf(
			"RakNet campaign Ghost Form accepted source=%d cooldown=%s duration=%s",
			command.Common.ObjectID, definition.Cooldown, definition.Duration,
		)
		return append([][]byte{ackPacket}, startPackets...), nil
	}
	isTargetedAOESupport := isSupportAbilityFound &&
		supportAbility.Definition.Kind == sim.AbilityKindTargetedAOE
	if !isTargetedAOESupport {
		r.registry.mutex.Unlock()
		return r.rejectSquadAbility(
			command, "support definition unavailable",
		)
	}
	if !peerSession.abilityCooldownSession().IsReady(
		supportCooldownKey, abilityStartTime,
	) || peerSession.sphereAttack != nil {
		r.registry.mutex.Unlock()
		return r.rejectSquadAbility(
			command, "targeted area cooldown unavailable",
		)
	}
	err = peerSession.advancePlayerPosition(abilityStartTime, command.Common.Position)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignSupportPosition: %w", err)
	}
	position := command.Ability.TargetPosition
	if !isReportedZonePosition(position) {
		position = command.Ability.CursorPosition
	}
	if !isReportedZonePosition(position) {
		position = peerSession.playerPosition
	}
	definition, projectionErr := zoneability.ProjectTiming(
		creature, projectSupportHealerRank(supportAbility.Definition, command.Ability.Rank),
	)
	if projectionErr != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignSupportTiming: %w", projectionErr)
	}
	if definition.IsTargetedAreaTemplate {
		definition.NumberOfTicks, projectionErr = game.ResolveTargetedAreaTickCount(
			definition.NumberOfTicks, creature.AreaDurationIncrease,
		)
	} else if definition.IsAreaDurationScaled {
		definition.NumberOfTicks, projectionErr = game.ResolveAreaDurationCount(
			definition.NumberOfTicks, creature.AreaDurationIncrease,
		)
	}
	if projectionErr != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignSupportAreaDuration: %w", projectionErr)
	}
	admissionRange := heroAbilityAdmissionRange(creature, definition)
	if !isFiniteZonePosition(position) || !isInsideZoneTrigger(
		peerSession.playerPosition, position, admissionRange,
	) {
		r.registry.mutex.Unlock()
		return r.rejectSquadAbility(
			command, "position unavailable or out of range",
		)
	}
	manaCost, manaErr := game.ResolveAbilityManaCost(
		definition.ManaCost, creature.DamageProfile.PrimaryAttribute, definition.ManaCoefficient,
		peerSession.isOverdriveActiveAt(abilityStartTime),
	)
	if manaErr != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignSupportManaProjection: %w", manaErr)
	}
	if peerSession.deployedManaPoint() < manaCost {
		r.registry.mutex.Unlock()
		return r.rejectSquadAbility(command, "power unavailable")
	}
	definition.ManaCost = manaCost
	abilityID := util.HashID(definition.Name)
	payment := newTargetedAreaPayment(definition, abilityID, supportCooldownKey, manaCost, abilityStartTime, packet.SourceTime)
	remainingManaPoint := peerSession.deployedManaPoint() - manaCost
	previousNextObjectID := peerSession.nextProjectileObjectID
	effectObjectID, err := r.registry.reserveAbilityObjectIDsLocked(&peerSession, 1, 1000)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignSupportObjectID: %w", err)
	}
	run, immediatePackets, runErr := abilityraknet.NewTargetedAOERun(abilityraknet.TargetedAOEInput{
		Ability: definition, ActorObjectID: command.Common.ObjectID,
		EffectObjectID: effectObjectID, Position: toSimPosition(position),
		ManaPoint: remainingManaPoint, Team: abilityActorTeam(peerSession), SourceTime: packet.SourceTime,
	})
	if runErr != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignSupportRun: %w", runErr)
	}
	cooldownEnd := packet.SourceTime
	if payment == nil {
		cooldownEnd += uint64(definition.Cooldown / time.Millisecond)
	}
	ackPacket, marshalErr := abilityraknet.Acknowledge(abilityraknet.AcknowledgeRequest{
		SyncStamp: command.Common.Unknown[0], ResponseType: raknet.ActionResponseAccepted,
		ObjectID: abilityID, AbilityIndex: command.Ability.Index,
		SourceStartMilliseconds:  packet.SourceTime,
		SourceCommitMilliseconds: packet.SourceTime + uint64(definition.ReleaseDelay/time.Millisecond),
		SourceEndMilliseconds:    cooldownEnd,
	})
	if marshalErr != nil {
		run.Stop()
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignSupportAck: %w", marshalErr)
	}
	releaseResponsePacket, marshalErr := abilityraknet.ReleaseResponse(
		command.Common.Unknown[0], util.HashID(definition.Name),
		command.Ability.Index, packet.SourceTime,
		definition.HitDelay, definition.ReleaseDelay,
	)
	if marshalErr != nil {
		run.Stop()
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignSupportReleaseResponse: %w", marshalErr)
	}
	previousManaPoint := peerSession.deployedManaPoint()
	err = peerSession.stopPlayerMovement(abilityStartTime)
	if err == nil && payment == nil {
		err = peerSession.setDeployedManaPoints(remainingManaPoint)
	}
	if err != nil {
		run.Stop()
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("campaignSupportCommit: %w", err)
	}
	var cooldownReservation zoneability.CooldownReservation
	if payment == nil {
		var isCooldownReserved bool
		cooldownReservation, isCooldownReserved = peerSession.abilityCooldownSession().Reserve(
			supportCooldownKey,
			abilityStartTime, definition.Cooldown,
		)
		if !isCooldownReserved {
			_ = peerSession.setCampaignCharacterManaPoints(creatureIndex, previousManaPoint)
			peerSession.restoreCampaignProjectileID(previousNextObjectID)
			run.Stop()
			r.registry.mutex.Unlock()
			return r.rejectSquadAbility(command, "targeted area cooldown unavailable")
		}
	}
	releaseReservation, isReleaseReserved :=
		peerSession.abilityReleaseSession().Reserve(
			abilityStartTime, definition.ReleaseDelay,
		)
	if !isReleaseReserved {
		if payment == nil {
			peerSession.abilityCooldownSession().Rollback(cooldownReservation)
			_ = peerSession.setCampaignCharacterManaPoints(creatureIndex, previousManaPoint)
		}
		peerSession.restoreCampaignProjectileID(previousNextObjectID)
		run.Stop()
		r.registry.mutex.Unlock()
		return r.rejectSquadAbility(
			command, "targeted area release unavailable",
		)
	}
	peerSession.sphereAttack = run
	peerSession.sphereObjectID = effectObjectID
	generation := peerSession.generation
	binding := peerSession.binding
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()

	deadlines := []time.Duration{definition.HitDelay, definition.ReleaseDelay}
	for tick := uint32(0); tick < definition.NumberOfTicks; tick++ {
		deadlines = append(deadlines, definition.TargetedPulseDeadline(tick))
	}
	if definition.IsTargetedAreaTemplate {
		deadlines = append(deadlines, definition.TargetedPulseDeadline(definition.NumberOfTicks))
	}
	slices.Sort(deadlines)
	deadlines = slices.Compact(deadlines)
	schedule := targetedAOESchedule{
		rank:    command.Ability.Rank,
		runtime: r, packet: packet, sessionKey: sessionKey,
		generation: generation, sourceObjectID: command.Common.ObjectID,
		effectObjectID: effectObjectID, creatureIndex: creatureIndex,
		previousManaPoint:    previousManaPoint,
		previousNextObjectID: previousNextObjectID,
		finalDeadline:        deadlines[len(deadlines)-1],
		creature:             creature, definition: definition, binding: binding,
		run: run, payment: payment, cooldownReservation: cooldownReservation,
		releaseReservation: releaseReservation,
		releaseResponse:    releaseResponsePacket,
	}
	producers := make([]raknet.ScheduledPacketProducer, 0, len(deadlines))
	for _, deadline := range deadlines {
		producers = append(producers, schedule.producer(deadline))
	}
	producers = r.registry.producerGuard.scheduledProducers(sessionKey, producers)
	var cancel raknet.CancelSchedule
	if packet.ScheduleGroupResult != nil {
		cancel, err = packet.ScheduleGroupResult(producers, schedule.fail)
	} else {
		cancel, err = packet.ScheduleGroup(producers)
	}
	if err == nil && cancel == nil {
		err = errors.New("targeted area cancellation unavailable")
	}
	if err != nil {
		if cancel != nil {
			cancel()
		}
		schedule.fail(err)
		rollbackErr := schedule.rollbackAdmission()
		return nil, fmt.Errorf(
			"campaignSupportSchedule: %w", errors.Join(err, rollbackErr),
		)
	}
	r.registry.mutex.Lock()
	current, isCurrentFound := r.registry.sessions[sessionKey]
	if !schedule.isCurrent(current, isCurrentFound) {
		r.registry.mutex.Unlock()
		cancel()
		return nil, errors.New("targeted area admission retired")
	}
	run.AcceptSchedule(cancel)
	r.registry.mutex.Unlock()
	r.logger.Printf("RakNet campaign %s accepted source=%d object=%d index=%d position=(%g,%g,%g)",
		definition.Name, command.Common.ObjectID, effectObjectID, command.Ability.Index,
		position.X, position.Y, position.Z)
	return append([][]byte{ackPacket}, immediatePackets...), nil
}
