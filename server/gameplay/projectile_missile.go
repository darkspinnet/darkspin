package gameplay

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// MissileTempestBasic's authored validator keeps a live visible lock, otherwise
// searches ten meters ahead within 45 degrees, excluding destructibles.
func (e campaignProjectileSchedule) trackMissileTarget(
	member gameplayPeerSession, now time.Time,
) ([][]byte, error) {
	snapshot := e.run.Snapshot(now)
	if !snapshot.IsActive || snapshot.IsFrozen {
		return nil, nil
	}
	targetID := uint32(0)
	aim := sim.Position{}
	nearest := float32(10)
	enemies := e.runtime.registry.abilityTargetsLocked(e.runtime, member, e.definition, e.packet.SourceTime)
	candidates := nearbyTargets(enemies, game.Vec3(snapshot.Position), nearest)
	locked, isLockFound := enemies.NPC(snapshot.TargetObjectID)
	if isLockFound {
		// A lock is kept at any distance.
		candidates = append([]zonenpc.Snapshot{locked}, candidates...)
	}
	for _, target := range candidates {
		if !target.IsPublished || target.IsDefeated || target.HitPoint <= 0 ||
			target.Plan.IsFixture && target.Plan.ObjectID != snapshot.TargetObjectID ||
			target.Faction != zonenpc.FactionNonPlayerAligned ||
			target.IsSpawnStealthActive {
			continue
		}
		if member.zone != nil && member.zone.NPCs().IsStealthed(target.Plan.ObjectID) {
			continue
		}
		geometry, isFallback, err := abilityTargetProjectileGeometryLocked(e.runtime, member, target)
		if err != nil {
			return nil, fmt.Errorf("missileGeometry: %w", err)
		}
		// The shared geometry resolver supplies its conservative bounds when
		// authored bounds are absent; both aiming and collision use those bounds.
		if isFallback && geometry.TargetMinimum == geometry.TargetMaximum {
			continue
		}
		position := campaignProjectileAimPosition(target.Plan.Position,
			target.Plan.NPCProfile.FootprintRadius, geometry)
		if target.Plan.ObjectID == snapshot.TargetObjectID {
			targetID, aim = target.Plan.ObjectID, sim.Position(position)
			break
		}
		delta := position.Sub(game.Vec3(snapshot.Position))
		distance := delta.Length()
		if distance <= 0 || distance > nearest {
			continue
		}
		dot := delta.X*snapshot.Direction.X + delta.Y*snapshot.Direction.Y + delta.Z*snapshot.Direction.Z
		if dot/distance < float32(math.Cos(math.Pi/4)) {
			continue
		}
		if distance == nearest && targetID != 0 && target.Plan.ObjectID > targetID {
			continue
		}
		nearest, targetID, aim = distance, target.Plan.ObjectID, sim.Position(position)
	}
	packets, err := e.run.Retarget(now, targetID, aim, 6)
	if err != nil {
		return nil, fmt.Errorf("missileRetarget: %w", err)
	}
	return packets, nil
}

func (e campaignProjectileSchedule) isAreaImpact() bool {
	return e.projectile.Radius > 0 && (e.definition.Name == "MissileTempestBasic" || e.definition.Name == "FireRavagerActive")
}

func projectileAreaTargets(enemies zoneability.TargetReader, center game.Vec3, radius float32, at time.Time) []zonenpc.Snapshot {
	targets := make([]zonenpc.Snapshot, 0)
	arenaTargets, isArena := enemies.(*arenaAbilityTargets)
	for _, target := range enemies.LiveSnapshots() {
		if !zoneability.IsHostileTarget(target) || target.IsIntangibleAt(at) ||
			isArena && arenaTargets.isIntangible(target.Plan.ObjectID, at) {
			continue
		}
		// Build 103's GetObjectsInRadius tests the query sphere against
		// each object's spatial bound, including the noun's vertical extent.
		if !zonegeometry.ContainsSphereStrict(target.Plan.Position, center, radius+target.Plan.SpatialRadius()) {
			continue
		}
		targets = append(targets, target)
	}
	return targets
}

