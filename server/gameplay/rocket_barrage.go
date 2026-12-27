package gameplay

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	geometryraknet "github.com/darkspinnet/darkspin/server/zone/geometry/raknet103"
)

const rocketBarrageRelaxAnimation = "missiletempest_active_relax"
const rocketAscentDistance = 16

// Build 103 chunk 287 alternates the local X offset before rotating the muzzle.
func rocketAscentOrigins(position raknet.Vector3, orientation raknet.Quaternion, count int) []sim.Position {
	origins := make([]sim.Position, count)
	offset := game.Vec3{X: 0.8, Y: -0.8, Z: 2}
	for index := range origins {
		rotated, err := geometryraknet.RotateVector(orientation, offset)
		if err != nil {
			// A missing cast orientation leaves the local offsets unrotated.
			rotated = offset
		}
		origins[index] = sim.Position(game.Vec3(position).Add(rotated))
		offset.X = -offset.X
	}
	return origins
}

func (e heroBurstStep) produceDescent() ([][]byte, error) {
	schedule := e.schedule
	schedule.runtime.registry.mutex.Lock()
	defer schedule.runtime.registry.mutex.Unlock()
	member, isFound := schedule.runtime.registry.sessions[schedule.sessionKey]
	if !schedule.isCurrent(member, isFound) || schedule.run.Now() >= e.deadline {
		return nil, nil
	}
	packets, err := schedule.run.Advance(context.Background(), e.deadline)
	if err != nil {
		return nil, fmt.Errorf("rocketDescent: %w", err)
	}
	return packets, nil
}

// The registry lock owns channel state. Projectile lifetime remains with the
// burst run, so interrupting the channel does not remove rockets in flight.
type rocketBarrageChannel struct {
	registry            *gameplaySessionRegistry
	scenarioCast        *scenarioRideCast
	run                 *abilityraknet.BurstRun
	startedAt           time.Time
	sourceTime          uint64
	objectID            uint32
	releasePacket       []byte
	reticleDeletePacket []byte
	isInterrupted       bool
}

func rocketBarrageReticle(objectID uint32, position raknet.Vector3) ([][]byte, []byte, error) {
	createPacket, err := raknet.MarshalApplication(raknet.ObjectCreateMessage{
		ObjectID: objectID, Noun: util.HashID("TabulaRasa.Noun"), Scale: 1,
		PositionX: position.X, PositionY: position.Y, PositionZ: position.Z,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("reticleCreate: %w", err)
	}
	effectPacket, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
		Slot: 1, ObjectID: objectID, IsForceAttached: true,
		Asset: util.HashID("cyber_missileTempest_targetReticle.ServerEventDef"),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("reticleEffect: %w", err)
	}
	deletePacket, err := raknet.MarshalApplication(raknet.ObjectDeleteMessage{ObjectID: []uint32{objectID}})
	if err != nil {
		return nil, nil, fmt.Errorf("reticleDelete: %w", err)
	}
	return [][]byte{createPacket, effectPacket}, deletePacket, nil
}

func (e *rocketBarrageChannel) releasePresentation(member *gameplayPeerSession, timestamp uint64) [][]byte {
	var packets [][]byte
	if member.deployedObjectID == e.objectID && member.deployedHitPoint() > 0 && !member.isZoneTerminal() {
		animation, err := abilityraknet.Animation(e.objectID, rocketBarrageRelaxAnimation, timestamp)
		if err != nil {
			log.Printf("Rocket Barrage relax animation failed object=%d: %v", e.objectID, err)
		} else {
			packets = append(packets, animation)
		}
	}
	if e.reticleDeletePacket != nil {
		packets = append(packets, e.reticleDeletePacket)
		e.reticleDeletePacket = nil
	}
	return packets
}

// Forced channel retirement runs with the gameplay registry locked and has no
// scheduled response whose commit could mirror the reticle deletion.
func (e *rocketBarrageChannel) queueRetirementPeersLocked(owner *gameplayPeerSession, packets [][]byte) {
	for key, member := range e.registry.sessions {
		if member.binding.GameID != owner.binding.GameID || member.binding.IsServerBot ||
			member.isRejoinPending || member.binding.UserID == owner.binding.UserID && member.generation == owner.generation {
			continue
		}
		if owner.binding.Mode == game.ModeArena {
			if member.binding.Mode == game.ModeArena && member.stage.IsDungeon() {
				member.queuePackets(packets)
				e.registry.sessions[key] = member
			}
			continue
		}
		if member.zone != owner.zone || !member.isCampaignPresentationAvailable() {
			continue
		}
		member.queueCampaignPackets(packets)
		e.registry.sessions[key] = member
	}
}

func (e *gameplayPeerSession) interruptRocketBarrage(now time.Time) {
	channel := e.rocketBarrage
	if channel == nil {
		return
	}
	e.rocketBarrage = nil
	channel.isInterrupted = true
	e.releaseScenarioRide(channel.scenarioCast, now)
	e.failScenarioRide(channel.scenarioCast, now, "Rocket Barrage channel interrupted")
	channel.run.StopLaunching()
	e.resetAbilityRelease()
	timestamp := channel.sourceTime + uint64(max(time.Duration(0), now.Sub(channel.startedAt))/time.Millisecond)
	presentationPackets := channel.releasePresentation(e, timestamp)
	channel.queueRetirementPeersLocked(e, presentationPackets)
	e.queuePackets(append([][]byte{channel.releasePacket}, presentationPackets...))
}
