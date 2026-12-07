package gameplay

import (
	"fmt"
	"slices"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

type arenaFireVent struct {
	marker     game.CampaignDirectorMarker
	warningAt  time.Time
	eruptionAt time.Time
	isWarned   bool
}

type arenaFireVents struct {
	startedAt time.Time
	random    *sim.SimulatorRandom
	vents     []arenaFireVent
}

func (e *arenaFireVent) rest(random *sim.SimulatorRandom, now time.Time) {
	e.warningAt, e.eruptionAt = fireVentDeadlines(random, now)
	e.isWarned = false
}

func (e *arenaFireVents) start(gameID uint32, round int, startedAt time.Time, markers []game.CampaignDirectorMarker) {
	e.startedAt = startedAt
	e.random = sim.NewSimulatorRandom(gameID ^ uint32(round+1)<<24 ^ 0x7d6b2b04)
	e.vents = make([]arenaFireVent, 0, len(markers))
	for _, marker := range markers {
		vent := arenaFireVent{marker: marker}
		vent.rest(e.random, startedAt)
		e.vents = append(e.vents, vent)
	}
}

func (e gameplayPendingRuntime) pollArenaFireVents(packet raknet.Packet) error {
	e.registry.mutex.Lock()
	member, isFound := e.registry.sessions[packet.Address.String()]
	match := e.registry.arenaMatches[member.binding.GameID]
	if !isFound || member.transportGeneration != packet.TransportGeneration ||
		member.binding.Mode != game.ModeArena || !member.stage.IsDungeon() ||
		match == nil || !match.isCombatActive || match.clock == nil {
		e.registry.mutex.Unlock()
		return nil
	}
	markers := e.setup.program.ArenaLevels[member.binding.Level].FireVents
	if len(markers) == 0 {
		e.registry.mutex.Unlock()
		return nil
	}
	state := &match.fireVents
	if state.startedAt != match.result.startedAt {
		state.start(member.binding.GameID, match.result.roundIndex, match.result.startedAt, markers)
	}
	runtime := campaignAbilityCommandRuntime{
		registry: e.registry, program: e.setup.program, modifierPool: e.modifierPool,
		effectPool: match.effectPool, npc: e.damage.npc, now: e.now, logger: e.logger,
	}
	job, err := state.advanceLocked(runtime, member.binding.GameID, match, packet.SourceTime)
	e.registry.mutex.Unlock()
	if job.match != nil {
		job.schedule()
	}
	if err != nil {
		return fmt.Errorf("ventAdvance: %w", err)
	}
	return nil
}

func (e *arenaFireVents) advanceLocked(runtime campaignAbilityCommandRuntime, gameID uint32, match *arenaMatchState, timestamp uint64) (arenaRoundEndJob, error) {
	now := runtime.now()
	isSquadDefeated := false
	packets := make([][]byte, 0)
	var err error
	for index := range e.vents {
		vent := &e.vents[index]
		if !vent.isWarned {
			if now.Before(vent.warningAt) {
				continue
			}
			var warningPacket []byte
			warningPacket, err = fireVentWarningPacket(vent.marker.MarkerID)
			if err != nil {
				break
			}
			vent.isWarned = true
			vent.eruptionAt = now.Add(fireVentWarningDuration)
			packets = append(packets, warningPacket)
			continue
		}
		if now.Before(vent.eruptionAt) {
			continue
		}
		var ventPackets [][]byte
		var isDefeated bool
		ventPackets, isDefeated, err = vent.eruptLocked(runtime, e.random, gameID, timestamp)
		packets = append(packets, ventPackets...)
		isSquadDefeated = isSquadDefeated || isDefeated
		vent.rest(e.random, now)
		if err != nil {
			break
		}
	}
	if len(packets) != 0 {
		runtime.registry.queueArenaForcePulsePacketsLocked(gameID, packets)
	}
	var job arenaRoundEndJob
	if isSquadDefeated {
		job = runtime.registry.finishArenaEnvironmentalDefeatLocked(gameID, match, runtime.modifierPool)
	}
	if err != nil {
		return job, fmt.Errorf("ventCycle: %w", err)
	}
	return job, nil
}

func (e *gameplaySessionRegistry) finishArenaEnvironmentalDefeatLocked(gameID uint32, match *arenaMatchState, pool *modifierPool) arenaRoundEndJob {
	var areTeamsAlive [2]bool
	for _, member := range e.sessions {
		if match.clock.isRoundSquad(member) && !member.isZoneGameOver() {
			areTeamsAlive[member.binding.Team-1] = true
		}
	}
	if areTeamsAlive[0] && areTeamsAlive[1] {
		return arenaRoundEndJob{}
	}
	return e.finishArenaRoundLocked(gameID, match.clock.deadlineWinnerLocked(), pool)
}

func (e arenaFireVent) eruptLocked(runtime campaignAbilityCommandRuntime, random *sim.SimulatorRandom, gameID uint32, timestamp uint64) ([][]byte, bool, error) {
	plan := zonenpc.SpawnPlan{Position: e.marker.Position, Rotation: e.marker.Rotation}
	packet, err := fireVentEruptionPacket(plan.Position, plan.InitialFacing())
	if err != nil {
		return nil, false, fmt.Errorf("ventEruption: %w", err)
	}
	packets := [][]byte{packet}
	targets := arenaAbilityTargets{runtime: runtime, isEnvironment: true, timestamp: timestamp,
		source: gameplayPeerSession{binding: game.GameplayBinding{GameID: gameID, Mode: game.ModeArena},
			controlledHeroState: controlledHeroState{playerPosition: raknet.Vector3(e.marker.Position)}},
		definition: sim.AbilityDefinition{IsDamageSourceFound: true, IsDamageTypeFound: true},
		hits:       make(map[uint32]arenaAbilityHit),
	}
	objectIDs := make([]uint32, 0)
	for _, member := range runtime.registry.sessions {
		if member.binding.GameID == gameID && member.binding.Mode == game.ModeArena && member.isArenaCombatActive && member.deployedHitPoint() > 0 {
			objectIDs = append(objectIDs, member.deployedObjectID)
		}
	}
	slices.Sort(objectIDs)
	isSquadDefeated := false
	for _, objectID := range objectIDs {
		target, isFound := targets.NPC(objectID)
		if !isFound || target.Plan.Position.Sub(plan.Position).Length() > 0.1+target.Plan.ActorFootprintRadius() {
			continue
		}
		damage, err := sim.SelectRankDamage(random, sim.DamageRange{Minimum: 10, Maximum: 20})
		if err != nil {
			return packets, isSquadDefeated, fmt.Errorf("ventDamageRoll: %w", err)
		}
		result, err := targets.Hit(zonenpc.HitRequest{
			SourceObjectID: e.marker.MarkerID, TargetObjectID: objectID, Damage: damage,
			Metadata: zonenpc.DamageMetadata{DamageSource: 1, DamageType: 3, DescriptorMask: 1 << 14},
		})
		if err != nil {
			return packets, isSquadDefeated, fmt.Errorf("ventHit: %w", err)
		}
		isSquadDefeated = isSquadDefeated || targets.hits[objectID].isTeamDefeated
		hitPackets, err := targets.packets([]zoneability.AreaResult{{Damage: result}})
		if err != nil {
			return packets, isSquadDefeated, fmt.Errorf("ventHitProject: %w", err)
		}
		packets = append(packets, hitPackets...)
		if result.IsDamageImmune {
			continue
		}
		asset := uint32(0x78da313e)
		effect, err := raknet.MarshalApplication(raknet.ServerEventContractMessage{SimpleSwarmEffectID: &asset, ObjectID: &objectID})
		if err != nil {
			return packets, isSquadDefeated, fmt.Errorf("ventHitEffect: %w", err)
		}
		packets = append(packets, effect)
	}
	return packets, isSquadDefeated, nil
}
