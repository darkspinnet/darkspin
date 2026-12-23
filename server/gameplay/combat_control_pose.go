package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
)

func (e *gameplayPeerSession) releaseControlledAttackLocked() error {
	// Retained native attacks still own a predicted response token. Answer it
	// before changing the held generation that guards their retry producer.
	err := e.cancelPendingBasic()
	if err != nil {
		return fmt.Errorf("controlPending: %w", err)
	}
	e.campaignPlayerPursuitSession().Cancel()
	e.basicSequenceSession().ReleaseHeld()
	e.isBasicHeldAbilitySet = false
	return nil
}

func stopEnemyControlledHeroMovement(peerSession *gameplayPeerSession, at time.Time) ([][]byte, error) {
	err := peerSession.releaseControlledAttackLocked()
	if err != nil {
		return nil, fmt.Errorf("controlRelease: %w", err)
	}
	err = peerSession.stopPlayerMovement(at)
	if err != nil {
		return nil, fmt.Errorf("controlStop: %w", err)
	}
	packets, err := marshalPlayerMovementCorrection(
		peerSession.deployedObjectID, peerSession.playerPosition, raknet.Quaternion{W: 1},
	)
	if err != nil {
		return nil, fmt.Errorf("controlMarshal: %w", err)
	}
	return packets, nil
}
