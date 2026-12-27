package gameplay

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/darkspinnet/darkspin/server/attribute"
	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	zoneeffect "github.com/darkspinnet/darkspin/server/zone/effect"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

type fieldMedicBuffCapture struct {
	winners   []zoneeffect.Modifier
	originals []zoneeffect.Modifier
}

type fieldMedicHeroBuffRun struct {
	mutex               sync.Mutex
	zone                *zone.Zone
	arenaGameID         uint32
	effectInventory     *zoneeffect.Inventory
	userID              uint64
	generation          uint64
	expiresAt           time.Time
	isRetired           bool
	isReleased          bool
	instanceID          uint32
	targetObjectID      uint32
	targetOwnerObjectID uint32
	creatureIndex       uint32
	damageBuff          float32
	energyDamageBuff    float32
	attackSpeed         float32
	cooldownReduction   float32
	movementSpeedBuff   float32
	maximumHitPoint     float32
	isCompanion         bool
	cancel              raknet.CancelSchedule
}

func (e *fieldMedicHeroBuffRun) contains(member gameplayPeerSession) bool {
	if e.arenaGameID != 0 {
		return member.binding.Mode == game.ModeArena && member.binding.GameID == e.arenaGameID
	}
	return e.zone != nil && member.zone == e.zone
}

func (e *fieldMedicHeroBuffRun) inventory() *zoneeffect.Inventory {
	if e.effectInventory != nil {
		return e.effectInventory
	}
	if e.zone != nil {
		return e.zone.Effect()
	}
	return nil
}

func (e *fieldMedicHeroBuffRun) remove(peerSession *gameplayPeerSession) error {
	if e == nil || peerSession == nil ||
		(!e.isCompanion &&
			e.creatureIndex >= uint32(len(peerSession.binding.Creatures))) {
		return nil
	}
	if e.isCompanion {
		if peerSession.zone == nil {
			return nil
		}
		companion, isFound :=
			peerSession.zone.Companion().Snapshot(e.targetObjectID)
		if isFound && companion.UserID == e.userID && companion.PeerGeneration == e.generation &&
			companion.OwnerObjectID == e.targetOwnerObjectID {
			peerSession.zone.Companion().ClearMaximumHitPointPercent(e.targetObjectID, e.instanceID)
		}
		e.maximumHitPoint = 0
		return nil
	}
	profile := &peerSession.binding.Creatures[e.creatureIndex].DamageProfile
	profile.DamageBuff = max(float32(0), profile.DamageBuff-e.damageBuff)
	profile.EnergyDamageBuff = max(
		float32(0), profile.EnergyDamageBuff-e.energyDamageBuff,
	)
	timing := &peerSession.binding.Creatures[e.creatureIndex].TimingProfile
	timing.AttackSpeed = max(float32(0), timing.AttackSpeed-e.attackSpeed)
	timing.CooldownReduction = max(
		float32(0), timing.CooldownReduction-e.cooldownReduction,
	)
	creature := &peerSession.binding.Creatures[e.creatureIndex]
	creature.PassiveMovementIncrease = max(
		float32(0), creature.PassiveMovementIncrease-e.movementSpeedBuff,
	)
	if peerSession.binding.Mode == game.ModeArena {
		peerSession.arenaHitPointIncreases[e.creatureIndex] = max(float32(0), peerSession.arenaHitPointIncreases[e.creatureIndex]-e.maximumHitPoint)
	} else {
		peerSession.maximumHitPoints[e.creatureIndex] = max(float32(0), peerSession.maximumHitPoints[e.creatureIndex]-e.maximumHitPoint)
	}
	e.damageBuff = 0
	e.energyDamageBuff = 0
	e.attackSpeed = 0
	e.cooldownReduction = 0
	e.movementSpeedBuff = 0
	e.maximumHitPoint = 0
	return nil
}

func (e *gameplayPeerSession) stopFieldMedicHeroBuffs(pool *modifierPool) ([][]byte, error) {
	if e == nil {
		return nil, nil
	}
	packets := make([][]byte, 0)
	var retirementErr error
	for _, run := range e.fieldMedicHeroBuffs {
		retiredPackets, err := run.retire(e, pool)
		packets = append(packets, retiredPackets...)
		if err != nil {
			retirementErr = errors.Join(retirementErr, err)
		}
	}
	if retirementErr != nil {
		return packets, fmt.Errorf("heroRetire: %w", retirementErr)
	}
	return packets, nil
}

