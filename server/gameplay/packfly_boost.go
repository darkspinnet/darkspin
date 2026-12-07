package gameplay

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

func (e gameplayPendingRuntime) pollPackflyBoostsLocked(world *zone.Zone) {
	if world.NPCs() == nil || e.registry.isClosed {
		return
	}
	for _, effects := range e.registry.channelEffects {
		if effects.world == world && effects.isPackflyBoostObsolete() {
			// Build 103 removes the previous tier before adding the new effect.
			e.registry.commitChannelRemovalsLocked()
			break
		}
	}
	for _, source := range world.NPCs().SelectedSnapshots(zonenpc.SelectPackflyBoost) {
		err := e.registry.syncPackflyBoostLocked(world, e.effectPool, source)
		if err != nil && e.logger != nil {
			e.logger.Printf("Packfly boost deferred object=%d: %v", source.Plan.ObjectID, err)
		}
	}
}

func (e *gameplaySessionRegistry) syncPackflyBoostLocked(world *zone.Zone, pool *attachedEffectPool, source zonenpc.Snapshot) error {
	objectID := source.Plan.ObjectID
	assetName := source.PackflyBoostEffectName()
	if assetName == "" {
		return nil
	}
	for _, effects := range e.channelEffects {
		if effects.world == world && effects.packflyBoostAsset == assetName && effects.slots[0].objectID == objectID {
			return nil
		}
	}
	effects, err := e.allocateNPCPresentationLocked(world, pool, objectID)
	if err != nil {
		return fmt.Errorf("packflySlot: %w", err)
	}
	effects.packflyBoostAsset = assetName
	packet, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
		Slot: effects.slots[0].slot + 1, ObjectID: objectID, Asset: util.HashID(assetName), IsForceAttached: true,
	})
	if err == nil {
		err = e.publishChannelEffectsLocked(effects, [][]byte{packet})
	}
	if err != nil {
		effects.Retire()
		return fmt.Errorf("packflyPublish: %w", err)
	}
	return nil
}

func (e *channelEffects) isPackflyBoostObsolete() bool {
	if e.packflyBoostAsset == "" {
		return false
	}
	if e.world.Context().Err() != nil {
		return true
	}
	source, isFound := e.world.NPCs().NPC(e.slots[0].objectID)
	return !isFound || source.PackflyBoostEffectName() != e.packflyBoostAsset
}