// Entered with the registry locked. The impact query owns all the damage for
// this shot. Creature contact only supplies the blast origin.
func (e campaignProjectileStep) produceProjectileAreaImpact(
	member gameplayPeerSession, position sim.Position, damage game.DamageRange,
) ([][]byte, error) {
	schedule := e.schedule
	radius, err := zoneability.ProjectAreaRadius(schedule.creature, schedule.projectile.Radius)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("areaImpactRadius: %w", err)
	}
	isMissile := schedule.definition.Name == "MissileTempestBasic"
	enemies := schedule.runtime.registry.abilityTargetsLocked(schedule.runtime, member, schedule.definition,
		schedule.packet.SourceTime+uint64(e.deadline/time.Millisecond))
	targets := projectileAreaTargets(enemies, game.Vec3(position), radius, schedule.runtime.now())
	if isMissile && len(targets) != 0 {
		// Build-103 chunk441 divides the raw weapon endpoints and primary
		// attribute coefficient before TakeDamage projects the snapshot.
		count := float32(len(targets))
		split := schedule.projectile
		split.IsWeaponDamageRange = false
		split.DamageCoefficient /= count
		damage, err = zoneability.ProjectDamage(schedule.creature, split,
			schedule.creature.MinimumWeaponDamage/count, schedule.creature.MaximumWeaponDamage/count)
		if err != nil {
			schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("missileSplitDamage: %w", err)
		}
	}
	plan := zoneability.AreaPlan{
		SourceObjectID: schedule.sourceObjectID, AbilityID: schedule.plan.AbilityID,
		Definition: schedule.projectile, Damage: damage,
		Center: game.Vec3(position), Target: targets,
	}
	random, err := schedule.runtime.registry.abilityRandomLocked(member)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("areaImpactRandom: %w", err)
	}
	if member.binding.Mode == game.ModeArena {
		schedule.runtime.registry.sessions[schedule.sessionKey] = member
	}
	results, err := zoneability.CommitArea(random,
		enemies, plan, schedule.creature, member.binding.Difficulty,
		schedule.runtime.program.Critical)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("areaImpactDamage: %w", err)
	}
	if arenaTargets, isArena := enemies.(*arenaAbilityTargets); isArena {
		member = schedule.runtime.registry.sessions[schedule.sessionKey]
		var packets [][]byte
		var resolveErr error
		if schedule.retirement != nil && schedule.retirement.flakContact != nil {
			packets, resolveErr = schedule.run.ResolveWorldCollision(context.Background(), e.deadline,
				true, position, schedule.retirement.flakContact.Direction)
		} else {
			packets, resolveErr = schedule.run.ResolveCollision(context.Background(), e.deadline,
				false, false, 0, schedule.plan.Damage.Maximum, false, position, sim.Position(schedule.facing))
		}
		e.finishFlightLocked(&member)
		schedule.runtime.registry.mutex.Unlock()
		arenaTargets.finish()
		if resolveErr != nil {
			return nil, fmt.Errorf("arenaMissileResolve: %w", resolveErr)
		}
		hitPackets, hitErr := arenaTargets.packets(results)
		if hitErr != nil {
			return nil, fmt.Errorf("arenaMissileHit: %w", hitErr)
		}
		return append(filterProjectileCombatPackets(packets), hitPackets...), nil
	}
	transitions := make([]campaignDamageTransition, 0, len(results))
	for _, result := range results {
		transition, transitionErr := member.applyCampaignDamageTransition(result.Damage)
		if transitionErr != nil {
			schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("missileTransition: %w", transitionErr)
		}
		transitions = append(transitions, transition)
	}
	packets, err := schedule.run.ResolveCollision(context.Background(), e.deadline,
		false, false, 0, schedule.plan.Damage.Maximum, false, position, sim.Position(schedule.facing))
	e.finishFlightLocked(&member)
	schedule.runtime.registry.sessions[schedule.sessionKey] = member
	schedule.runtime.registry.mutex.Unlock()
	if err != nil {
		return nil, fmt.Errorf("missileExplosion: %w", err)
	}
	resultPackets, err := schedule.runtime.damage.publishAreaResults(
		schedule.packet, schedule.sessionKey, schedule.generation, schedule.sourceObjectID,
		schedule.packet.SourceTime+uint64(e.deadline/time.Millisecond), schedule.binding,
		results, transitions, nil, false)
	if err != nil {
		return nil, fmt.Errorf("missilePublish: %w", err)
	}
	return append(filterProjectileCombatPackets(packets), resultPackets...), nil
}

