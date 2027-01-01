package gameplay

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/sporenet"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenavigation "github.com/darkspinnet/darkspin/server/zone/navigation"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const (
	scaldronMineMinimumSpawnDistance = 3
	scaldronMineMaximumSpawnDistance = 12
	scaldronMineMinimumFlight        = 400 * time.Millisecond
	scaldronMineMaximumFlight        = 600 * time.Millisecond
	scaldronMineTriggerPoll          = 100 * time.Millisecond
)

type campaignScaldronDeathMineRun struct {
	projectileObjectID uint32
	mineObjectID       uint32
	position           game.Vec3
	triggerRange       float32
	expiresAt          time.Time
}

type campaignScaldronDeathMineSchedule struct {
	runtime    campaignNPCActionRuntime
	sessionKey string
	generation uint64
	timestamp  uint64
	source     zonenpc.Snapshot
	profile    zonenpc.ActionProfile
	binding    game.GameplayBinding
	toss       zoneability.TossPlan
	run        *campaignScaldronDeathMineRun
}

func (e campaignScaldronDeathMineSchedule) isCurrent(
	peerSession gameplayPeerSession, isFound bool,
) bool {
	return isFound && peerSession.generation == e.generation &&
		peerSession.campaignNPCDeathMines[e.run.mineObjectID] == e.run
}

func (e campaignScaldronDeathMineSchedule) landing() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	removePacket, err := abilityraknet.TrapRemoveEffect(e.run.projectileObjectID)
	if err != nil {
		return nil, fmt.Errorf("deathMineTrailRemove: %w", err)
	}
	deletePacket, err := abilityraknet.TrapDelete(e.run.projectileObjectID)
	if err != nil {
		return nil, fmt.Errorf("deathMineProjectileDelete: %w", err)
	}
	definition := sim.AbilityDefinition{SpawnNoun: e.profile.RetainedObjectNoun}
	spawnPacket, err := abilityraknet.TrapSpawnForTeam(
		e.run.mineObjectID, e.source.Plan.ObjectID,
		raknet.Vector3{X: e.run.position.X, Y: e.run.position.Y, Z: e.run.position.Z},
		definition, 0,
	)
	if err != nil {
		return nil, fmt.Errorf("deathMineSpawn: %w", err)
	}
	// EndTrailEffect adds the landing plasma to the mine's owned slot. A
	// positioned TossDirectLanding effect would outlive timeout/deletion.
	impactPacket, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
		Slot: 1, IsForceAttached: true, ObjectID: e.run.mineObjectID,
		Asset: util.HashID(e.profile.ProjectileExitEffectName),
	})
	if err != nil {
		return nil, fmt.Errorf("deathMineImpact: %w", err)
	}
	return [][]byte{removePacket, deletePacket, spawnPacket, impactPacket}, nil
}

func (e campaignScaldronDeathMineSchedule) trigger() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := e.isCurrent(peerSession, isFound) && peerSession.zone != nil
	isTriggered := false
	if isCurrent {
		for _, target := range peerSession.zone.LiveNPCTargets() {
			if target.HitPoint > 0 && zonegeometry.Distance(
				e.run.position, target.Position,
			) <= e.profile.MinimumRange+target.FootprintRadius {
				isTriggered = true
				break
			}
		}
	}
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent || !isTriggered {
		return nil, nil
	}
	return e.explode()
}

