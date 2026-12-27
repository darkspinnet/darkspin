package gameplay

import (
	"log"

	"github.com/darkspinnet/darkspin/server/raknet"
)

func chargeRepulsionPacket(objectID uint32, isDisabled bool) []byte {
	packet, err := raknet.MarshalApplication(raknet.ObjectUpdateContractMessage{
		ObjectID: objectID, Object: raknet.ObjectReflection{IsRepulsionDisabled: &isDisabled},
	})
	if err != nil {
		log.Printf("Charge navigation update failed object=%d: %v", objectID, err)
		return nil
	}
	return packet
}

// Retire the temporary movement bonus before cancelling its scheduled restoration.
// Every caller holds the registry lock, just like animation retirement.
func (e *heroChargeRun) resetChargeSpeedLocked() [][]byte {
	e.mutex.Lock()
	if !e.isSpeedActive {
		e.mutex.Unlock()
		return nil
	}
	e.isSpeedActive = false
	e.movement.end()
	e.mutex.Unlock()
	var owner gameplayPeerSession
	if e.registry != nil {
		isCurrent := false
		for _, member := range e.registry.sessions {
			if member.zone == e.zone && member.binding.UserID == e.userID &&
				member.generation == e.generation && member.heroCharge == e &&
				member.deployedObjectID == e.ownerObjectID {
				owner = member
				isCurrent = true
				break
			}
		}
		if !isCurrent {
			return nil
		}
	}
	packet, err := owner.chargeMovementPacket(e.registry, e.ownerObjectID)
	if err != nil {
		log.Printf("RakNet charge speed retirement failed owner=%d: %v", e.ownerObjectID, err)
		return nil
	}
	packets := [][]byte{packet, chargeRepulsionPacket(e.ownerObjectID, false)}
	if e.registry != nil {
		e.registry.queueChargePacketsLocked(e.zone, packets)
		return nil
	}
	return packets
}