func fieldMedicCapturedBuffs(
	peerSession gameplayPeerSession, center game.Vec3, radius float32,
) fieldMedicBuffCapture {
	selected := make(map[uint32]zoneeffect.Modifier)
	originals := make([]zoneeffect.Modifier, 0)
	for _, modifier := range peerSession.zone.Effect().Snapshot() {
		if modifier.Kind != zoneeffect.ModifierKindBuff ||
			!isFieldMedicBuffSupported(modifier.GUID) ||
			!fieldMedicEnemyInRange(
				peerSession, modifier.TargetObjectID, center, radius,
			) {
			continue
		}
		originals = append(originals, modifier)
		current, isFound := selected[modifier.GUID]
		if !isFound || current.Rank < modifier.Rank {
			selected[modifier.GUID] = modifier
		}
	}
	winners := make([]zoneeffect.Modifier, 0, len(selected))
	for _, current := range selected {
		winners = append(winners, current)
	}
	sort.Slice(winners, func(left, right int) bool {
		if winners[left].GUID == winners[right].GUID {
			return winners[left].InstanceID < winners[right].InstanceID
		}
		return winners[left].GUID < winners[right].GUID
	})
	return fieldMedicBuffCapture{winners: winners, originals: originals}
}

func fieldMedicEnemyInRange(
	peerSession gameplayPeerSession, objectID uint32,
	center game.Vec3, radius float32,
) bool {
	npc, isFound := peerSession.zone.NPCs().NPC(objectID)
	return isFound && isFieldMedicEnemyInRange(npc, center, radius)
}

func isFieldMedicBuffSupported(guid uint32) bool {
	return guid == util.HashID(zonenpc.EnergyBuffModifierName) ||
		guid == util.HashID("NocturnaSpecialMunchModifier") ||
		guid == util.HashID("ZelemHasteBuff")
}

func (e fieldMedicActiveSchedule) removeEnemyBuffOriginalLocked(
	peerSession *gameplayPeerSession, modifier zoneeffect.Modifier,
) (bool, [][]byte, error) {
	if peerSession == nil || peerSession.zone == nil {
		return false, nil, nil
	}
	for key, run := range e.runtime.registry.basicHitModifiers[peerSession.zone.NPCs()] {
		if run.modifier.instanceID != modifier.InstanceID || key.modifier.Kind != zonenpc.BasicModifierHaste {
			continue
		}
		packets, err := e.runtime.registry.retireBasicHitModifierLocked(peerSession.zone.NPCs(), peerSession.zone.Effect(), key, e.runtime.modifierPool)
		if err != nil {
			return false, nil, fmt.Errorf("basicHasteRemove: %w", err)
		}
		return true, packets, nil
	}
	for sessionKey, candidate := range e.runtime.registry.sessions {
		if candidate.zone != peerSession.zone {
			continue
		}
		run := candidate.campaignNPCEnergyBuffs[modifier.TargetObjectID]
		if run != nil && run.modifier.instanceID == modifier.InstanceID {
			if run.cancel != nil {
				run.cancel()
				run.cancel = nil
			}
			candidate.zone.NPCs().ClearEnergyBuff(run.targetID, run.expiresAt)
			delete(candidate.campaignNPCEnergyBuffs, run.targetID)
			candidate.zone.Effect().Remove(modifier.InstanceID)
			candidate.untrackCampaignNPCModifier(run.modifier)
			e.runtime.registry.sessions[sessionKey] = candidate
			return e.releaseEnemyBuffOriginal(run.modifier, modifier)
		}
		munch := candidate.campaignNPCMunches[modifier.TargetObjectID]
		if munch != nil && munch.modifier.instanceID == modifier.InstanceID {
			candidate.zone.NPCs().ClearMunch(
				modifier.TargetObjectID, munch.expiresAt,
			)
			delete(candidate.campaignNPCMunches, modifier.TargetObjectID)
			candidate.zone.Effect().Remove(modifier.InstanceID)
			candidate.untrackCampaignNPCModifier(munch.modifier)
			e.runtime.registry.sessions[sessionKey] = candidate
			return e.releaseEnemyBuffOriginal(munch.modifier, modifier)
		}
		haste := candidate.campaignNPCModifiers[modifier.InstanceID]
		if haste == nil || haste.record.GUID != util.HashID("ZelemHasteBuff") {
			continue
		}
		if haste.cancel != nil {
			haste.cancel()
			haste.cancel = nil
		}
		candidate.zone.Effect().Remove(modifier.InstanceID)
		candidate.untrackCampaignNPCModifier(haste)
		e.runtime.registry.sessions[sessionKey] = candidate
		return e.releaseEnemyBuffOriginal(haste, modifier)
	}
	return false, nil, nil
}

