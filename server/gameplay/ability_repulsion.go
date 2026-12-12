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
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

const repulsionKnockbackDistance = float32(8)
const repulsionKnockbackSpeed = float32(20)
const repulsionKnockbackOutro = time.Second

func knockbackDestination(source, target game.Vec3, displacement float32) game.Vec3 {
	delta := target.Sub(source)
	distance := delta.Length()
	if distance <= 0 {
		return target
	}
	return target.Add(delta.Scale(displacement / distance))
}

type heroRepulsionSchedule struct {
	runtime             campaignAbilityCommandRuntime
	packet              raknet.Packet
	sessionKey          string
	generation          uint64
	areaGeneration      uint64
	sourceObjectID      uint32
	creatureIndex       uint32
	previousManaPoint   float32
	center              game.Vec3
	creature            game.GameplayCreature
	definition          sim.AbilityDefinition
	damage              game.DamageRange
	cooldownReservation zoneability.CooldownReservation
	releaseReservation  zoneaction.ReleaseReservation
	releasePacket       []byte
	wave                *repulsionWave
}

func (e heroRepulsionSchedule) isCurrent(
	peerSession gameplayPeerSession, isFound bool,
) bool {
	return isFound && peerSession.generation == e.generation &&
		peerSession.areaBasicGeneration == e.areaGeneration
}

