package gameplay

import (
	"errors"
	"fmt"
	"log"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
)

type equipmentManaShield struct {
	damage, absorbed, previousManaPoint, manaPoint float32
	isCommitted, isAccepted                        bool
}

func (e gameplayPeerSession) prepareEquipmentManaShield(damage float32, random *sim.SimulatorRandom) equipmentManaShield {
	return e.planEquipmentManaShield(damage, e.rollEquipmentManaShield(damage, random))
}

func (e gameplayPeerSession) rollEquipmentManaShield(damage float32, random *sim.SimulatorRandom) bool {
	return damage > 0 && random != nil && e.equipmentGrants().Has(game.EquipmentGrantManaShield) &&
		float32(random.Float64()) < float32(0.20)
}

func (e gameplayPeerSession) planEquipmentManaShield(damage float32, isTriggered bool) equipmentManaShield {
	manaPoint := e.deployedManaPoint()
	planned := equipmentManaShield{damage: damage, previousManaPoint: manaPoint, manaPoint: manaPoint}
	if !isTriggered {
		return planned
	}
	// Build-103 chunk482 requires mana left over after paying 33% of the hit.
	// An empty shield spends its whole balance and absorbs only 33% of it.
	planned.manaPoint = max(0, manaPoint-damage*float32(0.33))
	if planned.manaPoint > 0 {
		planned.damage = 0
	} else {
		planned.damage = damage - manaPoint*float32(0.33)
	}
	planned.absorbed = damage - planned.damage
	return planned
}

func (e equipmentManaShield) spendsMana() bool { return e.manaPoint < e.previousManaPoint }

func (e *equipmentManaShield) commit(member *gameplayPeerSession) ([]byte, error) {
	if !e.spendsMana() {
		return nil, nil
	}
	packet, err := raknet.MarshalApplication(raknet.CombatantDataDeltaMessage{
		ObjectID: member.deployedObjectID, ManaPoints: e.manaPoint, IsManaPointChanged: true,
	})
	if err != nil {
		return nil, fmt.Errorf("shieldManaMarshal: %w", err)
	}
	err = member.setDeployedManaPoints(e.manaPoint)
	if err != nil {
		rollbackErr := e.rollback(member)
		return nil, fmt.Errorf("shieldManaSpend: %w", errors.Join(err, rollbackErr))
	}
	e.isCommitted = true
	return packet, nil
}

func (e *equipmentManaShield) rollbackUnaccepted(member *gameplayPeerSession, logger *log.Logger, objectID uint32) {
	if !e.isCommitted || e.isAccepted {
		return
	}
	err := e.rollback(member)
	if err != nil && logger != nil {
		logger.Printf("Equipment Mana Shield rollback failed for object=%d: %v", objectID, err)
	}
}

func (e equipmentManaShield) rollback(member *gameplayPeerSession) error {
	if !e.spendsMana() {
		return nil
	}
	err := member.setDeployedManaPoints(e.previousManaPoint)
	if err != nil {
		return fmt.Errorf("shieldManaRestore: %w", err)
	}
	return nil
}
