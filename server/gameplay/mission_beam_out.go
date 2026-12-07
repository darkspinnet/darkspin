package gameplay

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	heroraknet "github.com/darkspinnet/darkspin/server/zone/hero/raknet103"
)

const missionBeamOutDuration = 500 * time.Millisecond

type missionBeamOutStep struct {
	registry     *gameplaySessionRegistry
	zone         *zone.Zone
	sessionKey   string
	generation   uint64
	objectID     uint32
	hidden       []byte
	ownerPackets [][]byte
	modifierPool *modifierPool
}

func missionBeamOutPresentation(member gameplayPeerSession, creature game.GameplayCreature, timestamp uint64) ([][]byte, []byte, error) {
	assetName := "character_exit_plasma_flame.ServerEventDef"
	switch creature.ElementType {
	case "bio":
		assetName = "character_exit_bio.ServerEventDef"
	case "necro":
		assetName = "character_exit_necro.ServerEventDef"
	case "cyber":
		assetName = "character_exit_cyber.ServerEventDef"
	case "chrono":
		assetName = "character_exit_spacetime.ServerEventDef"
	}
	position := zonePosition(member.playerPosition)
	stop, err := raknet.MarshalApplication(raknet.ObjectPlayerMoveMessage{
		ObjectID: member.deployedObjectID, GoalFlags: 0x20, GoalPosition: member.playerPosition,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("beamOutStop: %w", err)
	}
	packets, err := heroraknet.MissionBeamOutStart(member.deployedObjectID, assetName, position, timestamp)
	if err != nil {
		return nil, nil, fmt.Errorf("beamOutStart: %w", err)
	}
	hidden, err := heroraknet.Visibility(member.deployedObjectID, position, false)
	if err != nil {
		return nil, nil, fmt.Errorf("beamOutHide: %w", err)
	}
	return append([][]byte{stop}, packets...), hidden, nil
}

func (e missionBeamOutStep) addModifier(packets [][]byte, timestamp uint64) ([][]byte, error) {
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	member, isFound := e.registry.sessions[e.sessionKey]
	if !isFound || member.zone != e.zone || member.generation != e.generation || member.deployedObjectID != e.objectID {
		return packets, nil
	}
	if e.modifierPool == nil {
		return packets, errors.New("beam out modifier pool unavailable")
	}
	run, err := newCampaignNPCModifierRun(e.modifierPool)
	if err != nil {
		return packets, fmt.Errorf("beamOutAllocate: %w", err)
	}
	modifier, err := raknet.MarshalApplication(raknet.ModifierCreatedMessage{
		TargetID: e.objectID, ModifierGUID: util.HashID("BeamOutModifier"), InstanceID: run.instanceID,
		StackCount: 1, StartMilliseconds: timestamp,
	})
	if err != nil {
		_, releaseErr := run.release(e.modifierPool)
		return packets, fmt.Errorf("beamOutModifier: %w", errors.Join(err, releaseErr))
	}
	run.create()
	member.missionBeamOutModifier = run
	e.registry.sessions[e.sessionKey] = member
	return slices.Insert(packets, 1, modifier), nil
}

// Campaign completion and party result membership are already committed.
// Retire only the departing actor at the authored animation boundary.
func (e missionBeamOutStep) produce() ([][]byte, error) {
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	member, isFound := e.registry.sessions[e.sessionKey]
	if !isFound || member.zone != e.zone || member.generation != e.generation || member.deployedObjectID != e.objectID {
		return nil, nil
	}
	if e.zone.Hero() != nil {
		e.zone.Hero().Remove(member.binding.UserID, member.generation)
	}
	packets := [][]byte{e.hidden}
	if member.missionBeamOutModifier != nil {
		run := member.missionBeamOutModifier
		member.missionBeamOutModifier = nil
		e.registry.sessions[e.sessionKey] = member
		isCreated, releaseErr := run.release(e.modifierPool)
		if releaseErr != nil && e.registry.logger != nil {
			e.registry.logger.Printf("RakNet Beam Out modifier release user=%d: %v", member.binding.UserID, releaseErr)
		}
		if isCreated {
			deleted, err := raknet.MarshalApplication(raknet.ModifierDeletedMessage{TargetID: e.objectID, InstanceID: run.instanceID})
			if err == nil {
				packets = append(packets, deleted)
			} else if e.registry.logger != nil {
				e.registry.logger.Printf("RakNet Beam Out modifier delete user=%d: %v", member.binding.UserID, err)
			}
		}
	}
	e.queuePeersLocked(packets)
	return append(packets, e.ownerPackets...), nil
}

func (e missionBeamOutStep) queueStartAfterCommit(packet raknet.Packet, packets [][]byte) error {
	publication := missionBeamOutPublication{step: e, packets: packets}
	err := packet.AfterResponseCommit(publication.commit)
	if err != nil {
		return fmt.Errorf("beamOutPeerCommit: %w", err)
	}
	return nil
}

func (e missionBeamOutStep) queuePeersLocked(packets [][]byte) {
	for sessionKey, recipient := range e.registry.sessions {
		if sessionKey == e.sessionKey || recipient.zone != e.zone || recipient.isRejoinPending || !recipient.stage.IsDungeon() ||
			recipient.binding.IsServerBot || !recipient.isCampaignPresentationAvailable() {
			continue
		}
		recipient.queueCampaignPackets(packets)
		e.registry.sessions[sessionKey] = recipient
	}
}

type missionBeamOutPublication struct {
	step    missionBeamOutStep
	packets [][]byte
}

func (e missionBeamOutPublication) commit() {
	e.step.registry.mutex.Lock()
	defer e.step.registry.mutex.Unlock()
	member, isFound := e.step.registry.sessions[e.step.sessionKey]
	if isFound && member.zone == e.step.zone && member.generation == e.step.generation && member.deployedObjectID == e.step.objectID {
		e.step.queuePeersLocked(e.packets)
	}
}
