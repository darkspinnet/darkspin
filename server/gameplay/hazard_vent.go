package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/sporenet"
	"github.com/darkspinnet/darkspin/server/util"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const fireVentWarningDuration = 2 * time.Second

// VentFlameCone (chunk 1008) waits a random 3–5 seconds, warns for two
// seconds, then emits hazard_plasma_geyser and one Elements/Energy hit.
// The pointer is shared by party sessions; each member publishes that phase
// once and takes damage independently, including while standing still.
type campaignFireVent struct {
	warningAt      time.Time
	eruptionAt     time.Time
	cycle          uint64
	completedCycle uint64
	completedAt    time.Time
}

func (e *gameplayPeerSession) pollFireVents(runtime campaignNPCActionRuntime, req raknet.Packet, now time.Time) ([][]byte, sporenet.PlayerStatDelta, error) {
	packets := make([][]byte, 0)
	stats := sporenet.PlayerStatDelta{}
	if e.fireVents == nil {
		e.fireVents = make(map[uint32]*campaignFireVent)
		e.fireVentWarnings = make(map[uint32]uint64)
		e.fireVentEruptions = make(map[uint32]uint64)
	}
	for _, vent := range e.fireVentSources() {
		if e.zone.NPCRandom() == nil {
			return nil, stats, fmt.Errorf("ventRandom: random unavailable")
		}
		objectID := vent.Plan.ObjectID
		state := e.fireVents[objectID]
		if state == nil {
			for _, ally := range runtime.registry.sessions {
				if ally.zone == e.zone && ally.fireVents[objectID] != nil {
					state = ally.fireVents[objectID]
					break
				}
			}
			if state == nil {
				state = &campaignFireVent{cycle: 1}
				state.rest(e, now)
			}
			e.fireVents[objectID] = state
		}
		if !now.Before(state.eruptionAt) {
			state.completedCycle = state.cycle
			state.completedAt = now
			state.cycle++
			state.rest(e, now)
		}
		if !now.Before(state.warningAt) && e.fireVentWarnings[objectID] != state.cycle {
			packet, err := fireVentWarningPacket(objectID)
			if err != nil {
				return nil, stats, fmt.Errorf("ventWarning: %w", err)
			}
			e.fireVentWarnings[objectID] = state.cycle
			packets = append(packets, packet)
		}
		cycle := state.completedCycle
		if cycle == 0 || !now.Before(state.completedAt.Add(time.Second)) {
			continue
		}
		if e.fireVentEruptions[objectID] != cycle {
			packet, err := fireVentEruptionPacket(vent.Plan.Position, vent.Facing)
			if err != nil {
				return nil, stats, fmt.Errorf("ventEruption: %w", err)
			}
			e.fireVentEruptions[objectID] = cycle
			packets = append(packets, packet)
			if e.deployedObjectID != 0 && e.deployedHitPoint() > 0 {
				target, isFound := e.zone.NPCContactTarget(e.deployedObjectID)
				if isFound && !runtime.isNPCTargetIntangibleLocked(e, target, now) {
					target, sampleErr := e.sampleNPCTarget(target, now)
					if sampleErr != nil {
						return nil, stats, fmt.Errorf("ventPosition: %w", sampleErr)
					}
					if target.Position.Sub(vent.Plan.Position).Length() >= 0.1+e.zone.NPCTargetSpatialRadius(target) {
						continue
					}
					profile := zonenpc.ActionProfile{Family: zonenpc.ActionRetainedArea,
						AbilityName: "VentFlameCone", MinimumDamage: 10, MaximumDamage: 20,
						IsRetainedVolumeDamage: true,
						DamageType:             3, DamageSource: 1, DescriptorMask: 1 << 14, IsDamageProfileKnown: true,
					}
					plan, err := zonenpc.PlanRetainedAreaAttackWithProfile(vent, target.ObjectID, target.Position, profile)
					if err != nil {
						return nil, stats, fmt.Errorf("ventPlan: %w", err)
					}
					result, err := zonenpc.CommitAttack(e.zone.NPCRandom(), plan, 0, runtime.program.Critical)
					if err != nil {
						return nil, stats, fmt.Errorf("ventRoll: %w", err)
					}
					hits, delta, isApplied, err := runtime.applyEnemyDamage(e, e.generation, plan, result, req.SourceTime, false, false, false)
					if err != nil {
						return nil, stats, fmt.Errorf("ventDamage: %w", err)
					}
					packets = append(packets, hits...)
					peerPackets := append([][]byte(nil), hits...)
					if isApplied {
						stats.PVEDamageTaken += delta.PVEDamageTaken
					}
					asset := uint32(0x78da313e)
					packet, err = raknet.MarshalApplication(raknet.ServerEventContractMessage{SimpleSwarmEffectID: &asset, ObjectID: &target.ObjectID})
					if err != nil {
						return nil, stats, fmt.Errorf("ventHit: %w", err)
					}
					packets = append(packets, packet)
					peerPackets = append(peerPackets, packet)
					err = e.publishFireVentHitAfterCommit(runtime.registry, req, peerPackets)
					if err != nil {
						return nil, stats, fmt.Errorf("ventHitPublish: %w", err)
					}
				}
			}
		}
	}
	return packets, stats, nil
}

