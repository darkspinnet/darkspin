package raknet103

import (
	"errors"
	"fmt"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
)

type GhostFormRun struct {
	creatureIndex uint32
	instanceID    uint32
	objectID      uint32
	effectPool    AttachmentPool
	effectSlot    uint8
	drainSlot     uint8
	isEffectBound bool
	cancel        raknet.CancelSchedule
}

func NewGhostFormRun(
	creatureIndex uint32, instanceID uint32, objectID uint32,
	effectPool AttachmentPool,
) (*GhostFormRun, error) {
	if instanceID == 0 || objectID == 0 || effectPool == nil {
		return nil, errors.New("invalid Ghost Form run")
	}
	effectSlot, isAllocated := effectPool.Allocate(objectID)
	if !isAllocated {
		return nil, errors.New("Ghost Form effect slot unavailable")
	}
	return &GhostFormRun{
		creatureIndex: creatureIndex,
		instanceID:    instanceID,
		objectID:      objectID,
		effectPool:    effectPool,
		effectSlot:    effectSlot,
		isEffectBound: true,
	}, nil
}

func (r *GhostFormRun) InstanceID() uint32 {
	if r == nil {
		return 0
	}
	return r.instanceID
}

func (r *GhostFormRun) ObjectID() uint32 {
	if r == nil {
		return 0
	}
	return r.objectID
}

func (r *GhostFormRun) IsActive(creatureIndex uint32, isAlive bool) bool {
	return r != nil && r.creatureIndex == creatureIndex && isAlive
}

func (r *GhostFormRun) SetCancel(cancel raknet.CancelSchedule) {
	if r != nil {
		r.cancel = cancel
	}
}

func (r *GhostFormRun) Cancel() {
	if r == nil || r.cancel == nil {
		return
	}
	r.cancel()
	r.cancel = nil
}

func (r *GhostFormRun) EffectSlot() uint8 {
	if r == nil || !r.isEffectBound {
		return 0
	}
	return r.effectSlot + 1
}

func (r *GhostFormRun) ReleaseEffect() bool {
	if r == nil || !r.isEffectBound || r.effectPool == nil {
		return false
	}
	if r.drainSlot != 0 {
		r.effectPool.Release(r.objectID, r.drainSlot-1)
		r.drainSlot = 0
	}
	isReleased := r.effectPool.Release(r.objectID, r.effectSlot)
	r.isEffectBound = false
	return isReleased
}

// AttachDrainEffect adds the independent rank-five and rank-six target effect.
func (r *GhostFormRun) AttachDrainEffect() ([]byte, error) {
	slot, isAllocated := r.effectPool.Allocate(r.objectID)
	if !isAllocated {
		return nil, errors.New("Ghost Form drain slot unavailable")
	}
	r.drainSlot = slot + 1
	packet, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
		Slot: r.drainSlot, ObjectID: r.objectID, IsForceAttached: true,
		Asset: util.HashID("shadow_random01_impact_sparks_effect.ServerEventDef"),
	})
	if err != nil {
		r.effectPool.Release(r.objectID, slot)
		r.drainSlot = 0
		return nil, fmt.Errorf("ghostDrainEffect: %w", err)
	}
	return packet, nil
}

func GhostFormApplyPackets(
	objectID uint32, instanceID uint32, definition sim.AbilityDefinition,
	timestamp uint64, effectSlot uint8,
) ([][]byte, error) {
	if objectID == 0 || instanceID == 0 || definition.Duration <= 0 ||
		effectSlot == 0 {
		return nil, errors.New("ghost form start unavailable")
	}
	messages := []raknet.ApplicationMessage{
		raknet.ServerEventMessage{
			Asset: util.HashID(definition.MuzzleEffectName), ObjectID: objectID,
		},
		raknet.AttachedEffectMessage{
			Slot: effectSlot, IsForceAttached: true,
			Asset: util.HashID(definition.HitEffectName), ObjectID: objectID,
		},
		raknet.ModifierCreatedMessage{
			TargetID: objectID, ModifierGUID: definition.RootModifierID,
			InstanceID: instanceID, DurationMilliseconds: uint32(definition.Duration.Milliseconds()),
			StackCount: 1, StartMilliseconds: timestamp, NPCAffixAssetID: 0,
		},
	}
	packets, err := marshalMessages(messages, "ghostFormApply")
	if err != nil {
		return nil, fmt.Errorf("applyMarshal: %w", err)
	}
	return packets, nil
}

func (r *GhostFormRun) ExpiryPackets(timestamp uint64) ([][]byte, error) {
	if r == nil || r.objectID == 0 || r.instanceID == 0 || timestamp == 0 {
		return nil, errors.New("ghost form expiry unavailable")
	}
	packets, err := r.CleanupPackets()
	if err != nil {
		return nil, fmt.Errorf("expiryCleanup: %w", err)
	}
	animationPacket, err := raknet.MarshalApplication(raknet.SetAnimationStateMessage{
		ObjectID: r.objectID, Timestamp: timestamp, Scale: 1,
	})
	if err != nil {
		return nil, fmt.Errorf("expiryAnimation: %w", err)
	}
	return append(packets, animationPacket), nil
}

// CleanupPackets retires the attachment and HUD modifier without resetting
// another action's animation or inventing a client-clock timestamp.
func (r *GhostFormRun) CleanupPackets() ([][]byte, error) {
	if r == nil || r.objectID == 0 || r.instanceID == 0 {
		return nil, errors.New("ghost form cleanup unavailable")
	}
	messages := make([]raknet.ApplicationMessage, 0, 4)
	drainSlot := r.drainSlot
	if r.ReleaseEffect() {
		messages = append(messages,
			raknet.ServerEventMessage{
				Asset: util.HashID("shadow_ghostform_exit_stealth.ServerEventDef"), ObjectID: r.objectID,
			},
			raknet.AttachedEffectMessage{
				Slot: r.effectSlot + 1, IsRemovalRequested: true,
				IsHardStop: true, ObjectID: r.objectID,
			},
		)
	}
	if drainSlot != 0 {
		messages = append(messages, raknet.AttachedEffectMessage{
			Slot: drainSlot, ObjectID: r.objectID, IsRemovalRequested: true,
		})
	}
	messages = append(messages, raknet.ModifierDeletedMessage{
		TargetID: r.objectID, InstanceID: r.instanceID,
	})
	packets, err := marshalMessages(messages, "ghostFormCleanup")
	if err != nil {
		return nil, fmt.Errorf("cleanupMarshal: %w", err)
	}
	return packets, nil
}
