package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/zone"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

// DeployModifier's authored knockbackRadius is 3.
const heroSwapKnockbackRadius = float32(3)
const heroSwapKnockbackDistance = float32(4)
const heroSwapKnockbackSpeed = float32(12)
const heroSwapExtraRecovery = 200 * time.Millisecond
const surefootedNPCAffixModifierName = "Surefooted_NPCAffixModifier"

type gameplaySwitchLandingStep struct {
	arrival gameplaySwitchArrivalStep
}

func (e *gameplaySwitchArrivalStep) scheduleTargetRefresh() {
	if e.packet.ScheduleFunc == nil {
		return
	}
	err := e.packet.ScheduleFunc(heroArrivalLockDuration, e.refreshTargets)
	if err != nil && e.runtime.logger != nil {
		e.runtime.logger.Printf("RakNet hero swap target refresh failed target=%d: %v", e.targetObjectID, err)
	}
}

func (e *gameplaySwitchArrivalStep) refreshTargets() ([][]byte, error) {
	registry := e.runtime.registry
	registry.mutex.RLock()
	member, isFound := registry.sessions[e.sessionKey]
	isCurrent := isFound && member.generation == e.generation && member.deployedObjectID == e.targetObjectID &&
		member.zone != nil && !member.isZoneTerminal() && member.deployedHitPoint() > 0
	registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	packets, err := e.runtime.damage.refreshNPCTargets(e.packet, e.sessionKey, e.generation,
		e.timestamp+uint64(heroArrivalLockDuration/time.Millisecond))
	if err != nil {
		return nil, fmt.Errorf("swapTargetRefresh: %w", err)
	}
	return packets, nil
}

func (e gameplaySwitchLandingStep) produce() ([][]byte, error) {
	return e.arrival.runtime.heroSwapArrivalKnockback(
		e.arrival.packet, e.arrival.sessionKey, e.arrival.generation,
		e.arrival.targetObjectID,
		e.arrival.timestamp+uint64(heroArrivalKnockbackDelay/time.Millisecond),
	)
}

func (e gameplaySwitchArrivalStep) scheduleLanding() {
	landing := gameplaySwitchLandingStep{arrival: e}
	if e.packet.ScheduleFunc == nil {
		if e.runtime.logger != nil {
			e.runtime.logger.Printf("RakNet hero swap landing schedule unavailable target=%d", e.targetObjectID)
		}
		return
	}
	err := e.packet.ScheduleFunc(heroArrivalKnockbackDelay, landing.produce)
	if err != nil && e.runtime.logger != nil {
		e.runtime.logger.Printf("RakNet hero swap landing schedule failed target=%d: %v", e.targetObjectID, err)
	}
}

type gameplaySwitchKnockbackResetStep struct {
	runtime          gameplaySwitchRuntime
	world            *zone.Zone
	sessionKey       string
	generation       uint64
	positionRevision uint64
	landing          zonenpc.ForcedMovementEvent
}

func (e gameplaySwitchKnockbackResetStep) produce() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	defer e.runtime.registry.mutex.RUnlock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation &&
		peerSession.zone == e.world && e.world != nil && e.world.NPCs() != nil
	if !isCurrent {
		return nil, nil
	}
	target, isTargetFound := peerSession.zone.NPCs().LiveNPC(e.landing.Plan.TargetObjectID)
	if !isTargetFound || target.PositionRevision != e.positionRevision {
		return nil, nil
	}
	packets, err := npcraknet.KnockbackLanding(e.landing.Plan.TargetObjectID, e.landing.Destination, e.landing.Timestamp, false)
	if err != nil {
		return nil, fmt.Errorf("swapKnockbackResetMarshal: %w", err)
	}
	peerSession.zone.PublishNPCForcedMovement(e.landing, peerSession.binding.UserID, e.generation)
	return packets, nil
}