// The caller holds registry.mutex. Capture this recipient's identity directly
// instead of asking producerGuard to acquire the same lock. Warnings and vent
// eruptions already have one phase receipt per member; only a recipient's hit
// feedback needs peer delivery after its local response commits.
func (e gameplayPeerSession) publishFireVentHitAfterCommit(registry *gameplaySessionRegistry, req raknet.Packet, packets [][]byte) error {
	if len(packets) == 0 {
		return nil
	}
	publication := campaignPeerPublication{
		registry: registry, identity: gameplayProducerIdentityFromSession(req.Address.String(), e, true),
		packets: clonePendingPackets(packets),
	}
	err := req.AfterResponseCommit(publication.commit)
	if err != nil {
		return fmt.Errorf("ventPeerCommit: %w", err)
	}
	return nil
}

// Vents are passive scenery. Keep selected scenery sources alongside any live
// fixture owners without requiring health or a death transition to activate.
func (e *gameplayPeerSession) fireVentSources() []zonenpc.Snapshot {
	vents := make([]zonenpc.Snapshot, 0)
	seenObjectIDs := make(map[uint32]bool)
	director := e.zone.DirectorDefinition()
	for _, vent := range e.zone.NPCs().SelectedSnapshots(zonenpc.SelectFireVent) {
		if director.SceneryHazardAbility(vent.Plan.NounName) != "VentFlameCone" {
			continue
		}
		seenObjectIDs[vent.Plan.ObjectID] = true
		if vent.IsPublished && !vent.IsDefeated {
			vents = append(vents, vent)
		}
	}
	if !director.IsInitialLayoutSelected {
		return vents
	}
	for _, set := range director.MarkerSets {
		for _, definition := range set.Definitions {
			if definition.MarkerID == 0 || seenObjectIDs[definition.MarkerID] ||
				director.SceneryHazardAbility(definition.NounName) != "VentFlameCone" {
				continue
			}
			fixture, isFixtureFound := e.zone.NPCs().NPC(definition.MarkerID)
			if isFixtureFound && (!fixture.IsPublished || fixture.IsDefeated) {
				continue
			}
			seenObjectIDs[definition.MarkerID] = true
			plan := zonenpc.SpawnPlan{ObjectID: definition.MarkerID,
				NounName: definition.NounName, Position: definition.Position, Rotation: definition.Rotation}
			vents = append(vents, zonenpc.Snapshot{Plan: plan, Facing: plan.InitialFacing()})
		}
	}
	return vents
}

func (e *campaignFireVent) rest(member *gameplayPeerSession, now time.Time) {
	e.warningAt, e.eruptionAt = fireVentDeadlines(member.zone.NPCRandom(), now)
}

func fireVentDeadlines(random *sim.SimulatorRandom, now time.Time) (time.Time, time.Time) {
	rest := 3 + int(random.Float64()*2)
	warningAt := now.Add(time.Duration(rest) * time.Second)
	return warningAt, warningAt.Add(fireVentWarningDuration)
}

func fireVentWarningPacket(objectID uint32) ([]byte, error) {
	asset := util.HashID("effect_Environment_Cryos_Geyser_Warning.ServerEventDef")
	packet, err := raknet.MarshalApplication(raknet.ServerEventContractMessage{Asset: &asset, ObjectID: &objectID})
	if err != nil {
		return nil, fmt.Errorf("ventWarningEncode: %w", err)
	}
	return packet, nil
}

func fireVentEruptionPacket(position, facing game.Vec3) ([]byte, error) {
	asset := util.HashID("hazard_plasma_geyser")
	location := raknet.Vector3(position)
	direction := raknet.Vector3(facing.Scale(-1))
	packet, err := raknet.MarshalApplication(raknet.ServerEventContractMessage{
		SimpleSwarmEffectID: &asset, Position: &location, Facing: &direction,
	})
	if err != nil {
		return nil, fmt.Errorf("ventEruptionEncode: %w", err)
	}
	return packet, nil
}
