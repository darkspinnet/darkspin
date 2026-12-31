package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
)

type arenaFireCharge struct {
	phase      fireTempestPassivePhase
	deadline   time.Time
	slot       uint8
	isAttached bool
}

func (e *gameplaySessionRegistry) retireArenaFireChargeLocked(match *arenaMatchState, gameID, objectID uint32) {
	charge := match.abilityWorld.fireCharges[objectID]
	delete(match.abilityWorld.fireCharges, objectID)
	if charge != nil && charge.isAttached {
		charge.detachLocked(e, match, gameID, objectID)
	}
}

func (e *arenaFireCharge) detachLocked(registry *gameplaySessionRegistry, match *arenaMatchState, gameID, objectID uint32) {
	match.effectPool.Release(objectID, e.slot)
	e.isAttached = false
	packet, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
		Slot: e.slot + 1, ObjectID: objectID, IsRemovalRequested: true, IsHardStop: true,
	})
	if err != nil {
		if registry.logger != nil {
			registry.logger.Printf("Arena fire charge removal failed object=%d: %v", objectID, err)
		}
		return
	}
	registry.queueArenaForcePulsePacketsLocked(gameID, [][]byte{packet})
}

func (e gameplayPendingRuntime) pollArenaPassives(packet raknet.Packet) error {
	e.registry.mutex.Lock()
	owner, isFound := e.registry.sessions[packet.Address.String()]
	match := e.registry.arenaMatches[owner.binding.GameID]
	if !isFound || owner.binding.Mode != game.ModeArena || !owner.isArenaCombatActive ||
		match == nil || !match.isCombatActive || match.random == nil || match.effectPool == nil {
		e.registry.mutex.Unlock()
		return nil
	}
	if world := match.abilityWorld; world != nil {
		for sourceID, group := range world.droneGroups {
			source, isPresent := e.registry.sessions[group.ownerKey]
			if !isPresent || source.generation != group.generation || source.binding.GameID != owner.binding.GameID ||
				!source.isArenaCombatActive || source.isRejoinPending || source.deployedObjectID != sourceID ||
				source.deployedHitPoint() <= 0 || !source.hasActivePassive(util.HashID("FieldMedicPassive"), e.now()) {
				e.registry.retireArenaDronesLocked(match, owner.binding.GameID, sourceID)
			}
		}
		for sourceID, marks := range world.sentinelMarks {
			source, isPresent := e.registry.sessions[marks.ownerKey]
			if !isPresent || source.generation != marks.generation || source.binding.GameID != owner.binding.GameID ||
				!source.isArenaCombatActive || source.deployedObjectID != sourceID || source.deployedHitPoint() <= 0 {
				world.retireMarksLocked(sourceID)
			}
		}
	}
	var impacts []*arenaAbilityTargets
	// One failing hero is reported; the passives of the others still advance.
	var pollErr error
	for key, member := range e.registry.sessions {
		if member.binding.Mode != game.ModeArena || member.binding.GameID != owner.binding.GameID ||
			!member.isArenaCombatActive || member.isRejoinPending || member.deployedHitPoint() <= 0 ||
			(member.binding.UserID != owner.binding.UserID && member.binding.BotOwnerUserID != owner.binding.UserID) {
			continue
		}
		if member.hasActivePassive(util.HashID("FieldMedicPassive"), e.now()) {
			droneImpacts, err := e.advanceArenaDronesLocked(key, member, match, packet.SourceTime)
			impacts = append(impacts, droneImpacts...)
			pollErr = errors.Join(pollErr, err)
			continue
		}
		if member.hasActivePassive(util.HashID("EnergySentinelPassive"), e.now()) {
			pollErr = errors.Join(pollErr, e.advanceArenaMarksLocked(key, member, match, packet.SourceTime))
			continue
		}
		if member.hasActivePassive(util.HashID("TrapperStealthModifier"), e.now()) {
			pollErr = errors.Join(pollErr, e.advanceArenaStealthLocked(key, member))
			continue
		}
		if !member.hasActivePassive(util.HashID("FireTempestPassive"), e.now()) {
			if match.abilityWorld != nil && match.abilityWorld.fireCharges[member.deployedObjectID] != nil {
				e.registry.retireArenaFireChargeLocked(match, owner.binding.GameID, member.deployedObjectID)
			}
			continue
		}
		impact, err := e.advanceArenaFireLocked(key, member, match, packet.SourceTime)
		if impact != nil {
			impacts = append(impacts, impact)
		}
		pollErr = errors.Join(pollErr, err)
	}
	e.registry.mutex.Unlock()
	for _, impact := range impacts {
		impact.finish()
	}
	if pollErr != nil {
		return fmt.Errorf("arenaPassive: %w", pollErr)
	}
	return nil
}

