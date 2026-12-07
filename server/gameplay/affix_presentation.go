package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

var affixPresentations = [...]struct {
	kind  zonenpc.AffixPresentation
	asset string
}{
	{zonenpc.AffixPresentationResurrection, "status_self_rezzing.ServerEventDef"},
	{zonenpc.AffixPresentationReflective, "status_energy_resist_shader_effect.ServerEventDef"},
	{zonenpc.AffixPresentationShifted, "shifted_effect.ServerEventDef"},
}

func (e gameplayPendingRuntime) pollAffixPresentationsLocked(world *zone.Zone) {
	if world.NPCs() == nil || e.registry.isClosed {
		return
	}
	for _, effects := range e.registry.channelEffects {
		if effects.world == world && effects.isAffixPresentationObsolete() {
			e.registry.commitChannelRemovalsLocked()
			break
		}
	}
	now := time.Now()
	for _, source := range world.NPCs().SelectedSnapshots(zonenpc.SelectAffixPresentation) {
		for _, presentation := range affixPresentations {
			if !source.IsAffixPresentationActive(presentation.kind, now) {
				continue
			}
			err := e.registry.syncAffixPresentationLocked(world, e.effectPool, source.Plan.ObjectID,
				presentation.kind, presentation.asset,
			)
			if err != nil && e.logger != nil {
				e.logger.Printf("NPC affix effect deferred object=%d asset=%s: %v", source.Plan.ObjectID, presentation.asset, err)
			}
		}
	}
}

func (e *gameplaySessionRegistry) syncAffixPresentationLocked(
	world *zone.Zone, pool *attachedEffectPool, objectID uint32,
	presentation zonenpc.AffixPresentation, asset string,
) error {
	for _, effects := range e.channelEffects {
		if effects.affixPresentation == presentation && effects.world == world && effects.slots[0].objectID == objectID {
			return nil
		}
	}
	effects, err := e.allocateNPCPresentationLocked(world, pool, objectID)
	if err != nil {
		return fmt.Errorf("affixSlot: %w", err)
	}
	effects.affixPresentation = presentation
	packet, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
		Slot: effects.slots[0].slot + 1, ObjectID: objectID,
		Asset: util.HashID(asset), IsForceAttached: true,
	})
	if err == nil {
		err = e.publishChannelEffectsLocked(effects, [][]byte{packet})
	}
	if err != nil {
		effects.Retire()
		return fmt.Errorf("affixPublish: %w", err)
	}
	return nil
}

func (e *channelEffects) isAffixPresentationObsolete() bool {
	if e.affixPresentation == 0 {
		return false
	}
	if e.world.Context().Err() != nil {
		return true
	}
	source, isFound := e.world.NPCs().NPC(e.slots[0].objectID)
	return !isFound || !source.IsAffixPresentationActive(e.affixPresentation, time.Now())
}
