package gameplay

import (
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/sporenet"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const supportHealerName = "SupportHealerSupport"

func (e targetedAOESchedule) syncBriarSnaresLocked(world *zone.Zone, results []zoneability.AreaResult) {
	registry := e.runtime.registry
	now := e.runtime.now()
	for _, result := range results {
		objectID := result.Damage.ObjectID
		if !world.NPCs().IsBriarSnared(objectID, now) {
			continue
		}
		isAttached := false
		for _, effects := range registry.channelEffects {
			if effects.isBriarSnare && effects.world == world && effects.slots[0].objectID == objectID {
				isAttached = true
				break
			}
		}
		if isAttached {
			continue
		}
		// Build 103 chunk 873 assigns this foot effect to DrainSnareModifier.
		effects, err := registry.publishNPCAttachmentLocked(world, e.runtime.effectPool, objectID, "status_snared.ServerEventDef")
		if err != nil {
			e.runtime.logger.Printf("Strangling Briars snare effect target=%d: %v", objectID, err)
			continue
		}
		effects.isBriarSnare = true
	}
}

func (e *channelEffects) isBriarSnareObsolete() bool {
	return e.isBriarSnare && (e.world.Context().Err() != nil ||
		!e.world.NPCs().IsBriarSnared(e.slots[0].objectID, time.Now()))
}

func (e targetedAOESchedule) queueSupportHealerPacketsLocked(npc *zonenpc.Session, packets [][]byte) {
	for key, member := range e.runtime.registry.sessions {
		if member.zone == nil || member.zone.NPCs() != npc {
			continue
		}
		member.queueCampaignPackets(packets)
		e.runtime.registry.sessions[key] = member
	}
}

func (e targetedAOESchedule) commitSupportHealerPulseLocked(caster gameplayPeerSession, plan zoneability.AreaPlan, timestamp uint64) ([]zoneability.AreaResult, [][]byte, error) {
	results := make([]zoneability.AreaResult, 0, len(plan.Target))
	packets := make([][]byte, 0)
	npc := caster.zone.NPCs()
	now := e.runtime.now()
	slowDuration, err := projectRecipientModifierDuration(time.Second, 1<<5, game.GameplayCreature{},
		e.creature.PartAttribute[equipmentDebuffDurationIncrease])
	if err != nil {
		return nil, nil, fmt.Errorf("briarSlowDuration: %w", err)
	}
	for _, target := range plan.Target {
		single := plan
		single.Target = []zonenpc.Snapshot{target}
		committed, err := zoneability.CommitArea(caster.zone.Population().Random(), caster.zone.NPCs(), single, e.creature, caster.binding.Difficulty, e.runtime.program.Critical)
		if err != nil {
			return results, packets, fmt.Errorf("briarPulseDamage: %w", err)
		}
		results = append(results, committed...)
		for _, result := range committed {
			if result.Damage.IsDefeated || result.Damage.IsDamageImmune {
				continue
			}
			if target.BlocksControlModifier("slow", now) {
				continue
			}
			movementScale := supportHealerSnareScale(e.rank)
			err = npc.ApplySlow(result.Damage.ObjectID, now.Add(zonenpc.CrowdControlDuration(target.Plan, slowDuration)), movementScale, 1)
			if err != nil {
				return results, packets, fmt.Errorf("briarSnare: %w", err)
			}
			profile, isProfileKnown := zonenpc.ActionProfileForPlan(target.Plan)
			if isProfileKnown && profile.Family == zonenpc.ActionCharge {
				continue
			}
			slowPacket, slowErr := marshalNPCSlowMovement(npc, target.Plan, npc.SlowMovementScale(result.Damage.ObjectID, now), target.IsFearSpeedActive(now))
			if slowErr != nil {
				return results, packets, fmt.Errorf("briarSnarePublish: %w", slowErr)
			}
			if slowPacket != nil {
				packets = append(packets, slowPacket)
			}
		}
		rootPackets, rootErr := e.applySupportHealerRootsLocked(caster, committed, timestamp)
		packets = append(packets, rootPackets...)
		if rootErr != nil {
			e.runtime.logger.Printf("Strangling Briars root callback: %v", rootErr)
		}
	}
	return results, packets, nil
}

func marshalNPCSlowMovement(npc *zonenpc.Session, plan zonenpc.SpawnPlan, scale float32, isFearSpeedActive bool) ([]byte, error) {
	if isFearSpeedActive {
		plan.MovementSpeedBuff += authoredFearSpeedBonus
	}
	movementBuff := (1+zonenpc.EffectiveMovementSpeedBuff(plan))*scale - 1
	packet, err := raknet.MarshalApplication(raknet.AttributeDataUpdateMessage{
		ObjectID: plan.ObjectID, Value: map[uint8]float32{48: movementBuff},
	})
	if err != nil {
		return nil, fmt.Errorf("slowMovementPacket: %w", err)
	}
	if !npc.CommitSlowMovementPublication(plan.ObjectID, scale, isFearSpeedActive) {
		return nil, nil
	}
	return packet, nil
}

func projectSupportHealerRank(definition sim.AbilityDefinition, rank int32) sim.AbilityDefinition {
	if definition.Name != supportHealerName {
		return definition
	}
	definition.MinimumHealingPerTick = 0
	definition.MaximumHealingPerTick = 0
	if rank == 5 || rank == 6 {
		definition.MinimumHealingPerTick = 1
		definition.MaximumHealingPerTick = 1
		definition.EffectNouns = []string{"SphereOfTransfusion_Flowers.Noun"}
	}
	if rank == 7 || rank == 8 {
		definition.EffectNouns = []string{"SphereOfTransfusion_Roots.Noun"}
	}
	return definition
}

func supportHealerRootChance(rank int32) float64 {
	// Build 103 SupportHealerSupport uses GetRankedValueHelper, which clamps
	// the cast rank to the bounds of the authored table.
	chances := [...]float32{0, 0, 0, 0, 0, 0, 0.2, 0.1}
	rank = min(max(rank, 1), int32(len(chances)))
	return float64(chances[rank-1])
}

func supportHealerSnareScale(rank int32) float32 {
	adjustments := [...]float32{0.75, 0.60, 0.75, 0.60, 0.75, 0.60, 0.75, 0.60}
	rank = min(max(rank, 1), int32(len(adjustments)))
	return 1 - adjustments[rank-1]
}

type supportHealerRootRun struct {
	runtime    campaignAbilityCommandRuntime
	npc        *zonenpc.Session
	targetID   uint32
	instanceID uint32
	sourceID   uint32
	expiresAt  time.Time
	rank       int32
	cancel     func()
}

func (e *gameplaySessionRegistry) supportHealerRootReplay(member gameplayPeerSession, at time.Time, timestamp uint64) ([][]byte, error) {
	e.mutex.RLock()
	defer e.mutex.RUnlock()
	if member.zone == nil {
		return nil, nil
	}
	npc := member.zone.NPCs()
	objectIDs := make([]uint32, 0, len(e.supportHealerRoots[npc]))
	for objectID := range e.supportHealerRoots[npc] {
		objectIDs = append(objectIDs, objectID)
	}
	sort.Slice(objectIDs, func(i, j int) bool { return objectIDs[i] < objectIDs[j] })
	packets := make([][]byte, 0, len(objectIDs))
	for _, objectID := range objectIDs {
		run := e.supportHealerRoots[npc][objectID]
		if !npc.IsSupportHealerRootCurrent(objectID, run.instanceID, at) {
			continue
		}
		packet, err := raknet.MarshalApplication(raknet.ModifierCreatedMessage{TargetID: objectID, NPCAffixAssetID: 0,
			ModifierGUID: util.HashID("SupportHealer_RootModifier"), InstanceID: run.instanceID,
			DurationMilliseconds: uint32(run.expiresAt.Sub(at) / time.Millisecond), StartMilliseconds: timestamp, StackCount: 1})
		if err != nil {
			return nil, fmt.Errorf("briarRootReplay: %w", err)
		}
		packets = append(packets, packet)
	}
	return packets, nil
}

func (e *supportHealerRootRun) execute() {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	if e.runtime.registry.supportHealerRoots[e.npc][e.targetID] != e {
		return
	}
	packets, err := e.runtime.registry.retireSupportHealerRootLocked(e.npc, e.targetID)
	if err != nil {
		e.runtime.logger.Printf("Strangling Briars root expiry target=%d: %v", e.targetID, err)
	}
	for key, member := range e.runtime.registry.sessions {
		if member.zone == nil || member.zone.NPCs() != e.npc {
			continue
		}
		member.queueCampaignPackets(packets)
		e.runtime.registry.sessions[key] = member
	}
}

func (e *gameplaySessionRegistry) retireSupportHealerRootLocked(npc *zonenpc.Session, targetID uint32) ([][]byte, error) {
	run := e.supportHealerRoots[npc][targetID]
	if run == nil {
		return nil, nil
	}
	packet, err := raknet.MarshalApplication(raknet.ModifierDeletedMessage{TargetID: targetID, InstanceID: run.instanceID})
	if err != nil {
		return nil, fmt.Errorf("briarRootDelete: %w", err)
	}
	return e.retireSupportHealerRootPreparedLocked(run, packet)
}

func (e *gameplaySessionRegistry) retireSupportHealerRootPreparedLocked(run *supportHealerRootRun, packet []byte) ([][]byte, error) {
	npc, targetID := run.npc, run.targetID
	delete(e.supportHealerRoots[npc], targetID)
	if len(e.supportHealerRoots[npc]) == 0 {
		delete(e.supportHealerRoots, npc)
	}
	if run.cancel != nil {
		run.cancel()
		run.cancel = nil
	}
	npc.ClearSupportHealerRoot(targetID, run.instanceID)
	err := run.runtime.modifierPool.Release(run.instanceID)
	if err != nil {
		return [][]byte{packet}, fmt.Errorf("briarRootRelease: %w", err)
	}
	return [][]byte{packet}, nil
}

// Called for every still-hostile recipient, even when TakeDamage returned
// false. Template956 places OnDamage after its success-gated modifier loop.
func (e targetedAOESchedule) applySupportHealerRootsLocked(peerSession gameplayPeerSession, results []zoneability.AreaResult, timestamp uint64) ([][]byte, error) {
	if e.definition.Name != supportHealerName {
		return nil, nil
	}
	rootDuration, err := projectRecipientModifierDuration(2*time.Second, 1<<5, game.GameplayCreature{},
		e.creature.PartAttribute[equipmentDebuffDurationIncrease])
	if err != nil {
		return nil, fmt.Errorf("briarDuration: %w", err)
	}
	packets := make([][]byte, 0)
	npc := peerSession.zone.NPCs()
	for _, result := range results {
		targetID := result.Damage.ObjectID
		target, isFound := npc.NPC(targetID)
		if !isFound || target.IsDefeated || target.HitPoint <= 0 || target.Faction != zonenpc.FactionNonPlayerAligned {
			continue
		}
		roll, err := sim.ScriptRandom(peerSession.zone.Population().Random())
		if err != nil {
			return packets, fmt.Errorf("briarRootRoll: %w", err)
		}
		if roll >= supportHealerRootChance(e.rank) {
			continue
		}
		if e.runtime.npc.timer == nil {
			return packets, errors.New("support root timer unavailable")
		}
		at := e.runtime.now()
		control, isControlAdmitted := npc.PlanPlayerControl(targetID, zonenpc.RootControlCategory,
			at, zonenpc.CrowdControlDuration(target.Plan, rootDuration))
		if !isControlAdmitted {
			continue
		}
		instanceID, err := e.runtime.modifierPool.Allocate()
		if err != nil {
			return packets, fmt.Errorf("briarRootAllocate: %w", err)
		}
		duration := control.Duration
		create, err := raknet.MarshalApplication(raknet.ModifierCreatedMessage{TargetID: targetID, NPCAffixAssetID: 0,
			ModifierGUID: util.HashID("SupportHealer_RootModifier"), InstanceID: instanceID,
			DurationMilliseconds: uint32(duration / time.Millisecond), StartMilliseconds: timestamp, StackCount: 1})
		if err != nil {
			releaseErr := e.runtime.modifierPool.Release(instanceID)
			return packets, fmt.Errorf("briarRootCreate: %w", errors.Join(err, releaseErr))
		}
		run := &supportHealerRootRun{runtime: e.runtime, npc: npc, targetID: targetID, instanceID: instanceID,
			sourceID: e.sourceObjectID, expiresAt: at.Add(duration), rank: e.rank}
		cancel, err := e.runtime.npc.timer.Schedule(duration, run.execute)
		if err != nil || cancel == nil {
			if cancel != nil {
				cancel()
			}
			if err == nil {
				err = errors.New("root cancellation unavailable")
			}
			releaseErr := e.runtime.modifierPool.Release(instanceID)
			return packets, fmt.Errorf("briarRootSchedule: %w", errors.Join(err, releaseErr))
		}
		run.cancel = cancel
		previous := e.runtime.registry.supportHealerRoots[npc][targetID]
		var previousDelete []byte
		if previous != nil {
			previousDelete, err = raknet.MarshalApplication(raknet.ModifierDeletedMessage{TargetID: targetID, InstanceID: previous.instanceID})
			if err != nil {
				cancel()
				releaseErr := e.runtime.modifierPool.Release(instanceID)
				return packets, fmt.Errorf("briarPreviousDelete: %w", errors.Join(err, releaseErr))
			}
		}
		isApplied, err := npc.ApplySupportHealerRoot(targetID, instanceID, run.expiresAt)
		if err != nil || !isApplied {
			cancel()
			releaseErr := e.runtime.modifierPool.Release(instanceID)
			if err != nil || releaseErr != nil {
				return packets, fmt.Errorf("briarRootApply: %w", errors.Join(err, releaseErr))
			}
			actor, isFound := npc.LiveNPC(targetID)
			if isFound && actor.BlocksControlModifier("root", at) {
				e.runtime.registry.queueControlImmunityLocked(&peerSession, e.sourceObjectID, targetID)
			}
			continue
		}
		if previous != nil {
			retired, retireErr := e.runtime.registry.retireSupportHealerRootPreparedLocked(previous, previousDelete)
			packets = append(packets, retired...)
			if retireErr != nil {
				e.runtime.logger.Printf("Strangling Briars replaced root target=%d: %v", targetID, retireErr)
			}
		}
		if e.runtime.registry.supportHealerRoots == nil {
			e.runtime.registry.supportHealerRoots = make(map[*zonenpc.Session]map[uint32]*supportHealerRootRun)
		}
		if e.runtime.registry.supportHealerRoots[npc] == nil {
			e.runtime.registry.supportHealerRoots[npc] = make(map[uint32]*supportHealerRootRun)
		}
		e.runtime.registry.supportHealerRoots[npc][targetID] = run
		npc.RecordPlayerControl(control)
		packets = append(packets, create)
	}
	return packets, nil
}

func supportHealerHealingPackets(sourceID, targetID uint32, before, hitPoint, healing float32, isCritical bool) ([][]byte, error) {
	packets := make([][]byte, 0, 2)
	flags := uint16(2)
	if isCritical {
		flags |= 8
	}
	for _, message := range []raknet.ApplicationMessage{
		raknet.DamageCombatEventMessage{Flags: flags, TargetID: targetID, SourceID: sourceID, DeltaHealth: -healing, IntegerHPChange: int32(before) - int32(hitPoint)},
		raknet.CombatantDataDeltaMessage{ObjectID: targetID, HitPoints: hitPoint, IsHitPointChanged: true},
	} {
		packet, err := raknet.MarshalApplication(message)
		if err != nil {
			return nil, fmt.Errorf("briarHealMarshal: %w", err)
		}
		packets = append(packets, packet)
	}
	return packets, nil
}

func (e targetedAOESchedule) criticalSupportHealingLocked(caster gameplayPeerSession, pulse sim.AreaPulseIntent) (sim.CriticalDamageResult, error) {
	var random *sim.SimulatorRandom
	if caster.zone != nil && caster.zone.Population() != nil {
		random = caster.zone.Population().Random()
	} else {
		var err error
		random, err = e.runtime.registry.abilityRandomLocked(caster)
		if err != nil {
			return sim.CriticalDamageResult{}, fmt.Errorf("briarRandom: %w", err)
		}
	}
	roll := heroHealingRoll{random: random, creature: e.creature, definition: e.definition,
		tuning: e.runtime.program.Critical, difficulty: e.binding.Difficulty,
		minimum: pulse.HealingMinimum, maximum: pulse.HealingMaximum}
	result, err := roll.resolve()
	if err != nil {
		return sim.CriticalDamageResult{}, fmt.Errorf("briarHealResolve: %w", err)
	}
	return result, nil
}

func (e targetedAOESchedule) healSupportHealerPartyLocked(caster *gameplayPeerSession, pulse sim.AreaPulseIntent) ([][]byte, error) {
	if e.definition.Name != supportHealerName {
		return nil, nil
	}
	packets := make([][]byte, 0)
	for key, member := range e.runtime.registry.sessions {
		if key == e.sessionKey {
			member = *caster
		}
		if !isActivePartyRecipient(member, *caster) || member.deployedHitPoint() <= 0 ||
			game.Vec3(member.playerPosition).Sub(game.Vec3(pulse.Position)).Length() >= pulse.Radius+member.deployedSpatialRadius() {
			continue
		}
		critical, criticalErr := e.criticalSupportHealingLocked(*caster, pulse)
		if criticalErr != nil {
			return packets, fmt.Errorf("briarHeroCritical: %w", criticalErr)
		}
		reduced, reduceErr := game.ApplyTargetHealingReduction(critical.Damage, member.healingTargetProfile(member.deployedCreatureIndex))
		if reduceErr != nil {
			return packets, fmt.Errorf("briarHealReduction: %w", reduceErr)
		}
		if reduced <= 0 {
			continue
		}
		before := member.deployedHitPoint()
		hitPoint := min(member.characterHitPointMaximum(member.deployedCreatureIndex), before+reduced)
		healedPackets, marshalErr := supportHealerHealingPackets(e.sourceObjectID, member.deployedObjectID, before, hitPoint, reduced, critical.IsCritical)
		if marshalErr != nil {
			return packets, fmt.Errorf("briarHeroPackets: %w", marshalErr)
		}
		resource, resourceErr := member.marshalCampaignCharacterResourceValues(member.deployedCreatureIndex, hitPoint, member.deployedManaPoint())
		if resourceErr != nil {
			return packets, fmt.Errorf("briarHeroResource: %w", resourceErr)
		}
		overflowPackets, commitErr := member.commitHeroHealing(member.deployedCreatureIndex, before, hitPoint, reduced)
		if commitErr != nil {
			return packets, fmt.Errorf("briarHeroCommit: %w", commitErr)
		}
		member.queueStatDelta(sporenet.PlayerStatDelta{PVEHealingReceived: float64(hitPoint - before)})
		if key == e.sessionKey {
			*caster = member
		} else {
			member.queueCampaignPackets(overflowPackets)
			e.runtime.registry.sessions[key] = member
			member.zone.PublishHeroResourceTo(member.binding.UserID, member.generation)
		}
		packets = append(packets, healedPackets...)
		packets = append(packets, resource)
		packets = append(packets, overflowPackets...)
		caster.queueStatDelta(sporenet.PlayerStatDelta{PVEHealing: float64(hitPoint - before)})
	}
	for _, actor := range caster.zone.Companion().Snapshots() {
		if !e.runtime.registry.isActivePartyCompanionLocked(actor, *caster) || !actor.IsTargetable || actor.HitPoint <= 0 ||
			game.Vec3(pulse.Position).Sub(actor.PositionAt(e.runtime.now())).Length() >= pulse.Radius+caster.zone.NPCTargetSpatialRadius(
				zone.NPCTarget{ObjectID: actor.ObjectID, FootprintRadius: actor.FootprintRadius}) {
			continue
		}
		critical, criticalErr := e.criticalSupportHealingLocked(*caster, pulse)
		if criticalErr != nil {
			return packets, fmt.Errorf("briarPetCritical: %w", criticalErr)
		}
		hitPoint := min(actor.MaximumHitPoint, actor.HitPoint+critical.Damage)
		if hitPoint <= actor.HitPoint {
			continue
		}
		healedPackets, marshalErr := supportHealerHealingPackets(e.sourceObjectID, actor.ObjectID, actor.HitPoint, hitPoint, critical.Damage, critical.IsCritical)
		if marshalErr != nil {
			return packets, fmt.Errorf("briarPetPackets: %w", marshalErr)
		}
		isRestored, restoreErr := caster.zone.Companion().RestoreHitPoint(actor, hitPoint)
		if restoreErr != nil {
			return packets, fmt.Errorf("briarPetCommit: %w", restoreErr)
		}
		if !isRestored {
			continue
		}
		caster.queueStatDelta(sporenet.PlayerStatDelta{PVEHealing: float64(hitPoint - actor.HitPoint)})
		caster.zone.PublishCompanionResourceTo(actor.UserID, actor.PeerGeneration, actor.ObjectID)
		packets = append(packets, healedPackets...)
	}
	for _, actor := range caster.zone.NPCs().LiveSnapshots() {
		if actor.Faction != zonenpc.FactionPlayerAligned || actor.Plan.IsFixture || !actor.IsPublished || actor.HitPoint <= 0 ||
			game.Vec3(pulse.Position).Sub(actor.Plan.Position).Length() >= pulse.Radius+actor.Plan.SpatialRadius() {
			continue
		}
		critical, criticalErr := e.criticalSupportHealingLocked(*caster, pulse)
		if criticalErr != nil {
			return packets, fmt.Errorf("briarNPCCritical: %w", criticalErr)
		}
		if critical.Damage <= 0 {
			continue
		}
		expected, reduced, hitPoint, previewErr := caster.zone.NPCs().PreviewHealing(actor.Plan.ObjectID, critical.Damage, e.runtime.now())
		if previewErr != nil {
			return packets, fmt.Errorf("briarNPCPreview: %w", previewErr)
		}
		if hitPoint <= expected.HitPoint {
			continue
		}
		healedPackets, marshalErr := supportHealerHealingPackets(e.sourceObjectID, actor.Plan.ObjectID, expected.HitPoint, hitPoint, reduced, critical.IsCritical)
		if marshalErr != nil {
			return packets, fmt.Errorf("briarNPCPackets: %w", marshalErr)
		}
		isRestored, restoreErr := caster.zone.NPCs().RestoreHealing(expected, hitPoint)
		if restoreErr != nil {
			return packets, fmt.Errorf("briarNPCCommit: %w", restoreErr)
		}
		if !isRestored {
			continue
		}
		caster.queueStatDelta(sporenet.PlayerStatDelta{PVEHealing: float64(hitPoint - expected.HitPoint)})
		packets = append(packets, healedPackets...)
	}
	return packets, nil
}
