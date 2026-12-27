package gameplay

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/zone"
	zonedifficulty "github.com/darkspinnet/darkspin/server/zone/difficulty"
	zonenavigation "github.com/darkspinnet/darkspin/server/zone/navigation"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
	zoneprojection "github.com/darkspinnet/darkspin/server/zone/projection"
)

type campaignArcturusState struct {
	zone            *zone.Zone
	center          game.Vec3
	nextLaunch      uint64
	launch          *campaignArcturusLaunch
	turret          *campaignArcturusTurret
	spawnReadyAt    time.Time
	isTurretChecked bool
}

type campaignArcturusSpawnStep struct {
	runtime    campaignNPCActionRuntime
	packet     raknet.Packet
	sessionKey string
	generation uint64
	objectID   uint32
	timestamp  uint64
	state      *campaignArcturusState
}

func (e campaignNPCActionRuntime) startArcturusControllers(packet raknet.Packet,
	sessionKey string, generation uint64, plans []zonenpc.SpawnPlan, timestamp uint64,
) error {
	for _, plan := range plans {
		if zonenpc.ArcturusRank(plan.NounName) == 0 || plan.OwnerObjectID != 0 {
			continue
		}
		if packet.ScheduleFunc == nil {
			return errors.New("arcturus scheduler unavailable")
		}
		e.registry.mutex.Lock()
		current, isFound := e.registry.sessions[sessionKey]
		if !isFound || current.generation != generation || current.zone == nil || current.isZoneTerminal() {
			e.registry.mutex.Unlock()
			continue
		}
		if current.campaignArcturusStates == nil {
			current.campaignArcturusStates = make(map[uint32]*campaignArcturusState)
		}
		state := current.campaignArcturusStates[plan.ObjectID]
		if state != nil && state.zone == current.zone {
			e.registry.mutex.Unlock()
			continue
		}
		profile, isProfileFound := zonenpc.ActionProfileForPlan(plan)
		firstLaunchDelay := 30 * time.Second
		if isProfileFound {
			// Build 103 first-aggro chunk 97 resets Launch after the cinematic.
			firstLaunchDelay += profile.FirstAggroCinematicDuration
		}
		state = &campaignArcturusState{zone: current.zone, center: plan.Position, nextLaunch: timestamp + uint64(firstLaunchDelay/time.Millisecond)}
		actor, isActorFound := current.zone.NPCs().NPC(plan.ObjectID)
		if isActorFound && actor.TargetObjectID != 0 {
			// Chunk 527 waits eight seconds after initial aggro, then waits
			// its first one-second tick before attempting a scarab spawn.
			state.spawnReadyAt = e.now().Add(9 * time.Second)
		}
		current.campaignArcturusStates[plan.ObjectID] = state
		e.registry.sessions[sessionKey] = current
		e.registry.mutex.Unlock()
		step := campaignArcturusSpawnStep{runtime: e, packet: packet.Autonomous(),
			sessionKey: sessionKey, generation: generation, objectID: plan.ObjectID,
			timestamp: timestamp + 1000, state: state}
		err := scheduleNPCProducer(e.registry, step.packet, time.Second, step.produce)
		if err != nil {
			e.registry.mutex.Lock()
			current = e.registry.sessions[sessionKey]
			if current.generation == generation && current.campaignArcturusStates[plan.ObjectID] == state {
				delete(current.campaignArcturusStates, plan.ObjectID)
			}
			e.registry.mutex.Unlock()
			return fmt.Errorf("arcturusSpawnSchedule: %w", err)
		}
	}
	return nil
}

