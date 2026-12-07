package gameplay

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

var drainerWarningAssets = [...]string{
	"shadow_explode_warning_buildup_stage1.ServerEventDef",
	"shadow_explode_warning_buildup_stage2.ServerEventDef",
	"shadow_explode_warning_buildup_stage3.ServerEventDef",
}

func (e gameplayPendingRuntime) pollDrainerWarningsLocked(world *zone.Zone) {
	if world.NPCs() == nil {
		return
	}
	for _, source := range world.NPCs().SelectedSnapshots(zonenpc.SelectDrainerWarning) {
		err := e.registry.syncDrainerWarningLocked(world, e.effectPool, source)
		if err != nil && e.logger != nil {
			e.logger.Printf("Drainer overload warning deferred object=%d: %v", source.Plan.ObjectID, err)
		}
	}
}

func (e *gameplaySessionRegistry) syncDrainerWarningLocked(world *zone.Zone, pool *attachedEffectPool, source zonenpc.Snapshot) error {
	stage := source.DrainerWarningStage()
	if stage == 0 {
		return nil
	}
	objectID := source.Plan.ObjectID
	for _, effects := range e.channelEffects {
		if effects.drainerWarningStage == stage && effects.world == world && effects.slots[0].objectID == objectID {
			return nil
		}
	}
	effects, err := e.allocateChannelEffectsLocked(world, pool, []uint32{objectID})
	if err != nil {
		return fmt.Errorf("warningSlot: %w", err)
	}
	effects.drainerWarningStage = stage
	packet, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
		Slot: effects.slots[0].slot + 1, ObjectID: objectID,
		Asset: util.HashID(drainerWarningAssets[stage-1]), IsForceAttached: true,
	})
	if err == nil {
		err = e.publishChannelEffectsLocked(effects, [][]byte{packet})
	}
	if err != nil {
		effects.Retire()
		return fmt.Errorf("warningPublish: %w", err)
	}
	return nil
}

func (e *channelEffects) isDrainerWarningObsolete() bool {
	if e.drainerWarningStage == 0 {
		return false
	}
	if e.world.Context().Err() != nil {
		return true
	}
	current, isFound := e.world.NPCs().NPC(e.slots[0].objectID)
	return !isFound || current.DrainerWarningStage() != e.drainerWarningStage
}