func (e heroRepulsionPulse) hit() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !isFound || peerSession.generation != e.generation {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	e.wave.isStarted = true
	if peerSession.binding.Mode == game.ModeArena {
		return e.hitArenaLocked(peerSession)
	}
	if peerSession.zone == nil || peerSession.zone.NPCs() == nil || peerSession.zone.Population() == nil {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	packets := make([][]byte, 0)
	projectilePackets, err := e.reflectProjectilesLocked(&peerSession)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroRepulsionProjectile: %w", err)
	}
	packets = append(packets, projectilePackets...)
	targets := make([]zonenpc.Snapshot, 0)
	for _, target := range peerSession.zone.NPCs().LiveSnapshots() {
		if !target.IsPublished || target.HitPoint <= 0 || target.Plan.IsFixture || target.Plan.ObjectID == e.sourceObjectID ||
			(target.Plan.NPCProfile.NounType != 0 && target.Plan.NPCProfile.NounType != game.NounTypeCreature) ||
			!e.contact(target.Plan.ObjectID, target.Plan.Position, target.Plan.NPCProfile.FootprintRadius) ||
			target.Faction != zonenpc.FactionNonPlayerAligned || target.IsIntangibleAt(e.runtime.now()) {
			continue
		}
		targets = append(targets, target)
		isBlocked, isImmune := peerSession.zone.NPCs().TemplateKnockbackBlock(target.Plan.ObjectID, e.runtime.now(), peerSession.binding.Mode == game.ModeChain)
		if isImmune || target.IsTurtleActive || target.HasAffixModifier(surefootedNPCAffixModifierName) {
			e.runtime.registry.queueControlImmunityLocked(&peerSession, e.sourceObjectID, target.Plan.ObjectID)
			continue
		}
		if isBlocked {
			continue
		}
		desired := knockbackDestination(e.center, target.Plan.Position, repulsionKnockbackDistance)
		destination, isDestinationFound, err :=
			zoneaction.NPCDirectMovementDestination(
				peerSession.zone.Navigation(), target.Plan.Position, desired,
				max(target.NavigationRadius(), float32(0.25)), target.Navigation,
			)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroRepulsionDestination: %w", err)
		}
		if !isDestinationFound {
			continue
		}
		interruptionPackets, err :=
			e.runtime.registry.interruptCampaignNPCForForcedMovementLocked(
				e.sessionKey, &peerSession, target.Plan.ObjectID,
			)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroRepulsionInterrupt: %w", err)
		}
		packets = append(packets, interruptionPackets...)
		plan := zonenpc.AttackPlan{
			SourceObjectID: e.sourceObjectID,
			TargetObjectID: target.Plan.ObjectID,
			SourcePosition: e.center,
			TargetPosition: target.Plan.Position,
			Profile: zonenpc.ActionProfile{
				ModifierName:               "KnockbackModifier",
				ForcedMovementSpeed:        repulsionKnockbackSpeed,
				ForcedMovementDistance:     repulsionKnockbackDistance,
				ForcedMovementReactionName: "react_knockback",
			},
		}
		movementPackets, err := npcraknet.ForcedMovement(
			plan, destination,
			e.timestamp(),
		)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroRepulsionMarshal: %w", err)
		}
		err = peerSession.zone.NPCs().SetPosition(target.Plan.ObjectID, destination)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroRepulsionMove: %w", err)
		}
		packets = append(packets, movementPackets...)
		movementDuration := basicKnockbackTravel(plan, destination)
		peerSession.zone.NPCs().HoldForcedJump(target.Plan.ObjectID, e.runtime.now().Add(movementDuration+repulsionKnockbackOutro))
		moved, isMovedFound := peerSession.zone.NPCs().LiveNPC(target.Plan.ObjectID)
		if !isMovedFound {
			continue
		}
		reset := campaignAcceptedHitPushResetStep{
			runtime: e.runtime.damage, world: peerSession.zone, sessionKey: e.sessionKey,
			generation: e.generation, objectID: target.Plan.ObjectID,
			timestamp:        e.timestamp() + uint64(movementDuration/time.Millisecond),
			positionRevision: moved.PositionRevision,
		}
		resetScheduleErr := errors.New("schedule unavailable")
		if e.packet.ScheduleFunc != nil {
			resetScheduleErr = e.packet.ScheduleFunc(max(time.Millisecond, movementDuration), reset.produce)
		}
		if resetScheduleErr == nil {
			continue
		}
		resetPacket, resetErr := npcraknet.ResetAnimation(
			target.Plan.ObjectID,
			e.timestamp(),
		)
		if resetErr != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroRepulsionResetFallback: %w", resetErr)
		}
		packets = append(packets, resetPacket)
		if e.runtime.logger != nil {
			e.runtime.logger.Printf(
				"RakNet hero Repulsion Wave knockback reset sent immediately target=%d schedule_error=%v",
				target.Plan.ObjectID, resetScheduleErr,
			)
		}
	}
	results := make([]zoneability.AreaResult, 0)
	transitions := make([]campaignDamageTransition, 0)
	if e.damage.Maximum > 0 && len(targets) > 0 {
		plan := zoneability.AreaPlan{
			SourceObjectID: e.sourceObjectID,
			AbilityID:      util.HashID(e.definition.Name),
			Definition:     e.definition,
			Damage:         e.damage,
			Center:         e.center,
			Target:         targets,
		}
		var err error
		results, err = zoneability.CommitArea(
			peerSession.zone.Population().Random(), peerSession.zone.NPCs(), plan,
			e.creature, peerSession.binding.Difficulty, e.runtime.program.Critical,
		)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroRepulsionDamage: %w", err)
		}
		for index, result := range results {
			transition, transitionErr := peerSession.applyCampaignDamageTransition(
				result.Damage,
			)
			if transitionErr != nil {
				e.runtime.registry.mutex.Unlock()
				return nil, fmt.Errorf(
					"heroRepulsionTransition[%d]: %w", index, transitionErr,
				)
			}
			transitions = append(transitions, transition)
		}
	}
	binding := peerSession.binding
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	if e.definition.StatusKind == sim.AbilityStatusKindSlow && len(targets) > 0 {
		targetObjectIDs := make([]uint32, 0, len(targets))
		for _, target := range targets {
			targetObjectIDs = append(targetObjectIDs, target.Plan.ObjectID)
		}
		statusPackets, err := e.runtime.applyTargetStatus(
			e.packet, e.sessionKey, e.generation, e.sourceObjectID,
			e.timestamp(),
			zoneability.AreaPlan{
				SourceObjectID: e.sourceObjectID,
				AbilityID:      util.HashID(e.definition.Name), Definition: e.definition,
			},
			targetObjectIDs,
		)
		if err != nil {
			return nil, fmt.Errorf("heroRepulsionSlow: %w", err)
		}
		packets = append(packets, statusPackets...)
	}
	if len(results) > 0 {
		damagePackets, err := e.runtime.damage.publishAreaResults(
			e.packet, e.sessionKey, e.generation, e.sourceObjectID,
			e.timestamp(),
			binding, results, transitions, nil, false,
		)
		if err != nil {
			return nil, fmt.Errorf("heroRepulsionPublish: %w", err)
		}
		packets = append(packets, damagePackets...)
	}
	return packets, nil
}

