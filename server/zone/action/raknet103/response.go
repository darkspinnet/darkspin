package raknet103

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
)

func Cancel(command raknet.ActionCommandData) ([]byte, error) {
	return reject(command, 0)
}

func Reject(command raknet.ActionCommandData) ([]byte, error) {
	return reject(command, 0xffffffff)
}

func reject(command raknet.ActionCommandData, userData uint32) ([]byte, error) {
	if command.Common.ObjectID == 0 {
		return nil, errors.New("invalid campaign action rejection")
	}
	packet, err := raknet.MarshalApplication(raknet.ActionCommandResponseMessage{
		SyncStamp: command.Common.Unknown[0], ResponseType: 2,
		ObjectID: command.Common.ObjectID, UserData: userData,
	})
	if err != nil {
		return nil, fmt.Errorf("actionRejectMarshal: %w", err)
	}
	return packet, nil
}

// Accept keeps native action ownership until releaseDelay. This helper has no
// cooldown argument, so it also uses that deadline as its cooldown boundary.
func Accept(
	command raknet.ActionCommandData, abilityName string, sourceTime uint64,
	commitDelay time.Duration, releaseDelay time.Duration,
) ([]byte, error) {
	if command.Common.ObjectID == 0 || abilityName == "" || commitDelay < 0 ||
		releaseDelay <= 0 || commitDelay > releaseDelay {
		return nil, errors.New("invalid campaign action acceptance")
	}
	return marshalAcceptance(command, abilityName, sourceTime, sourceTime+uint64(releaseDelay/time.Millisecond))
}

func AcceptImmediate(command raknet.ActionCommandData, abilityName string, sourceTime uint64) ([]byte, error) {
	if command.Common.ObjectID == 0 || abilityName == "" {
		return nil, errors.New("invalid immediate action acceptance")
	}
	return marshalAcceptance(command, abilityName, sourceTime, sourceTime)
}

func marshalAcceptance(command raknet.ActionCommandData, abilityName string, sourceTime uint64, releaseTime uint64) ([]byte, error) {
	packet, err := raknet.MarshalApplication(raknet.ActionCommandResponseMessage{
		SyncStamp:                command.Common.Unknown[0],
		ResponseType:             raknet.ActionResponseAccepted,
		ObjectID:                 util.HashID(abilityName),
		SourceStartMilliseconds:  sourceTime,
		SourceCommitMilliseconds: releaseTime,
		SourceEndMilliseconds:    releaseTime,
		UserData:                 0xffffffff,
	})
	if err != nil {
		return nil, fmt.Errorf("actionAcceptMarshal: %w", err)
	}
	return packet, nil
}