func (e fieldMedicActiveSchedule) releaseEnemyBuffOriginal(
	run *campaignNPCModifierRun, modifier zoneeffect.Modifier,
) (bool, [][]byte, error) {
	isCreated, err := run.release(e.runtime.modifierPool)
	if err != nil {
		return false, nil, fmt.Errorf("fieldMedicBuffRelease: %w", err)
	}
	if !isCreated {
		return true, nil, nil
	}
	packet, err := effectraknet.ModifierDelete(
		modifier.TargetObjectID, modifier.InstanceID,
	)
	if err != nil {
		return false, nil, fmt.Errorf("fieldMedicBuffDelete: %w", err)
	}
	return true, [][]byte{packet}, nil
}

type fieldMedicHeroBuffExpiry struct {
	runtime campaignAbilityCommandRuntime
	run     *fieldMedicHeroBuffRun
}

func (e fieldMedicHeroBuffExpiry) execute() {
	packets, err := e.produce()
	if err != nil && e.runtime.logger != nil {
		e.runtime.logger.Printf("RakNet Field Medic buff expiry failed instance=%d: %v", e.run.instanceID, err)
	}
	if len(packets) != 0 && e.runtime.logger != nil {
		e.runtime.logger.Printf("RakNet Field Medic expiry returned unqueued packets instance=%d", e.run.instanceID)
	}
	e.run.retryRetirement(e.runtime, e.execute)
}

