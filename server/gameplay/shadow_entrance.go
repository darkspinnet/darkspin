package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/zone"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

func (e gameplayPendingRuntime) pollIntroductionEffectsLocked(world *zone.Zone) {
	if world.NPCs() == nil || e.registry.isClosed {
		return
	}
	for _, npc := range world.NPCs().SelectedSnapshots(zonenpc.SelectIntroductionEffect) {
		err := e.registry.syncIntroductionEffectLocked(world, e.effectPool, npc.Plan.ObjectID)
		if err != nil && e.logger != nil {
			e.logger.Printf("NPC entrance effect deferred object=%d: %v", npc.Plan.ObjectID, err)
		}
	}
}

func (e *gameplaySessionRegistry) syncIntroductionEffectLocked(
	world *zone.Zone, pool *attachedEffectPool, objectID uint32,
) error {
	npc, isFound := world.NPCs().NPC(objectID)
	if !isFound {
		return nil
	}
	asset := npc.IntroductionEffect(time.Now())
	if asset == "" {
		return nil
	}
	for _, effects := range e.channelEffects {
		if effects.isIntroAttachment && effects.world == world && effects.slots[0].objectID == objectID {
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
			return fmt.Errorf("introEffectQueue: %w", err)
		}
	}
	effects, err := e.publishNPCAttachmentLocked(world, pool, objectID, asset)
	if err != nil {
		return fmt.Errorf("introEffectPublish: %w", err)
	}
	effects.isIntroAttachment = true
	return nil
}

func (e *channelEffects) isIntroductionEffectObsolete() bool {
	if !e.isIntroAttachment {
		return false
	}
	if e.world.Context().Err() != nil {
		return true
	}
	npc, isFound := e.world.NPCs().NPC(e.slots[0].objectID)
	return !isFound || npc.IntroductionEffect(time.Now()) == ""
}
