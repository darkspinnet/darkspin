package gameplay

import (
	"errors"
	"fmt"

	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
)

func (e campaignEnrageState) ApplyEnrageModifier(creatureIndex, targetObjectID uint32, isCompanion bool,
	instanceID, previousID uint32, damageBonus, hitPoint float32,
) error {
	if !isCompanion {
		err := e.ApplyEnrage(creatureIndex, targetObjectID, false, damageBonus, hitPoint)
		if err != nil {
			return fmt.Errorf("heroEnrage: %w", err)
		}
		return nil
	}
	companion := e.companionSession()
	if companion == nil {
		return errors.New("companion Enrage unavailable")
	}
	err := companion.ReplaceBuffModifierWithHitPoint(targetObjectID, instanceID, previousID,
		zonecompanion.Buff{DirectAttackDamage: damageBonus}, hitPoint)
	if err != nil {
		return fmt.Errorf("companionEnrage: %w", err)
	}
	return nil
}

func (e campaignEnrageState) RemoveEnrageModifier(creatureIndex, targetObjectID uint32, isCompanion bool,
	instanceID uint32, damageBonus float32,
) error {
	if !isCompanion {
		err := e.RemoveEnrage(creatureIndex, targetObjectID, false, damageBonus)
		if err != nil {
			return fmt.Errorf("heroEnrageRemove: %w", err)
		}
		return nil
	}
	companion := e.companionSession()
	if companion != nil {
		companion.ClearBuffModifier(targetObjectID, instanceID)
	}
	return nil
}

func (e campaignEnrageState) companionSession() *zonecompanion.Session {
	if e.companions != nil {
		return e.companions
	}
	if e.session == nil || e.session.zone == nil {
		return nil
	}
	return e.session.zone.Companion()
}