func (r gameplaySwitchRuntime) heroSwapArrivalKnockback(
	packet raknet.Packet, sessionKey string, generation uint64,
	targetObjectID uint32, timestamp uint64,
) ([][]byte, error) {
	if r.registry == nil || sessionKey == "" || generation == 0 ||
		targetObjectID == 0 {
		return nil, fmt.Errorf("swap knockback input invalid")
	}
	r.registry.mutex.Lock()
	defer r.registry.mutex.Unlock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	if isFound && peerSession.binding.Mode == game.ModeArena && peerSession.generation == generation &&
		peerSession.deployedObjectID == targetObjectID && peerSession.isArenaCombatActive && peerSession.deployedHitPoint() > 0 {
		err := r.arenaDeployPushLocked(peerSession, timestamp)
		if err != nil {
			return nil, fmt.Errorf("arenaDeploy: %w", err)
		}
		return nil, nil
	}
	isCurrent := isFound && peerSession.generation == generation &&
		peerSession.deployedObjectID == targetObjectID &&
		peerSession.zone != nil && peerSession.zone.NPCs() != nil &&
		peerSession.zone.Navigation() != nil && peerSession.zone.Hero() != nil
	if !isCurrent {
		return nil, nil
	}
	hero, isHeroFound := peerSession.zone.Hero().Snapshot(
		peerSession.binding.UserID, generation,
	)
	if !isHeroFound || hero.ObjectID != targetObjectID {
		return nil, nil
	}
	packets := make([][]byte, 0)
	for _, target := range peerSession.zone.NPCs().LiveSnapshots() {
		if !isHeroSwapKnockbackTarget(target, hero.Position) {
			continue
		}
		if target.Plan.NPCProfile.NPCType == 2 {
			continue
		}
		if target.IsMutationKnockbackImmune() || target.HasAffixModifier(surefootedNPCAffixModifierName) {
			r.registry.queueControlImmunityLocked(&peerSession, targetObjectID, target.Plan.ObjectID)
			continue
		}
		isBlocked, isImmune := peerSession.zone.NPCs().TemplateKnockbackBlock(target.Plan.ObjectID, r.now(), peerSession.binding.Mode == game.ModeChain)
		if isBlocked {
			if isImmune {
				r.registry.queueControlImmunityLocked(&peerSession, targetObjectID, target.Plan.ObjectID)
			}
			continue
		}
		desired := knockbackDestination(hero.Position, target.Plan.Position, heroSwapKnockbackDistance)
		destination, isDestinationFound, err := zoneaction.NPCKnockbackDestination(
			peerSession.zone.Navigation(), target.Plan.Position, desired,
			max(target.NavigationRadius(), float32(0.25)), target.Navigation,
		)
		if err != nil {
			return packets, fmt.Errorf("swapKnockbackDestination[%d]: %w", target.Plan.ObjectID, err)
		}
		if !isDestinationFound {
			continue
		}
		interruptionPackets, err :=
			r.registry.interruptCampaignNPCForForcedMovementLocked(
				sessionKey, &peerSession, target.Plan.ObjectID,
			)
		if err != nil {
			return packets, fmt.Errorf(
				"swapKnockbackInterrupt[%d]: %w", target.Plan.ObjectID, err,
			)
		}
		packets = append(packets, interruptionPackets...)
		plan := zonenpc.AttackPlan{
			SourceObjectID: targetObjectID,
			TargetObjectID: target.Plan.ObjectID,
			SourcePosition: hero.Position,
			TargetPosition: target.Plan.Position,
			Profile: zonenpc.ActionProfile{
				ModifierName:               "Deploy_Knockback",
				ForcedMovementSpeed:        heroSwapKnockbackSpeed,
				ForcedMovementDistance:     heroSwapKnockbackDistance,
				ForcedMovementReactionName: "react_knockback",
			},
		}
		movementPackets, err := npcraknet.ForcedMovement(
			plan, destination, timestamp,
		)
		if err != nil {
			return packets, fmt.Errorf(
				"swapKnockbackMarshal[%d]: %w", target.Plan.ObjectID, err,
			)
		}
		movementDuration := basicKnockbackTravel(plan, destination)
		jump, isNativeJump := plan.Profile.NativeForcedJump()
		if !isNativeJump {
			return packets, errors.New("missing deploy knockback profile")
		}
		recovery := jump.Outro + heroSwapExtraRecovery
		err = peerSession.zone.NPCs().BeginForcedJump(plan, destination, r.now(), movementDuration, recovery)
		if err != nil {
			return packets, fmt.Errorf(
				"swapKnockbackMove[%d]: %w", target.Plan.ObjectID, err,
			)
		}
		peerSession.zone.PublishNPCForcedMovement(
			zonenpc.ForcedMovementEvent{
				Plan: plan, Destination: destination, Timestamp: timestamp,
			},
			peerSession.binding.UserID, generation,
		)
		packets = append(packets, movementPackets...)
		moved, isMovedFound := peerSession.zone.NPCs().LiveNPC(target.Plan.ObjectID)
		if !isMovedFound {
			continue
		}
		landing := zonenpc.ForcedMovementEvent{
			Plan: plan, Destination: destination, IsLanding: true,
			Timestamp: timestamp + uint64(movementDuration/time.Millisecond),
		}
		reset := gameplaySwitchKnockbackResetStep{
			runtime: r, world: peerSession.zone, sessionKey: sessionKey, generation: generation,
			positionRevision: moved.PositionRevision, landing: landing,
		}
		resetScheduleErr := errors.New("schedule unavailable")
		if packet.ScheduleFunc != nil {
			resetScheduleErr = packet.ScheduleFunc(max(time.Millisecond, movementDuration), reset.produce)
		}
		if resetScheduleErr == nil {
			continue
		}
		resetPacket, resetErr := npcraknet.ResetAnimation(
			target.Plan.ObjectID, timestamp,
		)
		if resetErr != nil {
			return packets, fmt.Errorf(
				"swapKnockbackResetFallback[%d]: %w",
				target.Plan.ObjectID, resetErr,
			)
		}
		packets = append(packets, resetPacket)
		landing.Timestamp = timestamp
		peerSession.zone.PublishNPCForcedMovement(landing, peerSession.binding.UserID, generation)
		if r.logger != nil {
			r.logger.Printf(
				"RakNet hero swap knockback reset sent immediately target=%d schedule_error=%v",
				target.Plan.ObjectID, resetScheduleErr,
			)
		}
	}
	return packets, nil
}

