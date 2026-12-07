package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

type arenaCryosGeyser struct {
	marker    game.CampaignDirectorMarker
	warningAt time.Time
	spoutAt   time.Time
}

type arenaCryosGeysers struct {
	startedAt time.Time
	random    *sim.SimulatorRandom
	geysers   []arenaCryosGeyser
}

func (e *arenaCryosGeyser) rest(random *sim.SimulatorRandom, at time.Time) error {
	rest, err := sim.ScriptRandom(random, 4, 7)
	if err != nil {
		return fmt.Errorf("geyserRest: %w", err)
	}
	e.warningAt = at.Add(time.Duration(rest) * time.Second)
	e.spoutAt = time.Time{}
	return nil
}

func (e *arenaCryosGeysers) start(gameID uint32, startedAt time.Time, round int, markers []game.CampaignDirectorMarker) error {
	random := sim.NewSimulatorRandom(gameID ^ uint32(round+1)<<24 ^ 0xe6b3c6af)
	geysers := make([]arenaCryosGeyser, 0, len(markers))
	for _, marker := range markers {
		geyser := arenaCryosGeyser{marker: marker}
		err := geyser.rest(random, startedAt)
		if err != nil {
			return fmt.Errorf("geyserStart: %w", err)
		}
		geysers = append(geysers, geyser)
	}
	e.startedAt = startedAt
	e.random = random
	e.geysers = geysers
	return nil
}

func (e gameplayPendingRuntime) pollArenaCryosGeysers(packet raknet.Packet) error {
	e.registry.mutex.Lock()
	member, isFound := e.registry.sessions[packet.Address.String()]
	match := e.registry.arenaMatches[member.binding.GameID]
	if !isFound || member.transportGeneration != packet.TransportGeneration || member.binding.Mode != game.ModeArena ||
		member.binding.Level != "cryos_2_PVP" || !member.stage.IsDungeon() ||
		match == nil || !match.isCombatActive || match.clock == nil {
		e.registry.mutex.Unlock()
		return nil
	}
	state := &match.cryosGeysers
	gameID := member.binding.GameID
	if state.startedAt != match.result.startedAt {
		markers := e.setup.program.ArenaLevels[member.binding.Level].CryosGeyserMarkers(gameID)
		err := state.start(gameID, match.result.startedAt, match.result.roundIndex, markers)
		if err != nil {
			e.registry.mutex.Unlock()
			return fmt.Errorf("geyserClock: %w", err)
		}
	}
	runtime := campaignAbilityCommandRuntime{
		registry: e.registry, program: e.setup.program, modifierPool: e.modifierPool,
		effectPool: match.effectPool, npc: e.damage.npc, now: e.now, logger: e.logger,
	}
	job, err := state.advanceLocked(runtime, gameID, match, packet.SourceTime)
	e.registry.mutex.Unlock()
	if job.match != nil {
		job.schedule()
	}
	if err != nil {
		return fmt.Errorf("geyserAdvance: %w", err)
	}
	return nil
}

func (e *arenaCryosGeysers) advanceLocked(runtime campaignAbilityCommandRuntime, gameID uint32, match *arenaMatchState, timestamp uint64) (arenaRoundEndJob, error) {
	now := runtime.now()
	var packets [][]byte
	var err error
	isSquadDefeated := false
	for index := range e.geysers {
		geyser := &e.geysers[index]
		if geyser.spoutAt.IsZero() {
			if now.Before(geyser.warningAt) {
				continue
			}
			var warning []byte
			warning, err = cryosGeyserWarningPacket(geyser.marker.MarkerID)
			if err != nil {
				break
			}
			packets = append(packets, warning)
			geyser.spoutAt = now.Add(2 * time.Second)
			continue
		}
		if now.Before(geyser.spoutAt) {
			continue
		}
		err = geyser.rest(e.random, now.Add(time.Second))
		if err != nil {
			break
		}
		var eruption [][]byte
		var isDefeated bool
		eruption, isDefeated, err = geyser.eruptLocked(runtime, e.random, gameID, timestamp)
		packets = append(packets, eruption...)
		isSquadDefeated = isSquadDefeated || isDefeated
		if err != nil {
			break
		}
	}
	runtime.registry.queueArenaForcePulsePacketsLocked(gameID, packets)
	job := arenaRoundEndJob{}
	if isSquadDefeated {
		job = runtime.registry.finishArenaEnvironmentalDefeatLocked(gameID, match, runtime.modifierPool)
	}
	if err != nil {
		return job, fmt.Errorf("geyserCycle: %w", err)
	}
	return job, nil
}