func (e fieldMedicHeroBuffExpiry) produce() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	for sessionKey, peerSession := range e.runtime.registry.sessions {
		if !e.run.contains(peerSession) || peerSession.generation != e.run.generation ||
			peerSession.binding.UserID != e.run.userID ||
			peerSession.fieldMedicHeroBuffs[e.run.instanceID] != e.run {
			continue
		}
		packets, err := e.run.retire(&peerSession, e.runtime.modifierPool)
		e.runtime.registry.sessions[sessionKey] = peerSession
		e.runtime.registry.queueAbilityFieldMedicPacketsLocked(peerSession, packets)
		releaseErr := e.run.release(e.runtime.modifierPool)
		if releaseErr != nil {
			err = errors.Join(err, releaseErr)
		}
		if e.run.isRetired {
			delete(peerSession.fieldMedicHeroBuffs, e.run.instanceID)
		}
		if err != nil {
			return nil, fmt.Errorf("heroExpiry: %w", err)
		}
		return nil, nil
	}
	packets, err := e.run.retireMissingRecipient()
	e.runtime.registry.queueFieldMedicRealmPacketsLocked(e.run.zone, e.run.arenaGameID, packets)
	releaseErr := e.run.release(e.runtime.modifierPool)
	if err != nil || releaseErr != nil {
		return nil, fmt.Errorf("missingRecipient: %w", errors.Join(err, releaseErr))
	}
	return nil, nil
}
func fieldMedicTargetResourcePackets(
	peerSession gameplayPeerSession, run *fieldMedicHeroBuffRun,
) ([][]byte, error) {
	if run == nil {
		return nil, errors.New("field medic buff unavailable")
	}
	if !run.isCompanion {
		packet, err :=
			peerSession.marshalCampaignCharacterResource(run.creatureIndex)
		if err != nil {
			return nil, fmt.Errorf("fieldMedicHeroResource: %w", err)
		}
		// Capacity changes and clamps affect the native combatant as well as
		// the squad HUD, including a benched hero's cached object. Publishing
		// only the HUD leaves stale HP until that hero is deployed again.
		if peerSession.squad != nil {
			character, isCharacterFound := peerSession.squad.Character(run.creatureIndex)
			if !isCharacterFound {
				return nil, errors.New("field medic hero resource unavailable")
			}
			maximumPacket, maximumErr := raknet.MarshalApplication(raknet.AttributeDataUpdateMessage{
				ObjectID: run.targetObjectID, Value: map[uint8]float32{4: peerSession.characterHitPointMaximum(run.creatureIndex)},
			})
			if maximumErr != nil {
				return nil, fmt.Errorf("fieldMedicMaximum: %w", maximumErr)
			}
			healthPacket, healthErr := raknet.MarshalApplication(raknet.CombatantDataDeltaMessage{
				ObjectID: run.targetObjectID, HitPoints: character.HitPoints, IsHitPointChanged: true,
			})
			if healthErr != nil {
				return nil, fmt.Errorf("fieldMedicHealth: %w", healthErr)
			}
			return [][]byte{packet, maximumPacket, healthPacket}, nil
		}
		return [][]byte{packet}, nil
	}
	if peerSession.zone == nil {
		return nil, errors.New("field medic companion zone unavailable")
	}
	companion, isFound :=
		peerSession.zone.Companion().Snapshot(run.targetObjectID)
	if !isFound || companion.UserID != run.userID || companion.PeerGeneration != run.generation ||
		companion.OwnerObjectID != run.targetOwnerObjectID {
		return nil, nil
	}
	healthPacket, err := raknet.MarshalApplication(raknet.CombatantDataDeltaMessage{
		ObjectID: companion.ObjectID, HitPoints: companion.HitPoint,
		IsHitPointChanged: true,
	})
	if err != nil {
		return nil, fmt.Errorf("fieldMedicCompanionHealth: %w", err)
	}
	attributePacket, err := raknet.MarshalApplication(
		raknet.AttributeDataUpdateMessage{
			ObjectID: companion.ObjectID,
			Value:    map[uint8]float32{4: companion.MaximumHitPoint},
		},
	)
	if err != nil {
		return nil, fmt.Errorf("fieldMedicCompanionMaximum: %w", err)
	}
	return [][]byte{attributePacket, healthPacket}, nil
}

