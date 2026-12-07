package gameplay

import (
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	zonecontent "github.com/darkspinnet/darkspin/server/zone/content"
)

const (
	equipmentReductionModifier = "DamageReductionModifier"
	equipmentHasteModifier     = "AttackSpeedBoostModifier"
)

func (e gameplayPeerSession) equipmentGrants() game.EquipmentGrant {
	if e.deployedCreatureIndex >= uint32(len(e.binding.Creatures)) {
		return 0
	}
	return e.binding.Creatures[e.deployedCreatureIndex].EquipmentGrants
}

func (e gameplayPeerSession) isEquipmentModifierActive(name string, at time.Time) bool {
	run := e.heroModifier(util.HashID(name))
	return run != nil && run.creatureIndex == e.deployedCreatureIndex &&
		run.equipmentDeathRevision == e.voodooDeathRevision && at.Before(run.expiresAt)
}

func (e gameplayPeerSession) equipmentDamageReduction(at time.Time) float32 {
	if e.isEquipmentModifierActive(equipmentReductionModifier, at) {
		return 0.50
	}
	return 0
}

func (e gameplayPeerSession) equipmentAttackSpeed(at time.Time) float32 {
	if e.isEquipmentModifierActive(equipmentHasteModifier, at) {
		return 0.30
	}
	return 0
}

func (e gameplayActionRuntime) publishEquipmentAbilityProcs(packet raknet.Packet, peer gameplayPeerSession,
	ability zonecontent.HeroAbility, syncStamp uint8, packets [][]byte,
) [][]byte {
	grant := peer.equipmentGrants()
	if (!grant.Has(game.EquipmentGrantDamageReduction) && !grant.Has(game.EquipmentGrantAttackSpeed)) ||
		ability.ID == 0 || !ability.Definition.IsDescriptorFound || ability.Definition.DescriptorMask&2 != 0 {
		return nil
	}
	acceptedID, isAccepted := raknet.AcceptedAbilityForSync(packets, syncStamp)
	if !isAccepted || acceptedID != ability.ID {
		return nil
	}
	key := packet.Address.String()
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	current, isFound := e.registry.sessions[key]
	if !isFound || current.generation != peer.generation || current.transportGeneration != peer.transportGeneration ||
		current.deployedObjectID != peer.deployedObjectID || current.deployedCreatureIndex != peer.deployedCreatureIndex ||
		current.deployedHitPoint() <= 0 || e.ability.modifierPool == nil {
		return nil
	}
	random, err := e.registry.abilityRandomLocked(current)
	if err != nil {
		e.logger.Printf("Equipment ability proc RNG unavailable for object=%d: %v", peer.deployedObjectID, err)
		return nil
	}
	grant = current.equipmentGrants()
	var procPackets [][]byte
	if grant.Has(game.EquipmentGrantDamageReduction) && float32(random.Float64()) < 1 {
		started, startErr := e.startEquipmentAbilityProcLocked(packet, &current, equipmentReductionModifier, time.Second)
		if startErr != nil {
			e.logger.Printf("Equipment damage reduction start failed for object=%d: %v", peer.deployedObjectID, startErr)
		}
		procPackets = append(procPackets, started...)
	}
	if grant.Has(game.EquipmentGrantAttackSpeed) && ability.Definition.DescriptorMask&(1<<17) == 0 && float32(random.Float64()) < 1 {
		started, startErr := e.startEquipmentAbilityProcLocked(packet, &current, equipmentHasteModifier, 3*time.Second)
		if startErr != nil {
			e.logger.Printf("Equipment attack speed start failed for object=%d: %v", peer.deployedObjectID, startErr)
		}
		procPackets = append(procPackets, started...)
	}
	e.registry.sessions[key] = current
	return procPackets
}