// Chunk 392 waits for a nearby enemy after charging, then samples the area
// again at impact. Leaving during the wind-up can avoid the explosion.
func (e gameplayPendingRuntime) advanceArenaFireLocked(key string, member gameplayPeerSession,
	match *arenaMatchState, timestamp uint64,
) (*arenaAbilityTargets, error) {
	gameID, objectID := member.binding.GameID, member.deployedObjectID
	world, err := e.registry.arenaAbilityWorldLocked(gameID)
	if err != nil {
		return nil, fmt.Errorf("chargeWorld: %w", err)
	}
	if world.fireCharges == nil {
		world.fireCharges = make(map[uint32]*arenaFireCharge)
	}
	now := e.now()
	charge := world.fireCharges[objectID]
	if charge != nil && now.Before(charge.deadline) {
		return nil, nil
	}
	definition := member.fireTempestDefinitionAt(now)
	if charge == nil || charge.phase == fireTempestRearming {
		slot, isAllocated := match.effectPool.Allocate(objectID)
		if !isAllocated {
			return nil, nil
		}
		packet, encodeErr := raknet.MarshalApplication(raknet.AttachedEffectMessage{
			Slot: slot + 1, ObjectID: objectID, Asset: util.HashID(definition.ActivationEffectName), IsForceAttached: true,
		})
		if encodeErr != nil {
			match.effectPool.Release(objectID, slot)
			return nil, fmt.Errorf("chargeEffect: %w", encodeErr)
		}
		world.fireCharges[objectID] = &arenaFireCharge{phase: fireTempestCharging, slot: slot,
			isAttached: true, deadline: now.Add(member.fireTempestChargeDurationAt(now))}
		e.registry.queueArenaForcePulsePacketsLocked(gameID, [][]byte{packet})
		return nil, nil
	}
	err = member.advancePlayerPosition(now, raknet.Vector3{})
	if err != nil {
		return nil, fmt.Errorf("chargePose: %w", err)
	}
	e.registry.sessions[key] = member
	runtime := e.action.ability
	runtime.effectPool, runtime.damage.effectPool = match.effectPool, match.effectPool
	targets := e.registry.abilityTargetsLocked(runtime, member, definition, timestamp).(*arenaAbilityTargets)
	creature := member.projectPassiveCreature(member.deployedCreatureIndex, now)
	plan, err := zoneability.PlanFixedArea(targets, objectID, game.Vec3(member.playerPosition), creature, definition)
	if err != nil {
		return nil, fmt.Errorf("chargePlan: %w", err)
	}
	eligible := plan.Target[:0]
	for _, target := range plan.Target {
		if zoneability.IsHostileTarget(target) && !targets.isIntangible(target.Plan.ObjectID, now) {
			eligible = append(eligible, target)
		}
	}
	plan.Target = eligible
	if charge.phase != fireTempestHitPending {
		if len(eligible) == 0 {
			charge.deadline = now.Add(fireTempestTargetPoll)
			return nil, nil
		}
		charge.detachLocked(e.registry, match, gameID, objectID)
		charge.phase, charge.deadline = fireTempestHitPending, now.Add(fireTempestHitDelay)
		return nil, nil
	}
	charge.phase, charge.deadline = fireTempestRearming, now.Add(fireTempestRearmDuration)
	if member.isOverdriveActiveAt(now) {
		charge.deadline = now.Add(time.Second)
	}
	results, err := zoneability.CommitArea(match.random, targets, plan, creature, member.binding.Difficulty, runtime.program.Critical)
	if err != nil {
		return targets, fmt.Errorf("chargeDamage: %w", err)
	}
	impact := campaignPointBlankImpact{assetName: definition.ImpactEffectName, attackerID: objectID, source: member.playerPosition}
	packets, err := targets.packetsWithEffects(results, impact.marshal, true)
	if err != nil {
		return targets, fmt.Errorf("chargeHit: %w", err)
	}
	e.registry.queueArenaForcePulsePacketsLocked(gameID, packets)
	var victimIDs []uint32
	for _, result := range results {
		if !result.Damage.IsDefeated && !result.Damage.IsDamageImmune && !result.Damage.IsShieldStarted && !result.Damage.IsTurtleStarted {
			victimIDs = append(victimIDs, result.Damage.ObjectID)
		}
	}
	plan.Definition.StatusKind = sim.AbilityStatusKindStun
	plan.Definition.StatusDuration = fireTempestStunDuration
	plan.Definition.RootModifierID = util.HashID("FireTempestStunModifier")
	statusPackets, err := runtime.applyArenaTargetStatusLocked(key, member.generation, objectID, timestamp, plan, victimIDs)
	if err != nil {
		return targets, fmt.Errorf("chargeStun: %w", err)
	}
	e.registry.queueArenaForcePulsePacketsLocked(gameID, statusPackets)
	return targets, nil
}