func (e campaignScaldronDeathMineSchedule) explode() ([][]byte, error) {
	explosionPacket, err := raknet.MarshalApplication(raknet.PositionedEffectMessage{
		Asset:    util.HashID(e.profile.RetainedEffectName),
		Position: raknet.Vector3(e.run.position),
	})
	if err != nil {
		return nil, fmt.Errorf("deathMineExplosion: %w", err)
	}
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !e.isCurrent(peerSession, isFound) || peerSession.zone.NPCRandom() == nil {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	delete(peerSession.campaignNPCDeathMines, e.run.mineObjectID)
	packets := [][]byte{explosionPacket}
	statDelta := sporenet.PlayerStatDelta{}
	for _, target := range campaignLobAreaTargets(
		peerSession.zone, peerSession.zone.LiveNPCTargets(), e.run.position, e.profile.Radius,
	) {
		plan, planErr := zonenpc.PlanRetainedAreaAttackWithProfile(
			e.source, target.ObjectID, target.Position, e.profile,
		)
		if planErr != nil {
			continue
		}
		result, commitErr := zonenpc.CommitAttack(
			peerSession.zone.NPCRandom(), plan,
			e.source.EffectiveCriticalRating(), e.runtime.program.Critical,
		)
		if commitErr != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("deathMineCommit: %w", commitErr)
		}
		hitPackets, targetStatDelta, isApplied, damageErr :=
			e.runtime.applyEnemyStatusDamage(
				&peerSession, e.generation, plan, result, e.timestamp,
			)
		if damageErr != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("deathMineDamage: %w", damageErr)
		}
		packets = append(packets, hitPackets...)
		if isApplied {
			impact, impactErr := raknet.MarshalApplication(raknet.ObjectEffectMessage{
				Asset: util.HashID(e.profile.ImpactEffectName), ObjectID: target.ObjectID, AttackerID: e.source.Plan.ObjectID,
			})
			if impactErr != nil {
				e.runtime.registry.mutex.Unlock()
				return nil, fmt.Errorf("deathMineImpact: %w", impactErr)
			}
			packets = append(packets, impact)
		}
		statDelta.PVEDamageTaken += targetStatDelta.PVEDamageTaken
	}
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	err = e.runtime.stats.Record(context.Background(), e.binding, statDelta)
	if err != nil {
		e.runtime.logger.Printf(
			"RakNet Scaldron death mine stats omitted object=%d: %v",
			e.run.mineObjectID, err,
		)
	}
	cleanupPackets, cleanupErr := e.cleanup()
	if cleanupErr != nil {
		return nil, fmt.Errorf("deathMineCleanup: %w", cleanupErr)
	}
	return append(packets, cleanupPackets...), nil
}

func (e campaignScaldronDeathMineSchedule) cleanup() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	effectPacket, err := abilityraknet.TrapRemoveEffect(e.run.mineObjectID)
	if err != nil {
		return nil, fmt.Errorf("deathMineEffectRemove: %w", err)
	}
	deletePacket, err := abilityraknet.TrapDelete(e.run.mineObjectID)
	if err != nil {
		return nil, fmt.Errorf("deathMineDelete: %w", err)
	}
	return [][]byte{effectPacket, deletePacket}, nil
}

func (e campaignScaldronDeathMineSchedule) timeout() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !e.isCurrent(peerSession, isFound) {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	delete(peerSession.campaignNPCDeathMines, e.run.mineObjectID)
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	effectPacket, err := abilityraknet.TrapRemoveEffect(e.run.mineObjectID)
	if err != nil {
		return nil, fmt.Errorf("deathMineTimeoutEffect: %w", err)
	}
	deletePacket, err := abilityraknet.TrapDelete(e.run.mineObjectID)
	if err != nil {
		return nil, fmt.Errorf("deathMineTimeout: %w", err)
	}
	timeoutPacket, err := raknet.MarshalApplication(raknet.PositionedEffectMessage{
		Asset:    util.HashID(e.profile.ImpactEffectName),
		Position: raknet.Vector3(e.run.position),
	})
	if err != nil {
		return nil, fmt.Errorf("deathMineTimeoutBurst: %w", err)
	}
	return [][]byte{effectPacket, timeoutPacket, deletePacket}, nil
}