func (e arenaCryosGeyser) eruptLocked(runtime campaignAbilityCommandRuntime, random *sim.SimulatorRandom, gameID uint32, timestamp uint64) ([][]byte, bool, error) {
	packet, err := cryosGeyserSpoutPacket(e.marker.Position)
	if err != nil {
		return nil, false, fmt.Errorf("geyserSpout: %w", err)
	}
	packets := [][]byte{packet}
	targets := arenaAbilityTargets{
		runtime: runtime, isEnvironment: true, timestamp: timestamp,
		source: gameplayPeerSession{binding: game.GameplayBinding{GameID: gameID, Mode: game.ModeArena},
			controlledHeroState: controlledHeroState{playerPosition: raknet.Vector3(e.marker.Position)}},
		definition: sim.AbilityDefinition{IsDamageSourceFound: true, IsDamageTypeFound: true},
		hits:       make(map[uint32]arenaAbilityHit),
	}
	isSquadDefeated := false
	for _, target := range targets.LiveSnapshots() {
		objectID := target.Plan.ObjectID
		if _, isTrap := targets.damageableTrap(objectID); isTrap ||
			target.Plan.Position.Sub(e.marker.Position).Length() >= 0.1+target.Plan.ActorFootprintRadius() {
			continue
		}
		// An earlier victim's death can retire their owned body during this query.
		if _, isStillPresent := targets.NPC(objectID); !isStillPresent {
			continue
		}
		damage, err := sim.SelectRankDamage(random, sim.DamageRange{Minimum: 20, Maximum: 40})
		if err != nil {
			return packets, isSquadDefeated, fmt.Errorf("geyserRoll: %w", err)
		}
		result, err := targets.Hit(zonenpc.HitRequest{
			TargetObjectID: objectID, Damage: damage,
			Metadata: zonenpc.DamageMetadata{DamageSource: 1, DamageType: 3, DescriptorMask: 1 << 14},
		})
		if err != nil {
			return packets, isSquadDefeated, fmt.Errorf("geyserHit: %w", err)
		}
		isSquadDefeated = isSquadDefeated || targets.hits[objectID].isTeamDefeated
		hitPackets, err := targets.packets([]zoneability.AreaResult{{Damage: result}})
		if err != nil {
			return packets, isSquadDefeated, fmt.Errorf("geyserHitProject: %w", err)
		}
		packets = append(packets, hitPackets...)
		contact, err := cryosGeyserContactPacket(objectID)
		if err != nil {
			return packets, isSquadDefeated, fmt.Errorf("geyserContact: %w", err)
		}
		packets = append(packets, contact)
	}
	return packets, isSquadDefeated, nil
}

func cryosGeyserWarningPacket(objectID uint32) ([]byte, error) {
	asset := util.HashID("effect_Environment_Cryos_Geyser_Warning.ServerEventDef")
	packet, err := raknet.MarshalApplication(raknet.ServerEventContractMessage{Asset: &asset, ObjectID: &objectID})
	if err != nil {
		return nil, fmt.Errorf("geyserWarningMarshal: %w", err)
	}
	return packet, nil
}

func cryosGeyserSpoutPacket(position game.Vec3) ([]byte, error) {
	asset := uint32(0xa6120b9c)
	point := raknet.Vector3(position)
	packet, err := raknet.MarshalApplication(raknet.ServerEventContractMessage{SimpleSwarmEffectID: &asset, Position: &point})
	if err != nil {
		return nil, fmt.Errorf("geyserSpoutMarshal: %w", err)
	}
	return packet, nil
}

func cryosGeyserContactPacket(objectID uint32) ([]byte, error) {
	asset := uint32(0x78da313e)
	packet, err := raknet.MarshalApplication(raknet.ServerEventContractMessage{SimpleSwarmEffectID: &asset, ObjectID: &objectID})
	if err != nil {
		return nil, fmt.Errorf("geyserContactMarshal: %w", err)
	}
	return packet, nil
}
