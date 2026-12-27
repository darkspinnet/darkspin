package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

type arenaRepulsionReset struct {
	registry       *gameplaySessionRegistry
	gameID         uint32
	targetKey      string
	generation     uint64
	objectID       uint32
	motionRevision uint64
	readyAt        time.Time
	timestamp      uint64
}

// Registry lock is held on entry and released before returning. The normal
// repulsion schedule retains its authored hit and release times.
func (e heroRepulsionPulse) hitArenaLocked(peerSession gameplayPeerSession) ([][]byte, error) {
	match := e.runtime.registry.arenaMatches[peerSession.binding.GameID]
	if match == nil || !match.isCombatActive || match.navigation == nil || e.runtime.registry.timer == nil {
		e.runtime.registry.mutex.Unlock()
		return nil, errors.New("Arena repulsion world unavailable")
	}
	timestamp := e.timestamp()
	targets := e.runtime.registry.abilityTargetsLocked(
		e.runtime, peerSession, e.definition, timestamp,
	).(*arenaAbilityTargets)
	packets := make([][]byte, 0)
	reflectionPackets, err := e.reflectProjectilesLocked(&peerSession)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaRepulsionReflect: %w", err)
	}
	packets = append(packets, reflectionPackets...)
	snapshots := make([]zonenpc.Snapshot, 0)
	for _, target := range targets.LiveSnapshots() {
		if !e.contact(target.Plan.ObjectID, target.Plan.Position, target.Plan.NPCProfile.FootprintRadius) ||
			targets.isIntangible(target.Plan.ObjectID, e.runtime.now()) {
			continue
		}
		snapshots = append(snapshots, target)
		key, victim, isFound := targets.member(target.Plan.ObjectID)
		if !isFound || victim.isHeroDamageImmune(e.runtime.now()) || victim.isEnemyRootActive(e.runtime.now()) || victim.isArenaBanished(e.runtime.now()) {
			continue
		}
		desired := knockbackDestination(e.center, target.Plan.Position, repulsionKnockbackDistance)
		destination, isReachable, err := navigationClippedMovementDestination(match.navigation, target.Plan.Position, desired,
			victim.deployedCampaignNavigationRadius())
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("arenaRepulsionLanding: %w", err)
		}
		if !isReachable {
			continue
		}
		plan := zonenpc.AttackPlan{
			SourceObjectID: e.sourceObjectID, TargetObjectID: target.Plan.ObjectID,
			SourcePosition: e.center, TargetPosition: target.Plan.Position,
			Profile: zonenpc.ActionProfile{ModifierName: "KnockbackModifier", ForcedMovementSpeed: repulsionKnockbackSpeed,
				ForcedMovementDistance:     repulsionKnockbackDistance,
				ForcedMovementReactionName: "react_knockback"},
		}
		movementPackets, err := npcraknet.ForcedMovement(plan, destination, timestamp)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("arenaRepulsionMovePacket: %w", err)
		}
		travel := time.Duration(float64(destination.Sub(target.Plan.Position).Length()/repulsionKnockbackSpeed) * float64(time.Second))
		readyAt := e.runtime.now().Add(travel)
		err = victim.placeArenaJump(readyAt.Add(-travel), plan.TargetPosition, destination, travel)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("arenaRepulsionPosition: %w", err)
		}
		interrupted := victim.resetInterruptibleActionAdmission()
		if interrupted != nil {
			interrupted.Stop()
		}
		victim.campaignPlayerPursuitSession().Cancel()
		victim.heroKnockbackLanding = heroKnockbackLanding{
			objectID: target.Plan.ObjectID, readyAt: readyAt,
			holdUntil: readyAt.Add(repulsionKnockbackOutro), isNativeJump: true,
		}
		reset := arenaRepulsionReset{registry: e.runtime.registry, gameID: peerSession.binding.GameID,
			targetKey: key, generation: victim.generation, objectID: target.Plan.ObjectID,
			motionRevision: victim.playerMotionRevision(), readyAt: readyAt,
			timestamp: timestamp + uint64(travel/time.Millisecond)}
		resetDelay := max(time.Millisecond, travel)
		cancel, scheduleErr := e.runtime.registry.timer.Schedule(resetDelay, reset.finish)
		if scheduleErr == nil && cancel == nil {
			scheduleErr = errors.New("repulsion reset cancellation unavailable")
		}
		if scheduleErr != nil {
			if cancel != nil {
				cancel()
			}
			victim.heroKnockbackLanding = heroKnockbackLanding{}
			victim.advanceJump(readyAt)
			resetPacket, resetErr := npcraknet.ResetAnimation(target.Plan.ObjectID, timestamp)
			if resetErr != nil {
				e.runtime.registry.mutex.Unlock()
				return nil, fmt.Errorf("arenaRepulsionReset: %w", errors.Join(scheduleErr, resetErr))
			}
			movementPackets = append(movementPackets, resetPacket)
		}
		e.runtime.registry.sessions[key] = victim
		e.runtime.registry.interruptArenaGravityLocked(victim)
		packets = append(packets, movementPackets...)
	}
	results := make([]zoneability.AreaResult, 0)
	if e.damage.Maximum > 0 && len(snapshots) > 0 {
		plan := zoneability.AreaPlan{SourceObjectID: e.sourceObjectID,
			AbilityID: util.HashID(e.definition.Name), Definition: e.definition,
			Damage: e.damage, Center: e.center, Target: snapshots}
		random, err := e.runtime.registry.abilityRandomLocked(peerSession)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("arenaRepulsionRandom: %w", err)
		}
		results, err = zoneability.CommitArea(random, targets, plan, e.creature,
			peerSession.binding.Difficulty, e.runtime.program.Critical)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("arenaRepulsionDamage: %w", err)
		}
	}
	if e.definition.StatusKind == sim.AbilityStatusKindSlow && len(snapshots) > 0 {
		objectIDs := make([]uint32, 0, len(snapshots))
		for _, snapshot := range snapshots {
			objectIDs = append(objectIDs, snapshot.Plan.ObjectID)
		}
		statusPlan := zoneability.AreaPlan{SourceObjectID: e.sourceObjectID,
			AbilityID: util.HashID(e.definition.Name), Definition: e.definition}
		statusPackets, err := e.runtime.applyArenaTargetStatusLocked(e.sessionKey,
			e.generation, e.sourceObjectID, timestamp, statusPlan, objectIDs)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("arenaRepulsionSlow: %w", err)
		}
		packets = append(packets, statusPackets...)
	}
	e.runtime.registry.mutex.Unlock()
	damagePackets, err := targets.packets(results)
	if err != nil {
		targets.finish()
		return nil, fmt.Errorf("arenaRepulsionPublish: %w", err)
	}
	packets = append(packets, damagePackets...)
	targets.finish()
	return packets, nil
}

func (e arenaRepulsionReset) finish() {
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	member, isFound := e.registry.sessions[e.targetKey]
	if !isFound || member.binding.Mode != game.ModeArena || member.binding.GameID != e.gameID ||
		member.generation != e.generation || member.deployedObjectID != e.objectID ||
		member.playerMotionRevision() != e.motionRevision || member.heroKnockbackLanding.readyAt != e.readyAt {
		return
	}
	member.advanceJump(e.readyAt)
	member.heroKnockbackLanding.isLanded = true
	e.registry.sessions[e.targetKey] = member
	packet, err := npcraknet.ResetAnimation(e.objectID, e.timestamp)
	if err != nil {
		if e.registry.logger != nil {
			e.registry.logger.Printf("Arena Repulsion Wave reset failed target=%d: %v", e.objectID, err)
		}
		return
	}
	e.registry.queueArenaForcePulsePacketsLocked(e.gameID, [][]byte{packet})
}