func (r campaignAbilityCommandRuntime) applyFieldMedicSupportHealthBuff(
	packet raknet.Packet, sourceSessionKey string, sourceObjectID uint32,
	target fieldMedicHealingTarget,
	definition sim.AbilityDefinition,
) ([][]byte, error) {
	if definition.Name != "FieldMedicSupport" || sourceObjectID == 0 ||
		definition.RootModifierID == 0 || definition.StatusDuration <= 0 {
		return nil, nil
	}
	healthContribution := r.program.FieldMedicHealthContribution
	if healthContribution.Handle == 0 || healthContribution.Operation != attribute.PercentChange {
		return nil, errors.New("field medic health contribution unavailable")
	}
	r.registry.mutex.Lock()
	defer r.registry.mutex.Unlock()
	peerSession, isFound := r.registry.sessions[target.sessionKey]
	sourceSession, isSourceFound := r.registry.sessions[sourceSessionKey]
	if !isFound || peerSession.generation != target.generation ||
		!isSourceFound || sourceSession.deployedObjectID != sourceObjectID ||
		!isActivePartyRecipient(peerSession, sourceSession) ||
		(!target.isCompanion &&
			(target.creatureIndex >= uint32(len(peerSession.binding.Creatures)) ||
				peerSession.deployedCreatureIndex != target.creatureIndex ||
				peerSession.deployedObjectID != target.objectID ||
				peerSession.deployedHitPoint() <= 0)) {
		return nil, nil
	}
	if !target.isCompanion {
		recipient := peerSession.binding.Creatures[target.creatureIndex]
		duration, durationErr := projectRecipientModifierDuration(definition.StatusDuration, 1<<4, recipient, 0)
		if durationErr != nil {
			return nil, fmt.Errorf("healthDuration: %w", durationErr)
		}
		definition.StatusDuration = duration
	}
	inventory, err := r.registry.abilityEffectsLocked(peerSession)
	if err != nil {
		return nil, fmt.Errorf("healthInventory: %w", err)
	}

	packets := make([][]byte, 0, 3)
	isHealthReplacement := false
	refreshHitPoint := float32(0)
	refreshMaximum := float32(0)
	for instanceID, previous := range peerSession.fieldMedicHeroBuffs {
		if previous == nil || previous.maximumHitPoint <= 0 ||
			previous.targetObjectID != target.objectID {
			continue
		}
		if target.isCompanion {
			companion, isCompanionFound := peerSession.zone.Companion().Snapshot(target.objectID)
			if isCompanionFound {
				refreshHitPoint = companion.HitPoint
			}
		} else {
			refreshHitPoint = peerSession.deployedHitPoint()
			refreshMaximum = peerSession.characterHitPointMaximum(target.creatureIndex)
		}
		retiredPackets, err := previous.retire(&peerSession, r.modifierPool)
		peerSession.queueCampaignPackets(retiredPackets)
		r.registry.sessions[target.sessionKey] = peerSession
		r.registry.queueAbilityFieldMedicPacketsLocked(peerSession, retiredPackets, peerSession.binding.UserID)
		if err != nil {
			return nil, fmt.Errorf("fieldMedicHealthReplace: %w", err)
		}
		err = previous.release(r.modifierPool)
		if err != nil {
			return nil, fmt.Errorf("healthReplaceRelease: %w", err)
		}
		delete(peerSession.fieldMedicHeroBuffs, instanceID)
		isHealthReplacement = true
	}

	var baseMaximumHitPoint, previousHitPoint float32
	if target.isCompanion {
		companion, isCompanionFound :=
			peerSession.zone.Companion().Snapshot(target.objectID)
		if !isCompanionFound || !isPartyCompanionOwner(companion, peerSession) ||
			!companion.IsTargetable || companion.HitPoint <= 0 {
			return nil, nil
		}
		baseMaximumHitPoint = companion.MaximumHitPoint
		previousHitPoint = companion.HitPoint
	} else {
		baseMaximumHitPoint = peerSession.characterHitPointMaximum(target.creatureIndex)
		previousHitPoint = peerSession.deployedHitPoint()
	}
	if baseMaximumHitPoint <= 0 {
		baseMaximumHitPoint = campaignHeroResourceFallback
	}
	projectedMaximum, err := attribute.Resolve(baseMaximumHitPoint, []attribute.Contribution{healthContribution})
	if err != nil {
		return nil, fmt.Errorf("healthProject: %w", err)
	}
	maximumHitPoint := projectedMaximum - baseMaximumHitPoint
	instanceID, err := r.modifierPool.Allocate()
	if err != nil {
		return nil, fmt.Errorf("fieldMedicHealthAllocate: %w", err)
	}
	run := &fieldMedicHeroBuffRun{
		arenaGameID: arenaAbilityGameID(peerSession), effectInventory: inventory,
		zone: peerSession.zone, userID: peerSession.binding.UserID,
		generation: peerSession.generation, expiresAt: r.now().Add(definition.StatusDuration),
		instanceID: instanceID, targetObjectID: target.objectID,
		targetOwnerObjectID: peerSession.deployedObjectID,
		creatureIndex:       target.creatureIndex, maximumHitPoint: maximumHitPoint,
		isCompanion: target.isCompanion,
	}
	createPacket, err := effectraknet.ModifierCreate(
		effectraknet.ModifierCreateRequest{
			SourceObjectID: sourceObjectID, TargetObjectID: target.objectID,
			ModifierID: definition.RootModifierID, InstanceID: instanceID,
			Duration: definition.StatusDuration, StackCount: 1,
			Timestamp: packet.SourceTime,
		},
	)
	if err != nil {
		releaseErr := r.modifierPool.Release(instanceID)
		err = errors.Join(err, releaseErr)
		return nil, fmt.Errorf("fieldMedicHealthCreate: %w", err)
	}
	if target.isCompanion {
		// The installed modifier's Activate supplies the operation and amount.
		err = peerSession.zone.Companion().ApplyMaximumHitPointPercent(target.objectID, instanceID, healthContribution.Amount)
	} else if peerSession.binding.Mode == game.ModeArena {
		peerSession.arenaHitPointIncreases[target.creatureIndex] += maximumHitPoint
	} else {
		peerSession.maximumHitPoints[target.creatureIndex] += maximumHitPoint
	}
	if err != nil {
		releaseErr := r.modifierPool.Release(instanceID)
		err = errors.Join(err, releaseErr)
		return nil, fmt.Errorf("fieldMedicHealthCapacity: %w", err)
	}
	if peerSession.fieldMedicHeroBuffs == nil {
		peerSession.fieldMedicHeroBuffs = make(map[uint32]*fieldMedicHeroBuffRun)
	}
	peerSession.fieldMedicHeroBuffs[instanceID] = run
	err = inventory.Put(zoneeffect.Modifier{
		InstanceID: instanceID, GUID: definition.RootModifierID,
		SourceObjectID: sourceObjectID, TargetObjectID: target.objectID,
		Rank: 1, Duration: definition.StatusDuration,
		Kind: zoneeffect.ModifierKindBuff, StackCount: 1,
	})
	if err != nil {
		rollbackErr := rollbackFieldMedicHeroBuff(&peerSession, run, r.modifierPool)
		err = errors.Join(err, rollbackErr)
		r.registry.sessions[target.sessionKey] = peerSession
		return nil, fmt.Errorf("fieldMedicHealthInventory: %w", err)
	}
	expiry := fieldMedicHeroBuffExpiry{runtime: r, run: run}
	cancel, scheduleErr := scheduleFieldMedicExpiry(r, run.expiresAt, expiry.execute)
	if scheduleErr == nil && cancel == nil {
		scheduleErr = errors.New("nil cancellation")
	}
	if scheduleErr != nil {
		rollbackErr := rollbackFieldMedicHeroBuff(&peerSession, run, r.modifierPool)
		err = errors.Join(err, rollbackErr)
		r.registry.sessions[target.sessionKey] = peerSession
		return nil, fmt.Errorf("fieldMedicHealthSchedule: %w", errors.Join(scheduleErr, err))
	}
	run.cancel = cancel
	if !target.isCompanion {
		projectedMaximum = peerSession.characterHitPointMaximum(target.creatureIndex)
	}
	hitPoint := rescaledResource(previousHitPoint, baseMaximumHitPoint, projectedMaximum)
	if target.isCompanion {
		hitPoint = min(projectedMaximum, previousHitPoint+max(0, projectedMaximum-baseMaximumHitPoint))
		if isHealthReplacement {
			hitPoint = min(projectedMaximum, max(previousHitPoint, refreshHitPoint))
		}
	} else if isHealthReplacement {
		hitPoint = rescaledResource(refreshHitPoint, refreshMaximum, projectedMaximum)
	}
	resourcePackets, err := applyFieldMedicSupportResources(&peerSession, run, hitPoint)
	if err != nil {
		restoreErr := setFieldMedicSupportHitPoint(&peerSession, run, previousHitPoint)
		rollbackErr := rollbackFieldMedicHeroBuff(&peerSession, run, r.modifierPool)
		if !run.isCompanion {
			restoreErr = errors.Join(restoreErr, peerSession.syncZoneSquadCheckpoint())
		}
		r.registry.sessions[target.sessionKey] = peerSession
		return nil, fmt.Errorf("fieldMedicHealthResource: %w", errors.Join(err, restoreErr, rollbackErr))
	}
	r.registry.sessions[target.sessionKey] = peerSession
	if target.sessionKey != sourceSessionKey && peerSession.zone != nil {
		if target.isCompanion {
			peerSession.zone.PublishCompanionResourceTo(target.userID, target.generation, target.objectID)
		} else {
			peerSession.zone.PublishHeroResourceTo(target.userID, target.generation)
		}
	}
	packets = append(packets, createPacket)
	packets = append(packets, resourcePackets...)
	if peerSession.binding.Mode == game.ModeArena {
		r.registry.queueArenaAbilityResourcesLocked(sourceSession, resourcePackets)
	}
	if isHealthReplacement {
		// Old retirement and the replacement share the same reliable pending
		// stream so an old resource snapshot cannot follow the new capacity.
		peerSession.queueCampaignPackets(packets)
		r.registry.sessions[target.sessionKey] = peerSession
		r.registry.queueAbilityFieldMedicPacketsLocked(peerSession, packets, peerSession.binding.UserID)
		return nil, nil
	}
	return packets, nil
}

