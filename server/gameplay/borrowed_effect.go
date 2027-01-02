package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
)

// Chunk 417 removes the borrowed modifiers during Overdrive and reapplies
// them afterward. Timers and companions belong to one such grant.
type borrowedPassiveEffects struct {
	ownerID      uint32
	isIncomplete bool
	linkID       uint32
	overdrive    uint64
	passiveIDs   [2]uint32
}

func (e gameplayPeerSession) currentBorrowedEffects(at time.Time) borrowedPassiveEffects {
	ids := e.borrowedPassiveIDs(at)
	if ids[0] == 0 || e.deployedHitPoint() <= 0 {
		return borrowedPassiveEffects{}
	}
	grant := borrowedPassiveEffects{ownerID: e.deployedObjectID, passiveIDs: ids}
	if link := e.activeSoulLink(at); link != nil {
		grant.linkID = link.instanceID
	} else {
		grant.overdrive = e.overdriveActivation
	}
	return grant
}

func (e gameplayPendingRuntime) pollBorrowedPassives(req, transport raknet.Packet) ([][]byte, error) {
	key := req.Address.String()
	e.registry.mutex.Lock()
	member, isFound := e.registry.sessions[key]
	if !isFound || member.transportGeneration != req.TransportGeneration || member.binding.Mode != game.ModeChain ||
		member.zone == nil || member.isRejoinPending || !member.stage.IsDungeon() || !member.dungeonSetup.IsCommitted() ||
		member.isZoneTerminal() || member.isHeroSelectionPending {
		e.registry.mutex.Unlock()
		return nil, nil
	}
	now := e.now()
	next := member.currentBorrowedEffects(now)
	previous := member.borrowedEffects
	settled := previous
	settled.isIncomplete = false
	var packets [][]byte
	var err error
	if settled == next && (!previous.isIncomplete || now.Before(member.borrowedRetryAt)) {
		packets, err = member.retireOverdriveDrones(now)
		if len(packets) != 0 {
			e.registry.sessions[key] = member
		}
		e.registry.mutex.Unlock()
	} else {
		// Repeating a failed grant every poll would make its effects blink.
		member.borrowedRetryAt = now.Add(time.Second)
		packets, err = e.exchangeBorrowedPassives(req, key, member, previous, next, now)
	}
	if len(packets) != 0 {
		// Finished packets go out even when a later passive failed. The state
		// behind them is committed and would never be sent again.
		// A bot's owner receives these packets directly in the poll response.
		publishErr := publishCampaignPeersAfterCommit(e.registry, transport, packets)
		if publishErr != nil {
			err = errors.Join(err, fmt.Errorf("borrowedPublish: %w", publishErr))
		}
	}
	if err != nil {
		return packets, fmt.Errorf("borrowedExchange: %w", err)
	}
	return packets, nil
}

// exchangeBorrowedPassives is called with the registry locked and unlocks it.
func (e gameplayPendingRuntime) exchangeBorrowedPassives(req raknet.Packet, key string, member gameplayPeerSession,
	previous, next borrowedPassiveEffects, now time.Time,
) ([][]byte, error) {
	packets := make([][]byte, 0)
	if previous.ownerID == member.deployedObjectID {
		for _, id := range previous.passiveIDs {
			removed, err := e.stopBorrowedEffectLocked(&member, id)
			if err != nil {
				e.registry.sessions[key] = member
				e.registry.mutex.Unlock()
				return packets, fmt.Errorf("borrowedStop: %w", err)
			}
			packets = append(packets, removed...)
		}
	}
	member.borrowedEffects = next
	for _, id := range next.passiveIDs {
		var added [][]byte
		var err error
		switch id {
		case util.HashID("TCShieldedSentinelPassive"):
			added, err = member.activateTCShield(member.deployedCreatureIndex, now, e.effectPool, e.registry)
		case util.HashID("FieldMedicPassive"):
			added, err = member.syncFieldMedicDrones(e.damage.npc.program, now)
		case util.HashID("SoulRavagerPassive"):
			added, err = member.syncSoulRavagerPresentation(e.registry)
		}
		if err != nil {
			member.borrowedEffects.isIncomplete = true
			e.registry.sessions[key] = member
			e.registry.mutex.Unlock()
			return packets, fmt.Errorf("borrowedApply: %w", err)
		}
		packets = append(packets, added...)
	}
	e.registry.sessions[key] = member
	e.registry.mutex.Unlock()
	for _, id := range next.passiveIDs {
		added, err := e.startBorrowedTimer(req, key, member.generation, id, member.isOverdriveActiveAt(now))
		if err != nil {
			e.registry.mutex.Lock()
			current, isCurrent := e.registry.sessions[key]
			if isCurrent && current.generation == member.generation && current.borrowedEffects == next {
				current.borrowedEffects.isIncomplete = true
				e.registry.sessions[key] = current
			}
			e.registry.mutex.Unlock()
			return packets, fmt.Errorf("borrowedTimer: %w", err)
		}
		packets = append(packets, added...)
	}
	return packets, nil
}

