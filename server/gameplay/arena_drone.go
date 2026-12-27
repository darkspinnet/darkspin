package gameplay

import (
	"context"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// Build 103 FieldMedicPassive creates untargetable orbiters. They never
// enter the combat-pet target list or count toward round survival.
type arenaDroneGroup struct {
	ownerKey   string
	generation uint64
	objectIDs  []uint32
	shots      map[uint32]*arenaDroneShot
	nextPoll   time.Time
}

type arenaDroneShot struct {
	step       fieldMedicDroneAttackStep
	startedAt  time.Time
	isLaunched bool
}

func (e *gameplaySessionRegistry) retireArenaDronesLocked(match *arenaMatchState, gameID, sourceID uint32) {
	world := match.abilityWorld
	group := world.droneGroups[sourceID]
	if group == nil {
		return
	}
	delete(world.droneGroups, sourceID)
	for _, id := range group.objectIDs {
		if shot := group.shots[id]; shot != nil {
			e.cancelArenaDroneShotLocked(gameID, shot)
		}
		world.companion.Remove(id)
	}
	packet, err := raknet.MarshalApplication(raknet.ObjectDeleteMessage{ObjectID: group.objectIDs})
	if err != nil {
		if e.logger != nil {
			e.logger.Printf("Arena drone removal failed owner=%d: %v", sourceID, err)
		}
		return
	}
	e.queueArenaForcePulsePacketsLocked(gameID, [][]byte{packet})
}

func (e *gameplaySessionRegistry) cancelArenaDroneShotLocked(gameID uint32, shot *arenaDroneShot) {
	packets, isDeleted, err := shot.step.run.DeleteProjectile(context.Background())
	if err != nil || !isDeleted {
		shot.step.run.Stop()
		if err != nil && e.logger != nil {
			e.logger.Printf("Arena drone shot removal failed id=%d: %v", shot.step.projectileObjectID, err)
		}
		return
	}
	e.queueArenaForcePulsePacketsLocked(gameID, packets)
}

func (e gameplayPendingRuntime) spawnArenaDronesLocked(key string, member gameplayPeerSession, world *arenaAbilityWorld, count int) (*arenaDroneGroup, error) {
	first, err := world.objectIDSession.Reserve(uint32(count))
	if err != nil {
		return nil, fmt.Errorf("droneIDs: %w", err)
	}
	group := &arenaDroneGroup{ownerKey: key, generation: member.generation, shots: make(map[uint32]*arenaDroneShot)}
	var packets [][]byte
	for index := 0; index < count; index++ {
		id := first + uint32(index)
		created, err := member.spawnFieldMedicDroneActor(e.action.ability.program, world.companion, id, index, count)
		if err != nil {
			for _, actorID := range group.objectIDs {
				world.companion.Remove(actorID)
			}
			return nil, fmt.Errorf("droneSpawn: %w", err)
		}
		packets = append(packets, created...)
		group.objectIDs = append(group.objectIDs, id)
	}
	if world.droneGroups == nil {
		world.droneGroups = make(map[uint32]*arenaDroneGroup)
	}
	world.droneGroups[member.deployedObjectID] = group
	e.registry.queueArenaForcePulsePacketsLocked(member.binding.GameID, packets)
	return group, nil
}

func (e gameplayPendingRuntime) advanceArenaDronesLocked(key string, member gameplayPeerSession, match *arenaMatchState, timestamp uint64) ([]*arenaAbilityTargets, error) {
	gameID, sourceID := member.binding.GameID, member.deployedObjectID
	world, err := e.registry.arenaAbilityWorldLocked(gameID)
	if err != nil {
		return nil, fmt.Errorf("droneWorld: %w", err)
	}
	now := e.now()
	runtime := e.action.ability
	runtime.effectPool, runtime.damage.effectPool = match.effectPool, match.effectPool
	ability := runtime.program.SentryDroneLaser
	count := 1
	if member.isOverdriveActiveAt(now) {
		count = 3
		ability.MinimumDamage *= 2
		ability.MaximumDamage *= 2
	}
	group := world.droneGroups[sourceID]
	if group != nil && len(group.objectIDs) != count {
		e.registry.retireArenaDronesLocked(match, gameID, sourceID)
		group = nil
	}
	if group == nil {
		group, err = e.spawnArenaDronesLocked(key, member, world, count)
		if err != nil {
			return nil, fmt.Errorf("droneGroup: %w", err)
		}
	}
	var impacts []*arenaAbilityTargets
	isPollDue := !now.Before(group.nextPoll)
	if isPollDue {
		group.nextPoll = now.Add(250 * time.Millisecond)
	}
	for _, id := range group.objectIDs {
		shot := group.shots[id]
		if shot == nil && !isPollDue {
			continue
		}
		targets := e.registry.abilityTargetsLocked(runtime, member, ability, timestamp).(*arenaAbilityTargets)
		if shot != nil {
			isFinished, advanceErr := shot.advanceLocked(targets, match, now)
			if len(targets.hits) > 0 {
				impacts = append(impacts, targets)
			}
			if !isFinished && advanceErr == nil {
				continue
			}
			delete(group.shots, id)
			world.companion.ReleaseAttack(id, shot.step.plan.TargetObjectID)
			if advanceErr != nil {
				e.registry.cancelArenaDroneShotLocked(gameID, shot)
				return impacts, fmt.Errorf("droneAdvance: %w", advanceErr)
			}
			if !match.isCombatActive || world.droneGroups[sourceID] != group {
				break
			}
		}
		err = group.attackLocked(targets, match, id, now)
		if err != nil {
			return impacts, fmt.Errorf("droneAttack: %w", err)
		}
	}
	return impacts, nil
}

func (e *arenaDroneGroup) attackLocked(targets *arenaAbilityTargets, match *arenaMatchState, id uint32, now time.Time) error {
	member := targets.source
	world := match.abilityWorld
	owner, err := member.fieldMedicOwnerPosition(now)
	if err != nil {
		return fmt.Errorf("droneOwner: %w", err)
	}
	drone, isActive := world.companion.AdvanceOrbit(id, member.deployedObjectID, owner, now)
	if !isActive {
		return nil
	}
	snapshots := targets.visibleSnapshots()
	candidates := snapshots[:0]
	for _, target := range snapshots {
		delta := target.Plan.Position.Sub(drone.Position)
		if delta.Length() < droneSearchRadius+target.Plan.SpatialRadius() && isDroneTargetDirection(owner.Sub(drone.Position), delta) && !targets.isIntangible(target.Plan.ObjectID, now) {
			candidates = append(candidates, target)
		}
	}
	ability := targets.definition
	plan, isReserved, err := world.companion.ReserveActorAttack(id, candidates, ability.Range, now, ability.Cooldown)
	if err != nil {
		return fmt.Errorf("droneReserve: %w", err)
	}
	if !isReserved {
		return nil
	}
	shot, packets, err := targets.newArenaDroneShotLocked(match, drone, plan, now)
	if shot == nil || err != nil {
		world.companion.ReleaseAttack(id, plan.TargetObjectID)
		if err != nil {
			return fmt.Errorf("dronePrepare: %w", err)
		}
		return nil
	}
	e.shots[id] = shot
	targets.runtime.registry.queueArenaForcePulsePacketsLocked(member.binding.GameID, packets)
	return nil
}

func (e *arenaAbilityTargets) newArenaDroneShotLocked(match *arenaMatchState, drone zonecompanion.Actor, plan zonecompanion.Attack, now time.Time) (*arenaDroneShot, [][]byte, error) {
	target, isFound := e.NPC(plan.TargetObjectID)
	if !isFound {
		return nil, nil, nil
	}
	ability := e.definition
	launchAt := now.Add(ability.HitDelay)
	owner, err := e.source.fieldMedicOwnerPosition(launchAt)
	if err != nil {
		return nil, nil, fmt.Errorf("droneLaunch: %w", err)
	}
	plan.Position = drone.OrbitPosition(owner, launchAt)
	geometry, isFallback, err := abilityTargetProjectileGeometryLocked(e.runtime, e.source, target)
	if err != nil {
		return nil, nil, fmt.Errorf("droneGeometry: %w", err)
	}
	if isFallback && e.runtime.logger != nil {
		e.runtime.logger.Printf("Arena drone fallback geometry target=%d", plan.TargetObjectID)
	}
	geometry.ProjectileVolume = e.runtime.program.ProjectileDefinition(ability.ProjectileNoun, 0).CreatureVolumeFor(false)
	id, err := match.abilityWorld.objectIDSession.Reserve(1)
	if err != nil {
		return nil, nil, fmt.Errorf("droneProjectileID: %w", err)
	}
	step, packets, err := e.source.prepareDroneShot(ability, plan, drone, target, geometry, id, e.timestamp, match.random)
	if err != nil {
		return nil, nil, fmt.Errorf("droneShot: %w", err)
	}
	return &arenaDroneShot{step: step, startedAt: now}, packets, nil
}

func (e *arenaDroneShot) advanceLocked(targets *arenaAbilityTargets, match *arenaMatchState, now time.Time) (bool, error) {
	step := e.step
	elapsed := now.Sub(e.startedAt)
	ability := targets.definition
	gameID := targets.source.binding.GameID
	registry := targets.runtime.registry
	if !e.isLaunched {
		if elapsed < ability.HitDelay {
			return false, nil
		}
		packets, err := step.run.Advance(context.Background(), ability.HitDelay)
		if err != nil {
			return false, fmt.Errorf("laserLaunch: %w", err)
		}
		registry.queueArenaForcePulsePacketsLocked(gameID, packets)
		e.isLaunched = true
	}
	if elapsed < step.impactDeadline {
		return false, nil
	}
	target, isFound := targets.NPC(step.plan.TargetObjectID)
	collision := sim.ProjectileBoxCollision{Position: sim.Position(step.targetPosition)}
	health := step.plan.TargetHitPoint
	if isFound && !targets.isIntangible(step.plan.TargetObjectID, now) {
		health = target.HitPoint
		var err error
		collision, err = zonenpc.ResolveProjectileCollision(step.launchPosition, step.targetPosition, target.Plan.Position, step.travelDistance, step.geometry)
		if err != nil {
			return false, fmt.Errorf("laserContact: %w", err)
		}
	}
	isHit := collision.IsDirectHit
	if match.navigation != nil {
		projectile := targets.runtime.program.ProjectileDefinition(ability.ProjectileNoun, 0)
		contact, isBlocked, err := projectileWorldContact(match.navigation, step.launchPosition, collision.Position, projectile.OtherVolume)
		if err != nil {
			return false, fmt.Errorf("laserWorld: %w", err)
		}
		collision.Position = contact
		isHit = isHit && !isBlocked
	}
	facing := game.Vec3(collision.Position).Sub(step.plan.Position)
	if facing.Length() > 0 {
		facing = facing.Scale(1 / facing.Length())
	}
	packets, err := step.run.ResolveCollision(context.Background(), step.impactDeadline, isHit, isHit, health, step.damage, false, collision.Position, sim.Position(facing))
	if err != nil {
		return false, fmt.Errorf("laserResolve: %w", err)
	}
	registry.queueArenaForcePulsePacketsLocked(gameID, filterProjectileCombatPackets(packets))
	if !isHit {
		return true, nil
	}
	result, err := targets.Hit(zonenpc.HitRequest{SourceObjectID: step.plan.ObjectID, TargetObjectID: step.plan.TargetObjectID,
		Damage: step.damage, SourcePosition: &step.launchPosition, Metadata: zoneability.NPCDamageMetadata(ability)})
	if err != nil {
		return true, fmt.Errorf("laserDamage: %w", err)
	}
	updates, err := targets.packets([]zoneability.AreaResult{{Snapshot: target, Damage: result, Definition: ability}})
	if err != nil {
		return true, fmt.Errorf("laserPackets: %w", err)
	}
	registry.queueArenaForcePulsePacketsLocked(gameID, updates)
	return true, nil
}
