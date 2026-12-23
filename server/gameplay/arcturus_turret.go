package gameplay

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	zonecontent "github.com/darkspinnet/darkspin/server/zone/content"
	zonedifficulty "github.com/darkspinnet/darkspin/server/zone/difficulty"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
	zoneprojection "github.com/darkspinnet/darkspin/server/zone/projection"
)

type campaignArcturusTurret struct {
	owner          campaignArcturusSpawnStep
	zone           *zone.Zone
	objectID       uint32
	markerIDs      [4]uint32
	pendingEffects [][]byte
	startedAt      time.Time
	nextHitAt      time.Time
	innerOrbit     zonecontent.OrbitDefinition
	outerOrbit     zonecontent.OrbitDefinition
	protectedUntil time.Time
	isProtected    bool
}

// retireArcturusControllers is a world/transport teardown boundary, not a hero
// death boundary. Publish through each controller's pinned zone so remaining
// members remove its owned objects even after the departing schedule is stopped.
func (e *gameplayPeerSession) retireArcturusControllers() error {
	if e == nil {
		return nil
	}
	var retireErr error
	for bossObjectID, state := range e.campaignArcturusStates {
		if state == nil || state.zone == nil || state.turret == nil {
			delete(e.campaignArcturusStates, bossObjectID)
			continue
		}
		run := state.turret
		turret, isTurretFound := state.zone.NPCs().NPC(run.objectID)
		isTurretDeleteNeeded := isTurretFound && !turret.IsDefeated
		if isTurretDeleteNeeded {
			err := state.zone.NPCs().Despawn([]uint32{run.objectID})
			if err != nil {
				retireErr = errors.Join(retireErr, fmt.Errorf("turretDespawn[%d]: %w", bossObjectID, err))
			}
		}
		deaths := make([]zonenpc.DeathEvent, 0, 11)
		for index, markerID := range run.markerIDs {
			maximumSlot := uint8(1)
			if index%2 == 0 {
				maximumSlot = 2
			}
			for slot := uint8(1); slot <= maximumSlot; slot++ {
				deaths = append(deaths, zonenpc.DeathEvent{Kind: zonenpc.DeathEffect,
					TargetObjectID: markerID, EffectSlot: slot, IsEffectStopped: true})
			}
		}
		objectIDs := []uint32{run.markerIDs[0], run.markerIDs[1], run.markerIDs[2], run.markerIDs[3]}
		if isTurretDeleteNeeded {
			objectIDs = append(objectIDs, run.objectID)
		}
		for _, objectID := range objectIDs {
			deaths = append(deaths, zonenpc.DeathEvent{Kind: zonenpc.DeathDelete, TargetObjectID: objectID})
		}
		state.zone.PublishNPCDeath(deaths, 0, 0)
		delete(e.campaignArcturusStates, bossObjectID)
	}
	if retireErr != nil {
		return fmt.Errorf("arcturusRetire: %w", retireErr)
	}
	return nil
}