func (e gameplayActionRuntime) startEquipmentAbilityProcLocked(packet raknet.Packet, member *gameplayPeerSession,
	name string, duration time.Duration,
) ([][]byte, error) {
	modifierID := util.HashID(name)
	previous := member.heroModifier(modifierID)
	instanceID := uint32(0)
	pool := e.ability.modifierPool
	if previous == nil {
		var err error
		instanceID, err = pool.Allocate()
		if err != nil {
			return nil, fmt.Errorf("procAllocate: %w", err)
		}
	} else {
		instanceID = previous.instanceID
	}
	isCommitted := false
	if previous == nil {
		defer releaseUncommittedEquipmentProc(pool, instanceID, &isCommitted, e.logger)
	}
	now := e.now()
	run := &heroModifierRun{modifierID: modifierID, instanceID: instanceID, objectID: member.deployedObjectID,
		creatureIndex: member.deployedCreatureIndex, stackCount: 1, duration: duration, expiresAt: now.Add(duration),
		equipmentDeathRevision: member.voodooDeathRevision}
	var message raknet.ApplicationMessage = raknet.ModifierCreatedMessage{
		TargetID: run.objectID, ModifierGUID: modifierID, InstanceID: run.instanceID,
		DurationMilliseconds: uint32(duration.Milliseconds()), StartMilliseconds: packet.SourceTime, StackCount: 1,
	}
	if previous != nil {
		message = raknet.ModifierUpdatedMessage{TargetID: run.objectID, InstanceID: run.instanceID,
			StartMilliseconds: int64(packet.SourceTime), StackCount: 1}
	}
	modifierPacket, err := raknet.MarshalApplication(message)
	if err != nil {
		return nil, fmt.Errorf("procMarshal: %w", err)
	}
	staged := *member
	staged.putHeroModifier(run)
	packets := [][]byte{modifierPacket}
	if name == equipmentHasteModifier {
		attributePacket, marshalErr := staged.marshalHeroSlowAttributes(run.objectID, staged.enemyAttackSpeed(), staged.enemyMovementSpeedBuff())
		if marshalErr != nil {
			return nil, fmt.Errorf("procHasteMarshal: %w", marshalErr)
		}
		packets = append(packets, attributePacket)
	}
	key := packet.Address.String()
	expiry := equipmentAbilityProcExpiry{runtime: e, key: key, generation: member.generation, run: run}
	producers := []raknet.ScheduledPacketProducer{{Delay: duration, Produce: expiry.produce}}
	identity := gameplayProducerIdentityFromSession(key, *member, true)
	producers = e.registry.producerGuard.scheduledProducersForIdentity(identity, producers)
	cancel, err := packet.Autonomous().ScheduleProducers(producers)
	if err != nil {
		return nil, fmt.Errorf("procSchedule: %w", err)
	}
	if cancel == nil {
		return nil, errors.New("equipment proc scheduler returned no cancellation")
	}
	run.cancel = cancel
	if previous != nil {
		previous.Cancel()
	}
	*member = staged
	isCommitted = true
	return packets, nil
}

func releaseUncommittedEquipmentProc(pool *modifierPool, instanceID uint32, isCommitted *bool, logger *log.Logger) {
	if *isCommitted {
		return
	}
	err := pool.Release(instanceID)
	if err != nil && logger != nil {
		logger.Printf("Equipment modifier instance rollback failed: %v", err)
	}
}

type equipmentAbilityProcExpiry struct {
	runtime    gameplayActionRuntime
	key        string
	generation uint64
	run        *heroModifierRun
}

func (e equipmentAbilityProcExpiry) produce() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	member, isFound := e.runtime.registry.sessions[e.key]
	if !isFound || member.generation != e.generation || !member.isHeroModifierCurrent(e.run) {
		return nil, nil
	}
	member.forgetHeroModifier(e.run)
	e.runtime.registry.sessions[e.key] = member
	packets, err := e.run.stopPresentation(e.runtime.ability.effectPool)
	releaseErr := e.runtime.ability.modifierPool.Release(e.run.instanceID)
	if err != nil || releaseErr != nil {
		return packets, fmt.Errorf("procExpire: %w", errors.Join(err, releaseErr))
	}
	if e.run.modifierID == util.HashID(equipmentHasteModifier) && member.deployedObjectID == e.run.objectID {
		packet, marshalErr := member.marshalHeroSlowAttributes(e.run.objectID, member.enemyAttackSpeed(), member.enemyMovementSpeedBuff())
		if marshalErr != nil {
			return packets, fmt.Errorf("procHasteExpire: %w", marshalErr)
		}
		packets = append(packets, packet)
	}
	return packets, nil
}