func (e heroBurstStep) burstWorldContact(member gameplayPeerSession, endpoint sim.Position) (sim.Position, bool, error) {
	schedule := e.schedule
	origin := campaignProjectileLaunchPosition(schedule.shotSourcePositions[e.index],
		game.Vec3(schedule.shotTargetPositions[e.index]), member.deployedCampaignActorFootprintRadius())
	projectile := schedule.runtime.program.ProjectileDefinition(schedule.definition.ProjectileNoun, 0)
	mesh := schedule.runtime.registry.abilityNavigationLocked(member)
	contact, isBlocked, err := projectileWorldContact(mesh, origin, endpoint, projectile.OtherVolume)
	if err != nil {
		return sim.Position{}, false, fmt.Errorf("burstSweep: %w", err)
	}
	return contact, isBlocked, nil
}

// The burst reserves each shell independently. Retire its presentation before
// committing the area, so a repeated producer cannot apply the blast twice.
func (e heroBurstStep) produceBurstAreaImpact(member gameplayPeerSession) ([][]byte, error) {
	schedule := e.schedule
	position := sim.Position(schedule.shotTargetPositions[e.index])
	timestamp := schedule.packet.SourceTime + uint64(e.deadline/time.Millisecond)
	enemies := schedule.runtime.registry.abilityTargetsLocked(schedule.runtime, member, schedule.definition, timestamp)
	facing := sim.Position{X: missileTempestDescentSlope, Z: -1}
	if schedule.definition.Name == "SoulRavagerActive" {
		origin := schedule.shotSourcePositions[e.index]
		facing = sim.Position(zoneability.ProjectileDirection(raknet.Vector3(origin), raknet.Vector3(position)))
		var err error
		position, err = e.phantomBurstContact(member, enemies, origin, position, facing)
		if err != nil {
			schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("phantomContact: %w", err)
		}
	}
	if schedule.definition.Name == "MissileTempestActive" {
		contact, isBlocked, err := e.burstWorldContact(member, position)
		if err != nil {
			schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("missileWorld: %w", err)
		}
		if isBlocked {
			position = contact
		}
	}
	return e.finishBurstAreaImpactLocked(member, enemies, position, facing, timestamp)
}