func (e gameplayPendingRuntime) stopBorrowedEffectLocked(member *gameplayPeerSession, id uint32) ([][]byte, error) {
	var packets [][]byte
	var err error
	switch id {
	case util.HashID("SupportHealerPassiveModifier"):
		packets, err = member.stopCampaignSagePassive()
	case util.HashID("TrapperStealthModifier"):
		packets, err = member.stopTrapperStealth()
	case util.HashID("FieldMedicPassive"):
		packets, err = member.stopFieldMedicDrone()
	case util.HashID("TCShieldedSentinelPassive"):
		member.resetTCShield(member.deployedCreatureIndex)
		packets, err = member.stopTCShield(member.deployedCreatureIndex, e.effectPool)
	case util.HashID("SoulRavagerPassive"):
		packets, err = member.clearSoulRavagerPresentation()
	case util.HashID("EnergySentinelPassive"):
		member.energySentinelPassive.Stop()
		member.energySentinelPassive = nil
	case util.HashID("FireTempestPassive"):
		run := member.fireTempestPassive
		if run == nil {
			return nil, nil
		}
		run.Stop()
		member.fireTempestPassive = nil
		packet, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
			Slot: run.effectSlot + 1, IsRemovalRequested: true, IsHardStop: true, ObjectID: run.objectID,
		})
		if err != nil {
			return nil, fmt.Errorf("fireDetach: %w", err)
		}
		return [][]byte{packet}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("passiveStop[%d]: %w", id, err)
	}
	return packets, nil
}

func (e gameplayPendingRuntime) startBorrowedTimer(req raknet.Packet, key string, generation uint64, id uint32, isOverdrive bool) ([][]byte, error) {
	switch id {
	case util.HashID("FireTempestPassive"):
		packet, err := e.setup.passive.start(req, key, generation)
		if err != nil {
			return nil, fmt.Errorf("fireCharge: %w", err)
		}
		if packet != nil {
			return [][]byte{packet}, nil
		}
	case util.HashID("EnergySentinelPassive"):
		err := e.setup.energyPassive.start(req, key, generation)
		if err != nil {
			return nil, fmt.Errorf("energyMark: %w", err)
		}
	case util.HashID("TrapperStealthModifier"):
		err := startTrapperStealth(e.damage, req, key, generation)
		if err != nil {
			return nil, fmt.Errorf("trapperStart: %w", err)
		}
	case util.HashID("SupportHealerPassiveModifier"):
		rank := uint32(1)
		if isOverdrive {
			rank = 3
		}
		switcher := e.action.switcher
		packets, poll, err := switcher.replaceSagePassive(req, key, generation, rank, true, time.Time{})
		if err != nil {
			return nil, fmt.Errorf("sageStart: %w", err)
		}
		switcher.commitSagePassive(key, generation, poll)
		return packets, nil
	}
	return nil, nil
}