func (e campaignArcturusSpawnStep) startTurret(current *gameplayPeerSession, boss zonenpc.Snapshot) ([][]byte, error) {
	rank := zonenpc.ArcturusRank(boss.Plan.NounName)
	nounName := "CitadelBossTurret_v1.Noun"
	innerName := "OrbitingBeamMarkerInner_v1.Noun"
	outerName := "OrbitingBeamMarkerOuter_v1.Noun"
	// Legacy imports omitted OrbitDefs for non-NPC nouns. The fallback is
	// the corresponding installed build 103 OrbitDefs read from DBPF.
	innerOrbit := zonecontent.OrbitDefinition{Height: 2, Radius: 1, Speed: 0.125}
	outerOrbit := zonecontent.OrbitDefinition{Height: 2, Radius: 40, Speed: 5}
	if rank == 3 {
		nounName = "CitadelBossTurret_v2.Noun"
		innerName = "OrbitingBeamMarkerInner_v2.Noun"
		outerName = "OrbitingBeamMarkerOuter_v2.Noun"
		innerOrbit.Speed = 0.25
		outerOrbit.Speed = 10
	}
	if definition, isFound := e.runtime.program.NounOrbitDefinition(innerName); isFound && definition.Radius > 0 {
		innerOrbit = definition
	}
	if definition, isFound := e.runtime.program.NounOrbitDefinition(outerName); isFound && definition.Radius > 0 {
		outerOrbit = definition
	}
	profile, profileErr := zonedifficulty.ProjectOwnedSummon(current.zone.DirectorDefinition(), nounName)
	if profileErr != nil {
		return nil, fmt.Errorf("turretProfile: %w", profileErr)
	}
	objectID, err := current.reserveCampaignObjectID()
	if err != nil {
		return nil, fmt.Errorf("turretReserve: %w", err)
	}
	run := &campaignArcturusTurret{owner: e, zone: current.zone, objectID: objectID, startedAt: e.runtime.now(), nextHitAt: e.runtime.now().Add(500 * time.Millisecond)}
	run.innerOrbit = innerOrbit
	run.outerOrbit = outerOrbit
	firstMarkerID, err := current.reserveCampaignProjectileIDs(uint32(len(run.markerIDs)), 2000)
	if err != nil {
		return nil, fmt.Errorf("turretMarkerReserve: %w", err)
	}
	for index := range run.markerIDs {
		run.markerIDs[index] = firstMarkerID + uint32(index)
	}
	action := zonenpc.ActionProfile{Family: zonenpc.ActionCone, AbilityName: "TurretLaserSweep",
		Range: 40, Radius: 40, MinimumDamage: float32(rank * 3), MaximumDamage: float32(rank * 6),
		DescriptorMask: 1024, DamageSource: 1, DamageType: 0, IsDamageProfileKnown: true}
	plans := []zonenpc.SpawnPlan{{ObjectID: objectID, OwnerObjectID: boss.Plan.ObjectID,
		NounName: nounName, Position: e.state.center, NPCProfile: profile,
		ActionProfile: action, IsActionKnown: true, IsEncounterAuxiliary: true,
		LocusID: boss.Plan.LocusID, MarkerSetName: boss.Plan.MarkerSetName}}
	packets := make([][]byte, 0)
	for _, markerID := range run.markerIDs {
		packet, marshalErr := raknet.MarshalApplication(raknet.ObjectCreateMessage{
			ObjectID: markerID, Noun: util.HashID("SweepingBeamMarker.Noun"), OwnerID: objectID,
			PositionX: e.state.center.X, PositionY: e.state.center.Y, PositionZ: e.state.center.Z,
			Scale: 1, IsCollisionEnabled: false})
		if marshalErr != nil {
			return nil, fmt.Errorf("turretMarkerCreate: %w", marshalErr)
		}
		packets = append(packets, packet)
	}
	effects := make([]raknet.AttachedEffectMessage, 0, 6)
	for beamIndex := range 2 {
		startID := run.markerIDs[beamIndex*2]
		endID := run.markerIDs[beamIndex*2+1]
		effects = append(effects,
			raknet.AttachedEffectMessage{ObjectID: startID, SecondaryObjectID: endID, Slot: 1, IsForceAttached: true, Asset: util.HashID("citadel_boss_turret_laser.ServerEventDef")},
			raknet.AttachedEffectMessage{ObjectID: startID, Slot: 2, IsForceAttached: true, Asset: util.HashID("citadel_boss_turret_laser_beam_muzzle.ServerEventDef")},
			raknet.AttachedEffectMessage{ObjectID: endID, Slot: 1, IsForceAttached: true, Asset: util.HashID("citadel_boss_turret_laser_beam_tip.ServerEventDef")},
		)
	}
	for _, effect := range effects {
		packet, marshalErr := raknet.MarshalApplication(effect)
		if marshalErr != nil {
			return nil, fmt.Errorf("turretEffect: %w", marshalErr)
		}
		run.pendingEffects = append(run.pendingEffects, packet)
	}
	plans, err = current.zone.NPCs().Admit(plans, boss.TargetObjectID)
	if err != nil {
		return nil, fmt.Errorf("turretAdd: %w", err)
	}
	spawnPackets, err := npcraknet.TargetedSpawn(plans[0], boss.TargetObjectID)
	if err != nil {
		rollbackErr := current.zone.NPCs().RollbackAdd(plans)
		return nil, fmt.Errorf("turretMarshal: %w", errors.Join(err, rollbackErr))
	}
	packets = append(spawnPackets, packets...)
	run.protectedUntil = run.startedAt.Add(time.Second)
	err = current.zone.NPCs().SetArcturusTurretExposed(objectID, false, run.protectedUntil)
	if err != nil {
		rollbackErr := current.zone.NPCs().RollbackAdd(plans)
		return nil, fmt.Errorf("turretPhysics: %w", errors.Join(err, rollbackErr))
	}
	run.isProtected = true
	err = current.zone.PublishNPCSpawn(zoneprojection.NPCSpawn{Plans: plans, TargetObjectID: boss.TargetObjectID}, current.binding.UserID, current.generation)
	if err != nil {
		rollbackErr := current.zone.NPCs().RollbackAdd(plans)
		return nil, fmt.Errorf("turretPublish: %w", errors.Join(err, rollbackErr))
	}
	snapshot, isStarted, isFirst, err := current.zone.NPCs().StartAction(objectID,
		zonenpc.ActionOwner{UserID: current.binding.UserID, PeerGeneration: current.generation}, boss.TargetObjectID)
	if err == nil && (!isStarted || !isFirst || !snapshot.IsActionStarted) {
		err = errors.New("turret action rejected")
	}
	if err == nil {
		err = scheduleNPCProducer(e.runtime.registry, e.packet, 100*time.Millisecond, run.tick)
	}
	if err != nil {
		despawnErr := current.zone.NPCs().Despawn([]uint32{objectID})
		cleanupPackets, cleanupErr := run.cleanup(true)
		return append(packets, cleanupPackets...), fmt.Errorf("turretStart: %w", errors.Join(err, despawnErr, cleanupErr))
	}
	e.state.turret = run
	return packets, nil
}

