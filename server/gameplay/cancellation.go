package gameplay

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/raknet"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	actionraknet "github.com/darkspinnet/darkspin/server/zone/action/raknet103"
)

// Build 103's 4DFB20 reuses the preceding ability request's index and token
// when queuing cancellation. 4DEF10 sends ActionCancel with a zero token.
type nativeAbilityCancellation struct {
	objectID            uint32
	creatureIndex       uint32
	generation          uint64
	transportGeneration uint64
	syncStamp           uint8
	isSet               bool
	webbedRelease       zoneaction.ReleaseReservation
	isWebbedInterrupted bool
	turretPlacement     *raknet.Vector3
}

func (e *gameplaySessionRegistry) rememberNativeAbilityRequest(
	sessionKey string, expected gameplayPeerSession, command raknet.ActionCommandData,
) {
	isAbility := command.Common.Type == raknet.ActionUseCharacterAbility ||
		command.Common.Type == raknet.ActionUseSquadAbility
	if !isAbility && command.Common.Type != raknet.ActionSwitchCharacter {
		return
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	current, isFound := e.sessions[sessionKey]
	if !isFound || current.generation != expected.generation ||
		current.transportGeneration != expected.transportGeneration ||
		current.deployedObjectID != command.Common.ObjectID {
		return
	}
	current.nativeAbilityCancellation = nativeAbilityCancellation{}
	// Basic attacks already own held-input and authored-hit continuations.
	// A newer basic request also replaces the native metadata used by cancel.
	if isAbility && command.Ability != nil && command.Ability.Index != 0 {
		current.nativeAbilityCancellation = nativeAbilityCancellation{
			objectID: command.Common.ObjectID, creatureIndex: current.deployedCreatureIndex,
			generation: current.generation, transportGeneration: current.transportGeneration,
			syncStamp: command.Common.Unknown[0],
			isSet:     true,
		}
	}
	e.sessions[sessionKey] = current
}

func (e gameplaySimpleActionRuntime) cancel(
	packet raknet.Packet, command raknet.ActionCommandData, isSessionFound bool,
) ([][]byte, error) {
	packets, err := e.cancelAction(packet, command, isSessionFound)
	if err != nil {
		return nil, fmt.Errorf("cancelAction: %w", err)
	}
	if !isSessionFound {
		return packets, nil
	}
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	current, isFound := e.registry.sessions[packet.Address.String()]
	original := current.nativeAbilityCancellation
	if !isFound || !original.isSet ||
		original.objectID != command.Common.ObjectID ||
		current.deployedObjectID != original.objectID ||
		current.deployedCreatureIndex != original.creatureIndex ||
		current.generation != original.generation ||
		current.transportGeneration != original.transportGeneration {
		return packets, nil
	}
	// Build 103 A05D12 and A21912 request reset on the original token.
	// Type 4 release and a response to Cancel's zero token cannot clear the
	// pending cancellation in 4DEC70. Persistent accepted effects remain owned
	// by their existing server runs; this completes only the native input token.
	completion, err := actionraknet.Cancel(raknet.ActionCommandData{
		Common: raknet.ActionCommon{
			ObjectID: original.objectID, Unknown: [3]byte{original.syncStamp},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("cancelCompletion: %w", err)
	}
	packets = append(packets, completion)
	if original.isWebbedInterrupted {
		// Build 103 completes the token on Cancel but keeps the cast pose.
		reset, resetErr := abilityraknet.AnimationReset(original.objectID, packet.SourceTime)
		if resetErr != nil {
			return nil, fmt.Errorf("webbedCancelReset: %w", resetErr)
		}
		packets = append(packets, reset)
	}
	current.basicSequence.ResetCombo()
	current.nativeAbilityCancellation = nativeAbilityCancellation{}
	e.registry.sessions[packet.Address.String()] = current
	return packets, nil
}