func (e heroBurstStep) finishBurstAreaImpactLocked(member gameplayPeerSession, enemies zoneability.DamageTargets,
	position, facing sim.Position, timestamp uint64,
) ([][]byte, error) {
	schedule := e.schedule
	radius, err := zoneability.ProjectAreaRadius(schedule.creature, schedule.definition.Radius)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("burstAreaRadius: %w", err)
	}
	random, err := schedule.runtime.registry.abilityRandomLocked(member)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("burstAreaRandom: %w", err)
	}
	targets := projectileAreaTargets(enemies, game.Vec3(position), radius, schedule.runtime.now())
	isPhantomBurst := schedule.definition.Name == "SoulRavagerActive"
	if isPhantomBurst {
		eligible := targets[:0]
		for _, target := range targets {
			if schedule.hitCounts[target.Plan.ObjectID] < 4 && !target.IsIntangibleAt(schedule.runtime.now()) {
				eligible = append(eligible, target)
			}
		}
		targets = eligible
	}
	if schedule.definition.Name == "LightningTempest_Active" {
		at := schedule.runtime.now()
		arenaTargets, isArena := enemies.(*arenaAbilityTargets)
		eligibleTargets := targets[:0]
		for _, target := range targets {
			if target.IsIntangibleAt(at) || isArena && arenaTargets.isIntangible(target.Plan.ObjectID, at) {
				continue
			}
			eligibleTargets = append(eligibleTargets, target)
		}
		targets = eligibleTargets
	}
	packets, err := schedule.run.ResolveCollision(context.Background(), e.index, e.deadline,
		true, false, 0, schedule.plan.Damage.Maximum, false, position, facing)
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("barrageImpact: %w", err)
	}
	if isPhantomBurst {
		for _, target := range targets {
			schedule.hitCounts[target.Plan.ObjectID]++
		}
	}
	plan := zoneability.AreaPlan{
		SourceObjectID: schedule.sourceObjectID, AbilityID: schedule.plan.AbilityID,
		Definition: schedule.definition, Damage: schedule.plan.Damage, Center: game.Vec3(position), Target: targets,
	}
	results, err := zoneability.CommitArea(random, enemies, plan, schedule.creature,
		member.binding.Difficulty, schedule.runtime.program.Critical)
	if arenaTargets, isArena := enemies.(*arenaAbilityTargets); isArena {
		schedule.runtime.registry.mutex.Unlock()
		arenaTargets.finish()
		if err != nil {
			return nil, fmt.Errorf("arenaBarrageDamage: %w", err)
		}
		hitPackets, hitErr := arenaTargets.packets(results)
		if hitErr != nil {
			return nil, fmt.Errorf("arenaBarragePublish: %w", hitErr)
		}
		return append(filterProjectileCombatPackets(packets), hitPackets...), nil
	}
	if err != nil {
		schedule.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("barrageDamage: %w", err)
	}
	transitions := make([]campaignDamageTransition, 0, len(results))
	for _, result := range results {
		transition, transitionErr := member.applyCampaignDamageTransition(result.Damage)
		if transitionErr != nil {
			schedule.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("barrageTransition: %w", transitionErr)
		}
		transitions = append(transitions, transition)
	}
	schedule.runtime.registry.sessions[schedule.sessionKey] = member
	schedule.runtime.registry.mutex.Unlock()
	hitPackets, err := schedule.runtime.damage.publishAreaResults(
		schedule.packet, schedule.sessionKey, schedule.generation, schedule.sourceObjectID,
		timestamp, schedule.binding, results, transitions, nil, false)
	if err != nil {
		return nil, fmt.Errorf("barragePublish: %w", err)
	}
	return append(filterProjectileCombatPackets(packets), hitPackets...), nil
}

// Contact determines the center even when that creature already received its
// four hits. The callback applies the per-target cap only after the area query.
func (e heroBurstStep) phantomBurstContact(member gameplayPeerSession, enemies zoneability.TargetReader,
	origin game.Vec3, endpoint, facing sim.Position) (sim.Position, error) {
	schedule := e.schedule
	travel := schedule.shotTravelDistances[e.index]
	nearest := travel
	position := endpoint
	projectile := schedule.runtime.program.ProjectileDefinition(schedule.definition.ProjectileNoun, 0)
	mesh := schedule.runtime.registry.abilityNavigationLocked(member)
	worldDistance, isWorldHit, err := mesh.FirstProjectileObstacleContact(
		navigation.Vec3(origin), navigation.Vec3(facing), travel, projectile.OtherVolume,
	)
	if err != nil {
		return sim.Position{}, fmt.Errorf("phantomWorldContact: %w", err)
	}
	if isWorldHit {
		nearest = worldDistance
		position = sim.Position(origin.Add(game.Vec3(facing).Scale(worldDistance)))
		if nearest == 0 {
			return position, nil
		}
	}
	arenaTargets, isArena := enemies.(*arenaAbilityTargets)
	at := schedule.runtime.now()
	for _, target := range enemies.LiveSnapshots() {
		if !zoneability.IsHostileTarget(target) || target.IsIntangibleAt(at) ||
			(isArena && arenaTargets.isGhostFormTarget(target.Plan.ObjectID)) {
			continue
		}
		geometry, isFallback, err := abilityTargetProjectileGeometryLocked(schedule.runtime, member, target)
		if err != nil {
			return sim.Position{}, fmt.Errorf("burstGeometry: %w", err)
		}
		if isFallback && geometry.TargetMinimum == geometry.TargetMaximum {
			continue
		}
		geometry.ProjectileVolume = projectile.CreatureVolumeFor(false)
		contact, err := zonenpc.ResolveProjectileCollision(origin, game.Vec3(endpoint), target.Plan.Position, travel, geometry)
		if err != nil {
			return sim.Position{}, fmt.Errorf("burstSweep: %w", err)
		}
		if contact.IsDirectHit && contact.TravelDistance < nearest {
			nearest, position = contact.TravelDistance, contact.Position
		}
	}
	return position, nil
}