func (e heroRepulsionSchedule) release() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	return [][]byte{e.releasePacket}, nil
}

func (e heroRepulsionSchedule) fail(scheduleErr error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	if isCurrent && !e.wave.isStarted {
		rollbackErr := peerSession.setCampaignCharacterManaPoints(
			e.creatureIndex, e.previousManaPoint,
		)
		if rollbackErr != nil {
			scheduleErr = errors.Join(scheduleErr, fmt.Errorf("repulsionManaRestore: %w", rollbackErr))
		}
		peerSession.abilityCooldownSession().Rollback(e.cooldownReservation)
		peerSession.abilityReleaseSession().Rollback(e.releaseReservation)
		e.runtime.registry.sessions[e.sessionKey] = peerSession
	}
	e.runtime.registry.mutex.Unlock()
	if isCurrent && e.runtime.logger != nil {
		e.runtime.logger.Printf(
			"RakNet hero repulsion stopped after schedule failure for %s: %v",
			e.sessionKey, scheduleErr,
		)
	}
}

func (e heroRepulsionSchedule) arm() {
	producers := e.runtime.registry.producerGuard.scheduledProducers(e.sessionKey, e.producers())
	var cancel raknet.CancelSchedule
	var err error
	if e.packet.ScheduleGroupResult != nil {
		cancel, err = e.packet.ScheduleGroupResult(producers, e.fail)
	} else if e.packet.ScheduleGroup != nil {
		cancel, err = e.packet.ScheduleGroup(producers)
	} else {
		err = errors.New("schedule unavailable")
	}
	if err == nil && cancel == nil {
		err = errors.New("schedule cancellation unavailable")
	}
	if err != nil {
		if cancel != nil {
			cancel()
		}
		e.fail(err)
	}
}

