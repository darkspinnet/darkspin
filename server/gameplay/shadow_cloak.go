package gameplay

import (
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// Build 103 Modifiers/0x9B39BD07.lua owns the separate immunity window.
const shadowCloakImmunityDuration = time.Second

type shadowCloakRuntime struct {
	npc          campaignNPCActionRuntime
	modifierPool *modifierPool
	packet       raknet.Packet
	sessionKey   string
}

func (e campaignAbilityCommandRuntime) prepareShadowCloakImmunity(
	cloak *heroModifierRun, creature game.GameplayCreature, startedAt time.Time, timestamp uint64,
) (*heroModifierRun, []byte, error) {
	duration, err := projectRecipientModifierDuration(shadowCloakImmunityDuration, 1<<4, creature, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("immunityDuration: %w", err)
	}
	instanceID, err := e.modifierPool.Allocate()
	if err != nil {
		return nil, nil, fmt.Errorf("immunityAllocate: %w", err)
	}
	run := &heroModifierRun{
		abilityID: cloak.abilityID, modifierID: util.HashID("DamageImmunityModifier"),
		creatureIndex: cloak.creatureIndex, instanceID: instanceID, objectID: cloak.objectID,
		stackCount: 1, isDamageImmune: true,
		duration: duration, expiresAt: startedAt.Add(duration),
	}
	packet, err := raknet.MarshalApplication(raknet.ModifierCreatedMessage{
		TargetID: run.objectID, ModifierGUID: run.modifierID, InstanceID: run.instanceID,
		DurationMilliseconds: uint32(run.duration.Milliseconds()), StackCount: run.stackCount,
		StartMilliseconds: timestamp,
	})
	if err != nil {
		releaseErr := e.modifierPool.Release(instanceID)
		return nil, nil, fmt.Errorf("immunityCreate: %w", errors.Join(err, releaseErr))
	}
	return run, packet, nil
}

func releaseUncommittedShadowCloakImmunity(pool *modifierPool, run *heroModifierRun, isCommitted *bool) {
	if *isCommitted {
		return
	}
	err := pool.Release(run.instanceID)
	if err != nil {
		log.Printf("Shadow Cloak immunity reservation release failed: %v", err)
	}
}

// The first UsedAbility event reveals the hero. A second use or TookDamage
// removes the rest of the modifier, including its AutoCrit grant.
func (e *gameplayPeerSession) dismissShadowCloak(
	run *heroModifierRun, isRemovingModifier bool,
) ([][]byte, []zonenpc.Snapshot, error) {
	var packets [][]byte
	var acquired []zonenpc.Snapshot
	var stealthErr error
	if run.isShadowStealth {
		var packet []byte
		acquired, packet, stealthErr = e.setShadowRavagerStealth(run.objectID, false)
		if stealthErr == nil {
			run.isShadowStealth = false
			packets = append(packets, packet)
		}
	}
	if !isRemovingModifier {
		if stealthErr != nil {
			return packets, acquired, fmt.Errorf("cloakReveal: %w", stealthErr)
		}
		return packets, acquired, nil
	}
	run.Remove(e)
	e.forgetHeroModifier(run)
	// The cast's expiry group can still own the independent immunity run.
	modifierPacket, marshalErr := effectraknet.ModifierDelete(run.objectID, run.instanceID)
	if marshalErr == nil {
		packets = append(packets, modifierPacket)
	}
	releaseErr := run.shadowCloak.modifierPool.Release(run.instanceID)
	err := errors.Join(stealthErr, marshalErr, releaseErr)
	if err != nil {
		return packets, acquired, fmt.Errorf("cloakRemove: %w", err)
	}
	return packets, acquired, nil
}

func (e *gameplayPeerSession) breakShadowCloakOnDamage(timestamp uint64) [][]byte {
	run := e.shadowCloakModifier()
	if run == nil {
		return nil
	}
	packets, acquired, err := e.dismissShadowCloak(run, true)
	if err != nil {
		log.Printf("Shadow Cloak damage cleanup failed object=%d: %v", run.objectID, err)
	}
	if len(acquired) == 0 {
		return packets
	}
	step := shadowCloakRetargetStep{
		runtime: run.shadowCloak, generation: e.generation, acquired: acquired, timestamp: timestamp,
	}
	// Damage commits hold the registry lock. Invoke NPC scheduling after it releases.
	if step.runtime.packet.ScheduleGroup == nil && step.runtime.packet.ScheduleGroupResult == nil {
		log.Printf("Shadow Cloak damage retarget scheduler unavailable object=%d", run.objectID)
		return packets
	}
	identity := gameplayProducerIdentityFromSession(step.runtime.sessionKey, *e, true)
	producer := raknet.ScheduledPacketProducer{Produce: step.produce}
	producer = step.runtime.npc.registry.producerGuard.scheduledProducer(identity, producer)
	producers := []raknet.ScheduledPacketProducer{producer}
	var cancel raknet.CancelSchedule
	if step.runtime.packet.ScheduleGroupResult != nil {
		cancel, err = step.runtime.packet.ScheduleGroupResult(producers, nil)
	} else {
		cancel, err = step.runtime.packet.ScheduleGroup(producers)
	}
	if err != nil {
		if cancel != nil {
			cancel()
		}
		log.Printf("Shadow Cloak damage retarget scheduling failed object=%d: %v", run.objectID, err)
	}
	return packets
}

type shadowCloakRetargetStep struct {
	runtime    *shadowCloakRuntime
	generation uint64
	acquired   []zonenpc.Snapshot
	timestamp  uint64
}

func (e shadowCloakRetargetStep) produce() ([][]byte, error) {
	packet := e.runtime.packet
	packet.SourceTime = e.timestamp
	packets, err := scheduleShadowRavagerTargets(e.runtime.npc, packet, e.runtime.sessionKey, e.generation, e.acquired)
	if err != nil {
		return nil, fmt.Errorf("cloakRetarget: %w", err)
	}
	return packets, nil
}
