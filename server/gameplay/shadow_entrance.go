package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

func (e gameplayPendingRuntime) pollShadowEntranceEffectsLocked(world *zone.Zone) {
	if world.NPCs() == nil || e.registry.isClosed {
		return
	}
	for _, npc := range world.NPCs().SelectedSnapshots(zonenpc.SelectShadowEntranceEffect) {
		err := e.registry.syncShadowEntranceEffectLocked(world, e.effectPool, npc.Plan.ObjectID)
		if err != nil && e.logger != nil {
			e.logger.Printf("NPC Shadow Spawn effect deferred object=%d: %v", npc.Plan.ObjectID, err)
		}
	}
}

func (e *gameplaySessionRegistry) syncShadowEntranceEffectLocked(
	world *zone.Zone, pool *attachedEffectPool, objectID uint32,
) error {
	npc, isFound := world.NPCs().NPC(objectID)
	if !isFound {
		return nil
	}
	asset := npc.ShadowEntranceEffect(time.Now())
	if asset == "" {
		return nil
	}
	for _, effects := range e.channelEffects {
		if effects.isShadowEntrance && effects.world == world && effects.slots[0].objectID == objectID {
			return nil
		}
	}
	// Transfer reveal and animation first. Both the intro and the attachment
	// then drain through each recipient's ordered reliable packet queue.
	for sessionKey, member := range e.sessions {
		if member.zone != world || member.isZoneTerminal() || member.isRejoinPending || !member.dungeonSetup.IsCommitted() {
			continue
		}
		err := member.queueCampaignPresentation(nil)
		e.sessions[sessionKey] = member
		if err != nil {
			return fmt.Errorf("shadowIntroQueue: %w", err)
		}
	}
	effects, err := e.allocateNPCPresentationLocked(world, pool, objectID)
	if err != nil {
		return fmt.Errorf("shadowIntroSlot: %w", err)
	}
	effects.isShadowEntrance = true
	packet, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
		Slot: effects.slots[0].slot + 1, ObjectID: objectID,
		Asset: util.HashID(asset), IsForceAttached: true,
	})
	if err == nil {
		err = e.publishChannelEffectsLocked(effects, [][]byte{packet})
	}
	if err != nil {
		effects.Retire()
		return fmt.Errorf("shadowIntroPublish: %w", err)
	}
	return nil
}

func (e *channelEffects) isShadowEntranceObsolete() bool {
	if !e.isShadowEntrance {
		return false
	}
	if e.world.Context().Err() != nil {
		return true
	}
	npc, isFound := e.world.NPCs().NPC(e.slots[0].objectID)
	return !isFound || npc.ShadowEntranceEffect(time.Now()) == ""
}