func (r campaignNPCActionRuntime) spawnScaldronDeathMines(
	packet raknet.Packet, sessionKey string, generation uint64,
	objectID uint32, timestamp uint64,
) ([][]byte, bool, error) {
	if packet.ScheduleGroup == nil && packet.ScheduleGroupResult == nil {
		return nil, false, errors.New("death mine scheduler unavailable")
	}
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		peerSession.zone != nil && peerSession.zone.NPCs() != nil
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, false, nil
	}
	source, isSourceFound := peerSession.zone.NPCs().NPC(objectID)
	profile, isProfileFound := zonenpc.ScaldronBasicMinesDeathProfile(
		source.Plan.NounName,
	)
	if !isSourceFound || !source.IsDefeated || !isProfileFound ||
		peerSession.zone.NPCRandom() == nil {
		r.registry.mutex.Unlock()
		return nil, false, nil
	}
	profile = zonenpc.RankedActionProfile(profile, source.Plan)
	objectCount := profile.ProjectileShotCount * 2
	firstObjectID, err := peerSession.reserveCampaignProjectileIDs(objectCount, 1000)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, false, fmt.Errorf("deathMineObjectID: %w", err)
	}
	if peerSession.campaignNPCDeathMines == nil {
		peerSession.campaignNPCDeathMines =
			make(map[uint32]*campaignScaldronDeathMineRun)
	}
	schedules := make([]campaignScaldronDeathMineSchedule, 0, profile.ProjectileShotCount)
	for mineIndex := uint32(0); mineIndex < profile.ProjectileShotCount; mineIndex++ {
		// GetRandomDestPos samples one sector per mine and projects that
		// candidate using the caster's navigation footprint. It does not run
		// the random-teleport source/reachability gate or use visual bounds.
		angle := (float64(mineIndex+1) + peerSession.zone.NPCRandom().Float64()) *
			2 * math.Pi / float64(profile.ProjectileShotCount)
		distance := scaldronMineMinimumSpawnDistance +
			peerSession.zone.NPCRandom().Float64()*
				(scaldronMineMaximumSpawnDistance-scaldronMineMinimumSpawnDistance)
		destination, isDestinationFound, destinationErr :=
			zonenavigation.ProjectPosition(
				peerSession.zone.Navigation(), game.Vec3{
					X: source.Plan.Position.X + float32(math.Cos(angle)*distance),
					Y: source.Plan.Position.Y + float32(math.Sin(angle)*distance),
					Z: source.Plan.Position.Z,
				}, source.Plan.ActorFootprintRadius(),
			)
		if destinationErr != nil {
			r.registry.mutex.Unlock()
			return nil, false, fmt.Errorf("deathMineDestination: %w", destinationErr)
		}
		if !isDestinationFound || destination.Sub(source.Plan.Position).Length() < scaldronMineMinimumSpawnDistance {
			continue
		}
		flightHeight := float32(2 + peerSession.zone.NPCRandom().Float64())
		flightDuration := scaldronMineMinimumFlight + time.Duration(
			peerSession.zone.NPCRandom().Float64()*float64(
				scaldronMineMaximumFlight-scaldronMineMinimumFlight,
			),
		)
		launchPosition := sim.Position{
			X: source.Plan.Position.X, Y: source.Plan.Position.Y,
			Z: source.Plan.Position.Z,
		}
		landingPosition := sim.Position{X: destination.X, Y: destination.Y, Z: destination.Z}
		lob, lobErr := sim.BuildTossLob(
			0, launchPosition, landingPosition, flightHeight,
			flightDuration, 0, 0, 0, true, false,
		)
		if lobErr != nil {
			continue
		}
		volume := r.program.ProjectileDefinition(profile.ProjectileNoun, 0).OtherVolume
		flight, clipErr := clipLobObstacles(peerSession.zone.Navigation(), zoneability.TossPlan{
			LaunchPosition: launchPosition, Destination: landingPosition, Lob: lob,
		}, volume)
		if clipErr != nil {
			continue
		}
		projectileObjectID := firstObjectID + mineIndex*2
		mineObjectID := projectileObjectID + 1
		run := &campaignScaldronDeathMineRun{
			projectileObjectID: projectileObjectID,
			mineObjectID:       mineObjectID, position: game.Vec3(flight.Destination),
			triggerRange: profile.MinimumRange,
			expiresAt:    r.now().Add(flight.Lob.Duration + profile.HitDelay + profile.ModifierDuration),
		}
		peerSession.campaignNPCDeathMines[mineObjectID] = run
		schedules = append(schedules, campaignScaldronDeathMineSchedule{
			runtime: r, sessionKey: sessionKey,
			generation: generation, timestamp: timestamp,
			source: source, profile: profile, binding: peerSession.binding,
			toss: zoneability.TossPlan{
				SourceObjectID: source.Plan.ObjectID,
				AbilityID:      util.HashID(profile.AbilityName),
				Definition: sim.AbilityDefinition{
					Name: profile.AbilityName, Kind: sim.AbilityKindToss,
					SpawnNoun: profile.RetainedObjectNoun,
					Toss: sim.TossAbilityDefinition{
						Behavior:             sim.TossAbilityBehaviorTrapper,
						ProjectileNoun:       profile.ProjectileNoun,
						ProjectileEffectName: profile.TrailEffectName,
						ImpactEffectName:     profile.ProjectileExitEffectName,
						Radius:               profile.Radius,
					},
				},
				LaunchPosition: launchPosition, Destination: flight.Destination,
				Lob: flight.Lob,
			},
			run: run,
		})
	}
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()
	if len(schedules) == 0 {
		return nil, false, nil
	}
	packets := make([][]byte, 0, len(schedules)*2)
	producers := make([]raknet.ScheduledPacketProducer, 0)
	for _, schedule := range schedules {
		launchPackets, launchErr := abilityraknet.TossLaunchForTeam(
			schedule.toss, schedule.run.projectileObjectID, timestamp, 0,
		)
		if launchErr != nil {
			r.clearScaldronDeathMineSchedules(sessionKey, generation, schedules)
			return nil, false, fmt.Errorf("deathMineLaunch: %w", launchErr)
		}
		packets = append(packets, launchPackets...)
		flightDuration := schedule.toss.Lob.Duration
		producers = append(producers, raknet.ScheduledPacketProducer{
			Delay: flightDuration, Produce: schedule.landing,
		})
		activeStart := flightDuration + profile.HitDelay
		for delay := activeStart; delay < activeStart+profile.ModifierDuration; delay += scaldronMineTriggerPoll {
			triggerSchedule := schedule
			triggerSchedule.timestamp = timestamp + uint64(delay/time.Millisecond)
			producers = append(producers, raknet.ScheduledPacketProducer{
				Delay: delay, Produce: triggerSchedule.trigger,
			})
		}
		producers = append(producers, raknet.ScheduledPacketProducer{
			Delay:   activeStart + profile.ModifierDuration,
			Produce: schedule.timeout,
		})
	}
	_, scheduleErr := scheduleNPCProducers(r.registry, packet, producers)
	if scheduleErr != nil {
		r.clearScaldronDeathMineSchedules(sessionKey, generation, schedules)
		return nil, false, fmt.Errorf("deathMineSchedule: %w", scheduleErr)
	}
	return packets, true, nil
}

func (r campaignNPCActionRuntime) clearScaldronDeathMineSchedules(
	sessionKey string, generation uint64,
	schedules []campaignScaldronDeathMineSchedule,
) {
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	if isFound && peerSession.generation == generation {
		for _, schedule := range schedules {
			if peerSession.campaignNPCDeathMines[schedule.run.mineObjectID] ==
				schedule.run {
				delete(peerSession.campaignNPCDeathMines, schedule.run.mineObjectID)
			}
		}
		r.registry.sessions[sessionKey] = peerSession
	}
	r.registry.mutex.Unlock()
}