func (e campaignArcturusSpawnStep) produce() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	current, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !isFound || current.generation != e.generation || current.isZoneTerminal() ||
		current.zone != e.state.zone || current.campaignArcturusStates[e.objectID] != e.state {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	boss, isBossFound := current.zone.NPCs().NPC(e.objectID)
	if !isBossFound || boss.IsDefeated || boss.HitPoint <= 0 {
		// An active launch still owns its reveal/landing cleanup.
		if e.state.launch == nil {
			delete(current.campaignArcturusStates, e.objectID)
		}
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	plans := make([]zonenpc.SpawnPlan, 0, 1)
	packets := make([][]byte, 0)
	var spawnErr error
	rank := zonenpc.ArcturusRank(boss.Plan.NounName)
	if rank < 1 || rank > 3 {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	now := e.runtime.now()
	if rank > 1 && !e.state.isTurretChecked && boss.IsFirstActionStarted && boss.TargetObjectID != 0 {
		cinematicRemaining, cinematicRadius := boss.IntroductionRemaining(now)
		// Chunk 97 calls TurretCheck after the first-aggro cinematic, before
		// its final one-second pause. It is not a spawn-time passive action.
		if !boss.IsIntroductionPending() || (cinematicRadius > 0 && cinematicRemaining == 0) {
			packets, spawnErr = e.startTurret(&current, boss)
			e.state.isTurretChecked = spawnErr == nil
		}
	}
	// CitadelBossPassive (chunk 527) ranks its one-second spawn roll.
	spawnChances := [...]float32{0.2, 0.25, 0.3}
	isSpawnActive := boss.TargetObjectID != 0 && len(current.zone.LiveNPCTargets()) > 0
	if isSpawnActive && e.state.spawnReadyAt.IsZero() {
		e.state.spawnReadyAt = now.Add(9 * time.Second)
	}
	if isSpawnActive && !now.Before(e.state.spawnReadyAt) && current.zone.NPCRandom().Float64() < float64(spawnChances[rank-1]) {
		var scarabPackets [][]byte
		var scarabErr error
		plans, scarabPackets, scarabErr = current.spawnArcturusScarab(boss, e.state.center)
		packets = append(packets, scarabPackets...)
		spawnErr = errors.Join(spawnErr, scarabErr)
	}
	e.runtime.registry.sessions[e.sessionKey] = current
	e.runtime.registry.mutex.Unlock()
	// A missing profile or a rejected placement must not permanently stop the passive.
	if spawnErr != nil {
		e.runtime.logger.Printf("Arcturus passive spawn omitted source=%d: %v", e.objectID, spawnErr)
	}
	if len(plans) > 0 {
		actionPackets, err := e.runtime.scheduleFirstActions(e.packet, e.sessionKey, e.generation, plans, e.timestamp)
		if err != nil {
			e.runtime.logger.Printf("Arcturus scarab actions omitted source=%d: %v", e.objectID, err)
		} else {
			packets = append(packets, actionPackets...)
		}
	}
	e.timestamp += 1000
	err := scheduleNPCProducer(e.runtime.registry, e.packet, time.Second, e.produce)
	if err != nil {
		return packets, fmt.Errorf("arcturusSpawnTick: %w", err)
	}
	return packets, nil
}

func (e *gameplayPeerSession) spawnArcturusScarab(boss zonenpc.Snapshot, center game.Vec3) ([]zonenpc.SpawnPlan, [][]byte, error) {
	rank := zonenpc.ArcturusRank(boss.Plan.NounName)
	classNames := [...]string{"citadelbasicsuicide.noun", "citadelbasicsuicide_2.noun", "citadelbasicsuicide_3.noun"}
	if rank < 1 || rank > len(classNames) {
		return nil, nil, errors.New("arcturus rank unavailable")
	}
	className := classNames[rank-1]
	nounName := fmt.Sprintf("CitadelBossMinon_v%d.Noun", rank)
	profile, profileErr := zonedifficulty.ProjectOwnedSummon(e.zone.DirectorDefinition(), nounName)
	if profileErr != nil {
		return nil, nil, fmt.Errorf("scarabProfile: %w", profileErr)
	}
	action, isActionFound := zonenpc.ActionProfileForNoun(className)
	if !isActionFound {
		return nil, nil, errors.New("arcturus scarab class unavailable")
	}
	radius, err := e.zone.SummonSpawnRadius(nounName, profile.FootprintRadius)
	if err != nil {
		return nil, nil, fmt.Errorf("scarabRadius: %w", err)
	}
	position, isFound, err := e.arcturusScarabPosition(center, radius)
	if err != nil {
		return nil, nil, fmt.Errorf("scarabProject: %w", err)
	}
	if !isFound {
		return nil, nil, nil
	}
	objectID, err := e.reserveCampaignObjectID()
	if err != nil {
		return nil, nil, fmt.Errorf("scarabReserve: %w", err)
	}
	action.FirstAggroAbilityName = "FirstAggro_CitadelBossMinion"
	action.FirstAggroAnimationName = "ctd_boss_tc_minion_drop_in"
	action.FirstAggroDelay = 900 * time.Millisecond
	action.IsFirstAggroDurationKnown = true
	plans := []zonenpc.SpawnPlan{{ObjectID: objectID, OwnerObjectID: boss.Plan.ObjectID,
		NounName: nounName, Position: position,
		LocusID: boss.Plan.LocusID, MarkerSetName: boss.Plan.MarkerSetName,
		IsEncounterAuxiliary: true, NPCProfile: profile, ActionProfile: action, IsActionKnown: true}}
	plans, err = e.zone.NPCs().Admit(plans, boss.TargetObjectID)
	if err != nil {
		return nil, nil, fmt.Errorf("scarabAdd: %w", err)
	}
	packets, err := npcraknet.TargetedSpawn(plans[0], boss.TargetObjectID)
	if err != nil {
		rollbackErr := e.zone.NPCs().RollbackAdd(plans)
		return nil, nil, fmt.Errorf("scarabMarshal: %w", errors.Join(err, rollbackErr))
	}
	err = e.zone.PublishNPCSpawn(zoneprojection.NPCSpawn{Plans: plans, TargetObjectID: boss.TargetObjectID}, e.binding.UserID, e.generation)
	if err != nil {
		rollbackErr := e.zone.NPCs().RollbackAdd(plans)
		return nil, nil, fmt.Errorf("scarabPublish: %w", errors.Join(err, rollbackErr))
	}
	return plans, packets, nil
}

func (e *gameplayPeerSession) arcturusScarabPosition(center game.Vec3, radius float32) (game.Vec3, bool, error) {
	const minimumDistance = 4
	const maximumDistance = 12
	mesh := e.zone.Navigation()
	random := e.zone.NPCRandom()
	for attempt := 0; attempt < 4; attempt++ {
		angle := random.Float64() * 2 * math.Pi
		distance := minimumDistance + random.Float64()*(maximumDistance-minimumDistance)
		position := center
		position.X += float32(math.Cos(angle) * distance)
		position.Y += float32(math.Sin(angle) * distance)
		if mesh == nil {
			return position, true, nil
		}
		projected, isProjected, err := zonenavigation.ProjectPosition(mesh, position, radius)
		if err != nil {
			return game.Vec3{}, false, fmt.Errorf("scarabAttempt[%d]: %w", attempt, err)
		}
		projectedDistance := projected.Sub(center).Length()
		if isProjected && projectedDistance >= minimumDistance && projectedDistance <= maximumDistance {
			return projected, true, nil
		}
	}
	return game.Vec3{}, false, nil
}
