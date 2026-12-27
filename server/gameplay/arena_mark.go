package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
)

type arenaSentinelMarks struct {
	ownerKey   string
	generation uint64
	nextPoll   time.Time
	rank       uint32
	slots      [3]*arenaHitStatus
}

func arenaMarkIncrease(statuses map[arenaHitStatusKey]*arenaHitStatus) float32 {
	status := statuses[arenaHitStatusKey{modifierID: util.HashID("EnergySentinelVulnerability")}]
	if status == nil || status.isRetired {
		return 0
	}
	return status.physicalIncrease
}

func (e *arenaHitStatus) removeMarkLocked() {
	if e == nil || e.isRetired {
		return
	}
	if e.companionWorld != nil {
		e.retire(nil)
		return
	}
	member, isFound := e.runtime.registry.sessions[e.targetKey]
	e.retire(&member)
	if isFound {
		e.runtime.registry.sessions[e.targetKey] = member
	}
}

func (e *arenaAbilityWorld) retireMarksLocked(sourceID uint32) {
	marks := e.sentinelMarks[sourceID]
	if marks == nil {
		return
	}
	delete(e.sentinelMarks, sourceID)
	for _, status := range marks.slots {
		status.removeMarkLocked()
	}
}

// Build 103 chunks 263 and 535 rotate unique marks every four seconds.
// Vacant slots can acquire a target without resetting the other slots.
func (e gameplayPendingRuntime) advanceArenaMarksLocked(key string, source gameplayPeerSession, match *arenaMatchState, timestamp uint64) error {
	world, err := e.registry.arenaAbilityWorldLocked(source.binding.GameID)
	if err != nil {
		return fmt.Errorf("markWorld: %w", err)
	}
	now := e.now()
	sourceID := source.deployedObjectID
	rank, limit := uint32(1), 1
	if source.isOverdriveActiveAt(now) {
		rank, limit = 3, 3
	}
	if world.sentinelMarks == nil {
		world.sentinelMarks = make(map[uint32]*arenaSentinelMarks)
	}
	marks := world.sentinelMarks[sourceID]
	if marks == nil || marks.rank != rank {
		world.retireMarksLocked(sourceID)
		marks = &arenaSentinelMarks{rank: rank, ownerKey: key, generation: source.generation}
		world.sentinelMarks[sourceID] = marks
	}
	if now.Before(marks.nextPoll) {
		return nil
	}
	marks.nextPoll = now.Add(energySentinelPollDelay)
	isFull := true
	for _, status := range marks.slots[:limit] {
		if status == nil || status.isRetired || !now.Before(status.expiresAt) {
			isFull = false
			break
		}
	}
	if isFull {
		return nil
	}
	err = source.advancePlayerPosition(now, raknet.Vector3{})
	if err != nil {
		return fmt.Errorf("markPose: %w", err)
	}
	e.registry.sessions[key] = source
	targets := arenaAbilityTargets{runtime: e.action.ability, source: source, timestamp: timestamp}
	var candidates []uint32
	for _, target := range targets.LiveSnapshots() {
		id := target.Plan.ObjectID
		if !zoneability.IsHostileTarget(target) || targets.isIntangible(id, now) ||
			target.Plan.Position.Sub(game.Vec3(source.playerPosition)).Length() >= energySentinelSearchRadius+target.Plan.SpatialRadius() {
			continue
		}
		_, hero, isHero := targets.member(id)
		if isHero {
			if hero.isArenaStealthed() || hero.isHeroDebuffImmune(id) {
				continue
			}
		} else if world.combatPets[id] == nil && world.sprites[id] == nil {
			continue
		}
		candidates = append(candidates, id)
	}
	for i, previous := range marks.slots[:limit] {
		if previous != nil && !previous.isRetired && now.Before(previous.expiresAt) {
			continue
		}
		var selected *arenaHitStatus
		for len(candidates) > 0 {
			index, drawErr := match.random.Index(uint32(len(candidates)))
			if drawErr != nil {
				return fmt.Errorf("markDraw: %w", drawErr)
			}
			id := candidates[index]
			candidates[index] = candidates[len(candidates)-1]
			candidates = candidates[:len(candidates)-1]
			if previous != nil && !previous.isRetired && previous.objectID == id {
				selected = previous
				break
			}
			selected, err = targets.attachArenaMarkLocked(world, id, rank)
			if err != nil {
				return fmt.Errorf("markAttach: %w", err)
			}
			if selected != nil {
				break
			}
		}
		if previous != selected {
			previous.removeMarkLocked()
		}
		marks.slots[i] = selected
		if selected != nil {
			selected.expiresAt = now.Add(energySentinelTargetSwitchDelay)
		}
	}
	return nil
}

func (e arenaAbilityTargets) attachArenaMarkLocked(world *arenaAbilityWorld, objectID, rank uint32) (*arenaHitStatus, error) {
	key, recipient, isHero := e.member(objectID)
	status := &arenaHitStatus{runtime: e.runtime, gameID: e.source.binding.GameID, targetKey: key,
		objectID: objectID, sourceObjectID: e.source.deployedObjectID, rank: rank, stackCount: 1,
		kind: sim.AbilityStatusKindPhysicalVulnerability, modifierID: util.HashID("EnergySentinelVulnerability"),
		physicalIncrease: 0.15}
	if rank == 3 {
		status.physicalIncrease = 0.30
	}
	statuses := world.companionStatuses[objectID]
	if isHero {
		status.index = recipient.deployedCreatureIndex
		if status.index >= uint32(len(recipient.binding.Creatures)) {
			return nil, nil
		}
		status.noun = recipient.binding.Creatures[status.index].Noun
		status.generation, status.transportGeneration, status.squad = recipient.generation, recipient.transportGeneration, recipient.squad
		statuses = recipient.arenaHitStatuses
	} else {
		status.companionWorld = world
	}
	if statuses[status.key()] != nil {
		return nil, nil
	}
	instanceID, err := e.runtime.modifierPool.Allocate()
	if err != nil {
		return nil, fmt.Errorf("markAllocate: %w", err)
	}
	status.instanceID = instanceID
	packet, err := effectraknet.ModifierCreate(effectraknet.ModifierCreateRequest{
		SourceObjectID: status.sourceObjectID, TargetObjectID: objectID, ModifierID: status.modifierID,
		InstanceID: instanceID, Rank: rank, IsIndefinite: true, Timestamp: e.timestamp})
	if err != nil {
		return nil, status.discard("markCreate", err)
	}
	if !isHero {
		status.attachCompanionLocked([][]byte{packet})
		return status, nil
	}
	if recipient.arenaHitStatuses == nil {
		recipient.arenaHitStatuses = make(map[arenaHitStatusKey]*arenaHitStatus)
	}
	recipient.arenaHitStatuses[status.key()] = status
	status.queue(&recipient, [][]byte{packet})
	e.runtime.registry.sessions[key] = recipient
	return status, nil
}