func applyFieldMedicSupportResources(peerSession *gameplayPeerSession, run *fieldMedicHeroBuffRun, hitPoint float32) ([][]byte, error) {
	err := setFieldMedicSupportHitPoint(peerSession, run, hitPoint)
	if err != nil {
		return nil, fmt.Errorf("healthCommit: %w", err)
	}
	if !run.isCompanion {
		err = peerSession.syncZoneHero()
		if err != nil {
			return nil, fmt.Errorf("healthSync: %w", err)
		}
		err = peerSession.syncZoneSquadCheckpoint()
		if err != nil {
			return nil, fmt.Errorf("healthCheckpoint: %w", err)
		}
	}
	packets, err := fieldMedicTargetResourcePackets(*peerSession, run)
	if err != nil {
		return nil, fmt.Errorf("healthPackets: %w", err)
	}
	return packets, nil
}

func setFieldMedicSupportHitPoint(peerSession *gameplayPeerSession, run *fieldMedicHeroBuffRun, hitPoint float32) error {
	if run.isCompanion {
		_, _, err := peerSession.zone.Companion().SetHitPoint(run.targetObjectID, hitPoint)
		if err != nil {
			return fmt.Errorf("companionHealth: %w", err)
		}
		return nil
	}
	isGameOver, err := peerSession.squad.SetHitPoints(run.creatureIndex, hitPoint)
	if err != nil {
		return fmt.Errorf("squadHealth: %w", err)
	}
	if isGameOver {
		return errors.New("field medic health unexpectedly ended the game")
	}
	return nil
}

