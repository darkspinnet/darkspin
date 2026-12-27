package gameplay

import (
	"errors"
	"fmt"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
)

// Build 103 modifier 493 retains the aura's effect index until deactivation.
func (e fireTempestStep) attachEnrageEffectLocked(owner gameplayPeerSession) error {
	registry := e.run.runtime.registry
	effects, err := registry.allocateAbilityChannelEffectsLocked(owner, e.run.runtime.effectPool, []uint32{e.run.petObjectID})
	if errors.Is(err, errChannelAttachmentCapacity) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("fireTempestAuraAllocate: %w", err)
	}
	packet, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
		ObjectID: e.run.petObjectID, Slot: effects.Slots()[0].slot + 1,
		Asset: util.HashID(e.definition.ActivationEffectName), IsForceAttached: true,
	})
	if err != nil {
		effects.Retire()
		return fmt.Errorf("fireTempestAuraCreate: %w", err)
	}
	err = registry.publishChannelEffectsLocked(effects, [][]byte{packet})
	if err != nil {
		effects.Retire()
		return fmt.Errorf("fireTempestAuraPublish: %w", err)
	}
	e.run.enrageEffect = effects
	return nil
}

func (e *fireTempestActiveRun) retireEnrageEffect() {
	e.enrageEffect.Retire()
	e.enrageEffect = nil
}
