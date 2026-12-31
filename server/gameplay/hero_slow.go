package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	zonehero "github.com/darkspinnet/darkspin/server/zone/hero"
)

// Build 103's attribute updates replace each supplied attribute. The initial
// hero baseline includes equipment in 23/48; a temporary slow must compose with
// that baseline, rather than erase it when the slow is applied or removed.
func (e gameplayPeerSession) marshalHeroSlowAttributes(
	objectID uint32, attackSpeed float32, movementSpeed float32,
) ([]byte, error) {
	for index, creature := range e.binding.Creatures {
		if zonehero.ObjectID(e.binding.Slot, uint32(index)) != objectID {
			continue
		}
		attackSpeed += creature.PartAttribute[23]
		movementSpeed += creature.PartAttribute[48]
		passiveAttack, passiveMovement := e.lightspeedPassiveBonuses(uint32(index), time.Now())
		attackSpeed += passiveAttack
		if e.deployedObjectID == objectID {
			attackSpeed += e.equipmentAttackSpeed(time.Now())
		}
		movementSpeed += passiveMovement + e.chargeMovement.bonus(objectID)
		break
	}
	packet, err := marshalCampaignNPCSlowAttributes(objectID, min(attackSpeed, game.MaximumAttackSpeed), movementSpeed)
	if err != nil {
		return nil, fmt.Errorf("heroSlowMarshal: %w", err)
	}
	return packet, nil
}

func (e gameplayPeerSession) isOwnHero(objectID uint32) bool {
	for index := range e.binding.Creatures {
		if zonehero.ObjectID(e.binding.Slot, uint32(index)) == objectID {
			return true
		}
	}
	return false
}

// benchedHeroSlow sums the slows that still run on a hero who was switched out.
// The client keeps the attributes of his object, and a switch does not send
// them again: without an update he would come back with the old slow.
func (e gameplayPeerSession) benchedHeroSlow(objectID uint32) (float32, float32) {
	attackSpeed, movementSpeed := float32(0), float32(0)
	for _, run := range e.campaignNPCModifiers {
		if run == nil || run.record.TargetObjectID != objectID || !run.isActive() {
			continue
		}
		attackSpeed += run.record.AttackSpeed
		movementSpeed += run.record.MovementSpeedBuff
	}
	return max(float32(-0.9), min(float32(0), attackSpeed)), max(float32(-0.9), min(float32(0), movementSpeed))
}
