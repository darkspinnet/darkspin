package raknet103

import (
	"errors"
	"fmt"

	"github.com/darkspinnet/darkspin/server/raknet"
)

func Active(leaderObjectID uint32, isFinalBoss bool) ([]byte, error) {
	if leaderObjectID == 0 {
		return nil, errors.New("boss active: zero leader")
	}
	packet, err := ActiveWithDisplayedBoss(leaderObjectID, isFinalBoss)
	if err != nil {
		return nil, fmt.Errorf("bossActive: %w", err)
	}
	return packet, nil
}

func ActiveWithDisplayedBoss(objectID uint32, isFinalBoss bool) ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.DirectorStateMessage{
		IsBossSpawned:    isFinalBoss,
		IsBossHorde:      isFinalBoss,
		IsCaptainSpawned: !isFinalBoss,
		IsHordeSpawned:   true,
		BossID:           objectID,
		IsBossIDPresent:  true,
	})
	if err != nil {
		return nil, fmt.Errorf("bossActiveMarshal: %w", err)
	}
	return packet, nil
}

func DisplayedBoss(objectID uint32) ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.DirectorStateMessage{BossID: objectID, IsBossIDPresent: true})
	if err != nil {
		return nil, fmt.Errorf("bossDisplayMarshal: %w", err)
	}
	return packet, nil
}

func AddPhase() ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.DirectorStateMessage{
		IsHordeSpawned: true,
	})
	if err != nil {
		return nil, fmt.Errorf("bossAddMarshal: %w", err)
	}
	return packet, nil
}

func Complete(leaderObjectID uint32) ([]byte, error) {
	if leaderObjectID == 0 {
		return nil, errors.New("boss complete: zero leader")
	}
	packet, err := marshalComplete(leaderObjectID)
	if err != nil {
		return nil, fmt.Errorf("bossComplete: %w", err)
	}
	return packet, nil
}

func CompleteWithoutDisplayedBoss() ([]byte, error) {
	packet, err := marshalComplete(0)
	if err != nil {
		return nil, fmt.Errorf("bossCompleteFlags: %w", err)
	}
	return packet, nil
}

func marshalComplete(leaderObjectID uint32) ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.DirectorStateMessage{
		IsBossSpawnedPresent:    true,
		IsBossHordePresent:      true,
		IsCaptainSpawnedPresent: true,
		IsBossComplete:          true,
		IsHordeSpawnedPresent:   true,
		BossID:                  leaderObjectID,
	})
	if err != nil {
		return nil, fmt.Errorf("bossCompleteMarshal: %w", err)
	}
	return packet, nil
}

// LeaderDefeated ends boss music immediately, independently of add clearance
// and the death presentation that gates encounter completion and Beam Out.
func LeaderDefeated() ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.DirectorStateMessage{
		IsBossSpawnedPresent:    true,
		IsBossHordePresent:      true,
		IsCaptainSpawnedPresent: true,
		IsHordeSpawned:          true,
	})
	if err != nil {
		return nil, fmt.Errorf("bossDefeatedMarshal: %w", err)
	}
	return packet, nil
}

// PartyDefeated clears the encounter cues without signaling boss completion.
func PartyDefeated() ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.DirectorStateMessage{
		IsBossSpawnedPresent:    true,
		IsBossHordePresent:      true,
		IsCaptainSpawnedPresent: true,
		IsHordeSpawnedPresent:   true,
		IsBossIDPresent:         true,
	})
	if err != nil {
		return nil, fmt.Errorf("partyDefeatedMarshal: %w", err)
	}
	return packet, nil
}