func (e fieldMedicActiveSchedule) transferBuffsLocked(
	peerSession *gameplayPeerSession, center game.Vec3,
	buffs []zoneeffect.Modifier,
) ([][]byte, []uint32, error) {
	if peerSession == nil || peerSession.zone == nil || len(buffs) == 0 {
		return nil, nil, nil
	}
	packets := make([][]byte, 0)
	targetObjectIDs := make([]uint32, 0)
	for sessionKey, candidate := range e.runtime.registry.sessions {
		if !fieldMedicLivingHeroInRange(candidate, *peerSession, center, e.definition.Radius) {
			continue
		}
		isEffectAdded := false
		for _, modifier := range buffs {
			packet, isTransferred, err := e.transferBuffToHeroLocked(
				sessionKey, &candidate, modifier,
			)
			if err != nil {
				return nil, nil, fmt.Errorf(
					"fieldMedicHeroBuff[%s/%#x]: %w",
					sessionKey, modifier.GUID, err,
				)
			}
			if isTransferred {
				packets = append(packets, packet)
				isEffectAdded = true
				e.runtime.registry.sessions[sessionKey] = candidate
			}
		}
		if !isEffectAdded {
			continue
		}
		e.runtime.registry.sessions[sessionKey] = candidate
		targetObjectIDs = append(targetObjectIDs, candidate.deployedObjectID)
	}
	companionPackets, companionTargets, err := e.transferBuffsToCompanionsLocked(
		peerSession, center, buffs,
	)
	if err != nil {
		return nil, nil, fmt.Errorf("fieldMedicCompanionBuff: %w", err)
	}
	packets = append(packets, companionPackets...)
	targetObjectIDs = append(targetObjectIDs, companionTargets...)
	return packets, targetObjectIDs, nil
}

func fieldMedicLivingHeroInRange(
	peerSession, sourceSession gameplayPeerSession, center game.Vec3, radius float32,
) bool {
	return isActivePartyRecipient(peerSession, sourceSession) && peerSession.deployedObjectID != 0 &&
		peerSession.deployedCreatureIndex < uint32(len(peerSession.binding.Creatures)) &&
		peerSession.deployedHitPoint() > 0 &&
		zonegeometry.Distance(center, game.Vec3(peerSession.playerPosition)) < radius+peerSession.deployedSpatialRadius()
}

