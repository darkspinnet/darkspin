package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
)

func corruptorTauntPacket(objectID uint32, index int) ([]byte, error) {
	asset := util.HashID(fmt.Sprintf("scaldronTaunt%d.ServerEventDef", index))
	packet, err := raknet.MarshalApplication(raknet.ObjectEffectMessage{ObjectID: objectID, Asset: asset})
	if err != nil {
		return nil, fmt.Errorf("tauntPacket[%d]: %w", index, err)
	}
	return packet, nil
}

func corruptorPhaseTauntPacket(objectID uint32, phaseIndex int) ([]byte, error) {
	// Chunk 305 plays a taunt for the new one-based phase indices 1, 3 and 5.
	switch phaseIndex {
	case 0, 2, 4:
		packet, err := corruptorTauntPacket(objectID, phaseIndex/2+1)
		if err != nil {
			return nil, fmt.Errorf("phaseTaunt: %w", err)
		}
		return packet, nil
	default:
		return nil, nil
	}
}

func corruptorDamageTauntPackets(objectID uint32, tauntMask uint8) ([][]byte, error) {
	var packets [][]byte
	for index := range 5 {
		if tauntMask&(1<<index) == 0 {
			continue
		}
		packet, err := corruptorTauntPacket(objectID, index+4)
		if err != nil {
			return nil, fmt.Errorf("damageTaunt: %w", err)
		}
		packets = append(packets, packet)
	}
	return packets, nil
}

func (e *corruptorCinematicRun) scheduleStageTwoIntroTauntLocked() {
	if e.isDirectEntry {
		// Direct entry already publishes the taunt with its ten-second setup.
		return
	}
	deadline := e.entryAt.Add(campaignCorruptorActivationDelay)
	err := e.zone.Timeline().Schedule(e.key()+":intro-taunt", max(time.Duration(0), deadline.Sub(e.runtime.now())),
		e.playStageTwoIntroTaunt, e.runtime.timer.Schedule)
	if err != nil && e.runtime.logger != nil {
		e.runtime.logger.Printf("Corruptor stage two taunt deadline failed object=%d: %v", e.objectID, err)
	}
}

func (e *corruptorCinematicRun) playStageTwoIntroTaunt() {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	if !e.zone.IsActive() {
		return
	}
	boss, isFound := e.zone.NPCs().LiveNPC(e.objectID)
	if !isFound || boss.SecondAggroGeneration() != e.sourceGeneration {
		return
	}
	packet, err := corruptorTauntPacket(e.objectID, 4)
	if err != nil {
		if e.runtime.logger != nil {
			e.runtime.logger.Printf("Corruptor stage two taunt failed object=%d: %v", e.objectID, err)
		}
		return
	}
	e.queueLocked([][]byte{packet})
}