func (r gameplaySwitchRuntime) arenaDeployPushLocked(source gameplayPeerSession, timestamp uint64) error {
	targets := arenaAbilityTargets{
		source: source, timestamp: timestamp,
		runtime: campaignAbilityCommandRuntime{registry: r.registry, program: r.program, modifierPool: r.modifierPool,
			effectPool: r.effectPool, now: r.now, logger: r.logger},
	}
	center := game.Vec3(source.playerPosition)
	var targetIDs []uint32
	for _, member := range r.registry.sessions {
		if member.binding.GameID != source.binding.GameID || member.binding.Mode != game.ModeArena ||
			member.binding.Team == source.binding.Team || member.isHeroIntangible(r.now()) || member.isHeroArrivalProtected(r.now()) {
			continue
		}
		target, isFound := targets.NPC(member.deployedObjectID)
		if isFound && target.Plan.Position.Sub(center).Length() <= heroSwapKnockbackRadius+target.Plan.NPCProfile.FootprintRadius {
			targetIDs = append(targetIDs, member.deployedObjectID)
		}
	}
	packets, err := targets.applyArenaPushesLocked(source.deployedObjectID, center, targetIDs, "Deploy_Knockback")
	r.registry.queueFieldMedicRealmPacketsLocked(nil, source.binding.GameID, packets)
	if err != nil {
		return fmt.Errorf("deployPush: %w", err)
	}
	return nil
}

func isHeroSwapKnockbackTarget(
	target zonenpc.Snapshot, center game.Vec3,
) bool {
	if target.Faction != zonenpc.FactionNonPlayerAligned ||
		!target.IsPublished || target.IsDefeated || target.Plan.IsFixture {
		return false
	}
	contactRadius := heroSwapKnockbackRadius +
		max(float32(0), target.Plan.NPCProfile.FootprintRadius)
	return target.Plan.Position.Sub(center).Length() <= contactRadius
}