func (e *campaignArcturusTurret) tick() ([][]byte, error) {
	owner := e.owner
	owner.runtime.registry.mutex.Lock()
	current, isFound := owner.runtime.registry.sessions[owner.sessionKey]
	if !isFound || current.generation != owner.generation ||
		current.zone != e.zone {
		owner.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	boss, isBossFound := current.zone.NPCs().NPC(owner.objectID)
	turret, isTurretFound := current.zone.NPCs().NPC(e.objectID)
	if current.isZoneTerminal() || !isBossFound || boss.IsDefeated || !isTurretFound || turret.IsDefeated ||
		current.campaignArcturusStates[owner.objectID] != owner.state || owner.state.turret != e {
		// A killing hit already owns the turret's deletion, either through
		// its death run or the boss's owned-object retirement. Only a live
		// turret retired by this controller needs another object deletion.
		isTurretDeleteNeeded := isTurretFound && !turret.IsDefeated
		var err error
		if isTurretDeleteNeeded {
			err = current.zone.NPCs().Despawn([]uint32{e.objectID})
		}
		if owner.state.turret == e {
			owner.state.turret = nil
		}
		owner.runtime.registry.mutex.Unlock()
		if err != nil {
			return nil, fmt.Errorf("turretDespawn: %w", err)
		}
		return e.cleanup(isTurretDeleteNeeded)
	}
	now := owner.runtime.now()
	isAirborne := owner.state.launch != nil && now.Before(owner.state.launch.protectedUntil) &&
		!now.Before(owner.state.launch.protectedUntil.Add(-8200*time.Millisecond))
	var err error
	isPreviouslyProtected := e.isProtected
	if !isAirborne {
		e.protectedUntil = now.Add(time.Second)
		err = current.zone.NPCs().SetArcturusTurretExposed(e.objectID, false, e.protectedUntil)
		e.isProtected = err == nil
	} else if e.isProtected {
		err = current.zone.NPCs().SetArcturusTurretExposed(e.objectID, true, e.protectedUntil)
		if err == nil {
			e.isProtected = false
		}
	}
	packets := make([][]byte, 0)
	if err == nil && e.isProtected != isPreviouslyProtected {
		var packet []byte
		packet, err = raknet.MarshalApplication(raknet.ObjectCollisionUpdateMessage{
			ObjectID: e.objectID, IsCollisionEnabled: !e.isProtected,
		})
		if err == nil {
			packets = append(packets, packet)
		}
	}
	elapsed := now.Sub(e.startedAt).Seconds()
	innerAngle := elapsed * float64(e.innerOrbit.Speed/e.innerOrbit.Radius)
	outerAngle := elapsed * float64(e.outerOrbit.Speed/e.outerOrbit.Radius)
	var beamStarts, beamEnds [2]game.Vec3
	for beamIndex := range beamStarts {
		offset := float64(beamIndex) * math.Pi
		start := turret.Plan.Position
		start.X += e.innerOrbit.Radius * float32(math.Cos(innerAngle+offset))
		start.Y += e.innerOrbit.Radius * float32(math.Sin(innerAngle+offset))
		end := turret.Plan.Position
		end.X += e.outerOrbit.Radius * float32(math.Cos(outerAngle+offset))
		end.Y += e.outerOrbit.Radius * float32(math.Sin(outerAngle+offset))
		clipped, isClipped, clipErr := navigationClippedMovementDestination(current.zone.Navigation(), start, end, 0.25)
		if clipErr != nil {
			err = fmt.Errorf("turretBeamClip[%d]: %w", beamIndex, clipErr)
			break
		}
		if isClipped {
			end = clipped
		} else if current.zone.Navigation() != nil {
			// Never damage through unavailable geometry.
			end = start
		}
		beamStarts[beamIndex], beamEnds[beamIndex] = start, end
	}
	if err == nil {
		positions := [...]game.Vec3{beamStarts[0], beamEnds[0], beamStarts[1], beamEnds[1]}
		heights := [...]float32{e.innerOrbit.Height, e.outerOrbit.Height}
		for index, position := range positions {
			// Every authored inner and outer presentation marker orbits at
			// height 2. The hit path still uses actor footprints at ground level.
			position.Z = turret.Plan.Position.Z + heights[index%2]
			packet, moveErr := npcraknet.RestorePose(e.markerIDs[index], position, game.Vec3{Y: 1})
			if moveErr != nil {
				err = fmt.Errorf("turretMarkerMove: %w", moveErr)
				break
			}
			packets = append(packets, packet)
		}
	}
	// Build 103 chunk 93 yields after marker creation before attaching both beams.
	if err == nil && len(e.pendingEffects) != 0 {
		packets = append(packets, e.pendingEffects...)
		e.pendingEffects = nil
	}
	if err == nil && !now.Before(e.nextHitAt) {
		e.nextHitAt = now.Add(500 * time.Millisecond)
		for _, target := range current.zone.LiveNPCTargets() {
			updated, poseErr := owner.runtime.pursuit.advanceTargetPoseAtLocked(current, target.ObjectID, now)
			if poseErr != nil {
				err = fmt.Errorf("turretTargetPose: %w", poseErr)
				break
			}
			current = updated
		}
		if err == nil {
			for _, target := range current.zone.LiveNPCTargets() {
				if owner.runtime.isGhostFormTarget(&current, target) {
					continue
				}
				// The opposing beams share one damage tick. A target touching
				// both near the center still receives only one accepted hit.
				if !isCampaignLineTarget(beamStarts[0], beamEnds[0], target) &&
					!isCampaignLineTarget(beamStarts[1], beamEnds[1], target) {
					continue
				}
				plan, planErr := zonenpc.PlanAreaAttackWithProfile(turret, target.ObjectID, target.Position, turret.Plan.ActionProfile)
				if planErr != nil {
					err = fmt.Errorf("turretHitPlan: %w", planErr)
					break
				}
				result, rollErr := zonenpc.CommitAttack(current.zone.NPCRandom(), plan, turret.EffectiveCriticalRating(), owner.runtime.program.Critical)
				if rollErr != nil {
					err = fmt.Errorf("turretHitRoll: %w", rollErr)
					break
				}
				hits, stats, isApplied, hitErr := owner.runtime.applyEnemyAreaAttackDamage(&current, owner.generation, plan, result, owner.timestamp+uint64(now.Sub(e.startedAt)/time.Millisecond))
				if hitErr != nil {
					err = fmt.Errorf("turretHit: %w", hitErr)
					break
				}
				packets = append(packets, hits...)
				if isApplied {
					effect, effectErr := npcraknet.PositionedEffect("citadel_boss_turret_laser_beam_hit.ServerEventDef", target.Position)
					if effectErr != nil {
						err = fmt.Errorf("turretHitEffect: %w", effectErr)
						break
					}
					packets = append(packets, effect)
					statErr := owner.runtime.stats.Record(context.Background(), current.binding, stats)
					if statErr != nil {
						owner.runtime.logger.Printf("Arcturus turret statistics omitted: %v", statErr)
					}
				}
			}
		}
	}
	owner.runtime.registry.sessions[owner.sessionKey] = current
	owner.runtime.registry.mutex.Unlock()
	if err != nil {
		owner.runtime.logger.Printf("Arcturus turret tick omitted: %v", err)
	}
	err = scheduleNPCProducer(owner.runtime.registry, owner.packet, 100*time.Millisecond, e.tick)
	if err != nil {
		owner.runtime.logger.Printf("Arcturus turret stopped after scheduler failure: %v", err)
		owner.runtime.registry.mutex.Lock()
		latest, isLatestFound := owner.runtime.registry.sessions[owner.sessionKey]
		isTurretDeleteNeeded := false
		if isLatestFound && latest.generation == owner.generation && latest.zone == e.zone {
			turret, isTurretFound := latest.zone.NPCs().NPC(e.objectID)
			isTurretDeleteNeeded = isTurretFound && !turret.IsDefeated
			if isTurretDeleteNeeded {
				despawnErr := latest.zone.NPCs().Despawn([]uint32{e.objectID})
				if despawnErr != nil {
					owner.runtime.logger.Printf("Arcturus turret retirement failed: %v", despawnErr)
				}
			}
			if owner.state.turret == e {
				owner.state.turret = nil
			}
		}
		owner.runtime.registry.mutex.Unlock()
		cleanupPackets, cleanupErr := e.cleanup(isTurretDeleteNeeded)
		if cleanupErr != nil {
			return packets, fmt.Errorf("turretCleanup: %w", cleanupErr)
		}
		return append(packets, cleanupPackets...), nil
	}
	return packets, nil
}

func (e *campaignArcturusTurret) cleanup(isTurretDeleteNeeded bool) ([][]byte, error) {
	packets := make([][]byte, 0)
	for index, objectID := range e.markerIDs {
		maximumSlot := uint8(1)
		if index%2 == 0 {
			maximumSlot = 2
		}
		for slot := uint8(1); slot <= maximumSlot; slot++ {
			packet, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
				ObjectID: objectID, Slot: slot, IsRemovalRequested: true, IsHardStop: true})
			if err != nil {
				return nil, fmt.Errorf("turretEffectStop: %w", err)
			}
			packets = append(packets, packet)
		}
	}
	objectIDs := []uint32{e.markerIDs[0], e.markerIDs[1], e.markerIDs[2], e.markerIDs[3]}
	if isTurretDeleteNeeded {
		objectIDs = append(objectIDs, e.objectID)
	}
	for _, objectID := range objectIDs {
		packet, err := raknet.MarshalApplication(raknet.ObjectDeleteMessage{ObjectID: []uint32{objectID}})
		if err != nil {
			return nil, fmt.Errorf("turretDelete: %w", err)
		}
		packets = append(packets, packet)
	}
	return packets, nil
}