func (e fieldMedicActiveSchedule) transferBuffToHeroLocked(
	targetSessionKey string, peerSession *gameplayPeerSession,
	modifier zoneeffect.Modifier,
) ([]byte, bool, error) {
	sourceSession, isSourceFound := e.runtime.registry.sessions[e.sessionKey]
	if peerSession == nil || !isSourceFound ||
		!isActivePartyRecipient(*peerSession, sourceSession) ||
		peerSession.deployedHitPoint() <= 0 ||
		peerSession.deployedCreatureIndex >= uint32(len(peerSession.binding.Creatures)) ||
		(modifier.DamageBuff <= 0 && modifier.EnergyDamageBuff <= 0 &&
			modifier.AttackSpeed <= 0 && modifier.CooldownReduction <= 0 &&
			modifier.MovementSpeedBuff <= 0) {
		return nil, false, nil
	}
	instanceID, err := e.runtime.modifierPool.Allocate()
	if err != nil {
		return nil, false, fmt.Errorf("fieldMedicHeroBuffAllocate: %w", err)
	}
	run := &fieldMedicHeroBuffRun{
		zone: peerSession.zone, userID: peerSession.binding.UserID,
		generation: peerSession.generation, expiresAt: e.runtime.now().Add(modifier.Duration),
		instanceID: instanceID, targetObjectID: peerSession.deployedObjectID,
		creatureIndex:     peerSession.deployedCreatureIndex,
		damageBuff:        modifier.DamageBuff,
		energyDamageBuff:  modifier.EnergyDamageBuff,
		attackSpeed:       modifier.AttackSpeed,
		cooldownReduction: modifier.CooldownReduction,
		movementSpeedBuff: modifier.MovementSpeedBuff,
	}
	packet, err := effectraknet.ModifierCreate(effectraknet.ModifierCreateRequest{
		SourceObjectID: e.sourceObjectID, TargetObjectID: run.targetObjectID,
		ModifierID: modifier.GUID, InstanceID: instanceID,
		Duration: modifier.Duration, StackCount: modifier.StackCount,
		Timestamp: e.packet.SourceTime +
			uint64(e.definition.HitDelay/time.Millisecond),
	})
	if err != nil {
		releaseErr := e.runtime.modifierPool.Release(instanceID)
		err = errors.Join(err, releaseErr)
		return nil, false, fmt.Errorf("fieldMedicHeroBuffCreate: %w", err)
	}
	if peerSession.fieldMedicHeroBuffs == nil {
		peerSession.fieldMedicHeroBuffs = make(map[uint32]*fieldMedicHeroBuffRun)
	}
	profile := &peerSession.binding.Creatures[run.creatureIndex].DamageProfile
	profile.DamageBuff += run.damageBuff
	profile.EnergyDamageBuff += run.energyDamageBuff
	timing := &peerSession.binding.Creatures[run.creatureIndex].TimingProfile
	timing.AttackSpeed += run.attackSpeed
	timing.CooldownReduction += run.cooldownReduction
	peerSession.binding.Creatures[run.creatureIndex].PassiveMovementIncrease +=
		run.movementSpeedBuff
	peerSession.fieldMedicHeroBuffs[instanceID] = run
	record := modifier
	record.InstanceID = instanceID
	record.SourceObjectID = e.sourceObjectID
	record.TargetObjectID = run.targetObjectID
	record.Kind = zoneeffect.ModifierKindBuff
	err = peerSession.zone.Effect().Put(record)
	if err != nil {
		rollbackErr := rollbackFieldMedicHeroBuff(peerSession, run, e.runtime.modifierPool)
		err = errors.Join(err, rollbackErr)
		return nil, false, fmt.Errorf("fieldMedicHeroBuffInventory: %w", err)
	}
	expiry := fieldMedicHeroBuffExpiry{runtime: e.runtime, run: run}
	cancel, scheduleErr := scheduleFieldMedicExpiry(e.runtime, run.expiresAt, expiry.execute)
	if scheduleErr == nil && cancel == nil {
		scheduleErr = errors.New("nil cancellation")
	}
	if scheduleErr != nil {
		rollbackErr := rollbackFieldMedicHeroBuff(peerSession, run, e.runtime.modifierPool)
		err = errors.Join(err, rollbackErr)
		return nil, false, fmt.Errorf("fieldMedicHeroBuffSchedule: %w", errors.Join(scheduleErr, err))
	}
	run.cancel = cancel
	return packet, true, nil
}