func (r campaignAbilityCommandRuntime) handleHeroRepulsion(
	req campaignCharacterAbilityRequest, peerSession gameplayPeerSession,
	creature game.GameplayCreature, definition sim.AbilityDefinition,
	activeAbilityID uint32, sessionKey string, abilityStartTime time.Time,
) ([][]byte, error) {
	if activeAbilityID == 0 || definition.Kind != sim.AbilityKindRepulsion ||
		definition.Name != "RepulsionWave" || definition.Radius <= definition.Distance ||
		definition.Distance <= 0 || definition.Speed <= 0 ||
		definition.AnimationName == "" || definition.HitDelay < 0 ||
		definition.ReleaseDelay < definition.HitDelay ||
		math.IsNaN(float64(definition.Radius)) ||
		math.IsInf(float64(definition.Radius), 0) ||
		math.IsNaN(float64(definition.Speed)) || math.IsInf(float64(definition.Speed), 0) ||
		math.IsNaN(float64(definition.Distance)) || math.IsInf(float64(definition.Distance), 0) {
		r.registry.mutex.Unlock()
		return req.reject("repulsion definition unavailable")
	}
	projected, err := zoneability.ProjectTiming(creature, definition)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroRepulsionTiming: %w", err)
	}
	rank := int32(1)
	if req.command.Ability.Rank > 0 {
		rank = req.command.Ability.Rank
	}
	if rank%2 == 0 {
		projected.Cooldown = 4 * time.Second
	}
	if rank == 5 || rank == 6 {
		projected.MinimumDamage = 10
		projected.MaximumDamage = 14
		projected.DamageCoefficient = 0.04
		projected.ActivationEffectName = "Repulsion_Wave_Circle_Fire.ServerEventDef"
	}
	if rank == 7 || rank == 8 {
		projected.StatusKind = sim.AbilityStatusKindSlow
		projected.StatusDuration = 4 * time.Second
		projected.StatusMovementScale = 0.50
		projected.StatusAttackScale = 1
		projected.RootModifierID = util.HashID("RepulsionWave_SlowUpgrade")
		projected.ActivationEffectName = "Repulsion_Wave_Circle_Slow.ServerEventDef"
	}
	damage, err := zoneability.ProjectDamage(
		creature, projected, projected.MinimumDamage, projected.MaximumDamage,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroRepulsionDamageProjection: %w", err)
	}
	manaCost, err := game.ResolveAbilityManaCost(
		projected.ManaCost, creature.DamageProfile.PrimaryAttribute, projected.ManaCoefficient,
		peerSession.isOverdriveActiveAt(abilityStartTime),
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroRepulsionMana: %w", err)
	}
	if peerSession.deployedManaPoint() < manaCost {
		r.registry.mutex.Unlock()
		return req.reject("power unavailable")
	}
	cooldown, err := zoneability.ProjectCooldown(creature, projected)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroRepulsionCooldown: %w", err)
	}
	ackPacket, err := abilityraknet.Acknowledge(abilityraknet.AcknowledgeRequest{
		SyncStamp:    req.command.Common.Unknown[0],
		ResponseType: raknet.ActionResponseAccepted,
		ObjectID:     activeAbilityID, AbilityIndex: req.command.Ability.Index,
		SourceStartMilliseconds:  req.packet.SourceTime,
		SourceCommitMilliseconds: req.packet.SourceTime + uint64(projected.ReleaseDelay/time.Millisecond),
		SourceEndMilliseconds:    req.packet.SourceTime + uint64(cooldown/time.Millisecond),
	})
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroRepulsionAck: %w", err)
	}
	releasePacket, err := abilityraknet.ReleaseResponse(
		req.command.Common.Unknown[0], activeAbilityID,
		req.command.Ability.Index, req.packet.SourceTime,
		projected.HitDelay, projected.ReleaseDelay,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroRepulsionRelease: %w", err)
	}
	remainingManaPoint := peerSession.deployedManaPoint() - manaCost
	startPackets, err := abilityraknet.StartSpendPresentation(
		req.command.Common.ObjectID, activeAbilityID, projected.AnimationName,
		cooldown, req.packet.SourceTime, remainingManaPoint,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroRepulsionStart: %w", err)
	}
	for _, effectName := range []string{projected.MuzzleEffectName, projected.ActivationEffectName} {
		if effectName == "" {
			continue
		}
		packet, err := raknet.MarshalApplication(raknet.ServerEventMessage{
			Asset: util.HashID(effectName), ObjectID: req.command.Common.ObjectID,
		})
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("heroRepulsionEffect: %w", err)
		}
		startPackets = append(startPackets, packet)
	}
	cooldownReservation, isCooldownReserved :=
		peerSession.abilityCooldownSession().Reserve(
			zoneability.HeroAbilityCooldown(activeAbilityID), abilityStartTime, cooldown,
		)
	if !isCooldownReserved {
		r.registry.mutex.Unlock()
		return req.reject("repulsion cooldown unavailable")
	}
	releaseReservation, isReleaseReserved :=
		peerSession.abilityReleaseSession().Reserve(
			abilityStartTime, projected.ReleaseDelay,
		)
	if !isReleaseReserved {
		peerSession.abilityCooldownSession().Rollback(cooldownReservation)
		r.registry.mutex.Unlock()
		return req.reject("repulsion release unavailable")
	}
	previousManaPoint := peerSession.deployedManaPoint()
	err = peerSession.stopPlayerMovement(abilityStartTime)
	if err == nil {
		err = peerSession.setDeployedManaPoints(remainingManaPoint)
	}
	if err != nil {
		peerSession.abilityCooldownSession().Rollback(cooldownReservation)
		peerSession.abilityReleaseSession().Rollback(releaseReservation)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("heroRepulsionCommit: %w", err)
	}
	peerSession.areaBasicGeneration++
	schedule := heroRepulsionSchedule{
		runtime: r, packet: req.packet, sessionKey: sessionKey,
		generation:        peerSession.generation,
		areaGeneration:    peerSession.areaBasicGeneration,
		sourceObjectID:    req.command.Common.ObjectID,
		creatureIndex:     peerSession.deployedCreatureIndex,
		previousManaPoint: previousManaPoint,
		center:            game.Vec3(peerSession.playerPosition), creature: creature,
		definition: projected, damage: damage,
		cooldownReservation: cooldownReservation,
		releaseReservation:  releaseReservation, releasePacket: releasePacket,
		wave: &repulsionWave{collidedObjects: make(map[uint32]struct{})},
	}
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()
	// The first simulation frame can hit. Publish the accepted cast and its
	// muzzle/ring before any scheduled contact changes reach the client.
	err = req.packet.AfterResponseCommit(schedule.arm)
	if err != nil {
		schedule.fail(err)
		return nil, fmt.Errorf("heroRepulsionSchedule: %w", err)
	}
	return append([][]byte{ackPacket}, startPackets...), nil
}
