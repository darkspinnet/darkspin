package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	zone "github.com/darkspinnet/darkspin/server/zone"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

const (
	operativePlayerTrappedEvent = uint32(0x6f8812d2)
	operativePlayerFreedEvent   = uint32(0x414b80b8)
)

func operativeCageAnimation(modifierName string) string {
	switch modifierName {
	case "LightningCage", "NomadSpecialFour_CageModifier":
		return "status_trapped_el"
	case "NomadCyberOne_CageModifier":
		return "status_trapped_tc"
	case "NocturnaSpecialHaunt_LockdownModifier":
		return "status_trapped_su"
	case "NomadSpacetimeAgent_CageModifier":
		return "status_trapped_sp"
	default:
		return "react_pulled"
	}
}

func (e gameplayPeerSession) isOperativeCaged(at time.Time) bool {
	run := e.operativeCage
	if run == nil || !run.isActive() || e.zone == nil ||
		(run.operativeCage != nil && run.operativeCage.isComplete) ||
		run.record.TargetObjectID != e.deployedObjectID || e.deployedHitPoint() <= 0 ||
		e.zone.Horde().IsActive() {
		return false
	}
	sourceID := run.record.SourceObjectID
	if run.frogCage != nil {
		return e.isNomadFrogCageActive(at)
	}
	enemy, isFound := e.zone.NPCs().NPC(sourceID)
	return isFound && !enemy.IsDefeated && enemy.HitPoint > 0 &&
		enemy.IsActionStarted &&
		(run.operativeCage == nil || enemy.ActionGeneration == run.operativeCage.plan.ActionGeneration) &&
		enemy.TargetObjectID == e.deployedObjectID &&
		e.zone.NPCs().StunRemaining(sourceID, at) == 0 &&
		e.zone.NPCs().SleepRemaining(sourceID, at) == 0 &&
		e.zone.NPCs().FearRemaining(sourceID, at) == 0 &&
		e.zone.NPCs().SilenceRemaining(sourceID, at) == 0
}

func (e gameplayPeerSession) releaseOperativeCage(pool *modifierPool) error {
	run := e.operativeCage
	if run == nil {
		return nil
	}
	isCreated, err := run.release(pool)
	if err != nil {
		return fmt.Errorf("cageRelease: %w", err)
	}
	if isCreated && run.cancel != nil {
		run.cancel()
	}
	if e.zone != nil {
		e.zone.Effect().Remove(run.instanceID)
	}
	return nil
}

// The registry lock protects the rescue check and the target's cage ownership.
// Never trap the last free, living player, including after an ally disconnects.
func (e *gameplaySessionRegistry) hasOperativeRescuerLocked(target gameplayPeerSession) bool {
	for _, ally := range e.sessions {
		if ally.zone != target.zone || ally.binding.UserID == target.binding.UserID ||
			!ally.stage.IsDungeon() || ally.isRejoinPending || ally.deployedHitPoint() <= 0 ||
			ally.isOperativeCaged(e.now()) {
			continue
		}
		if ally.binding.IsServerBot && (!isPlayerAISession(ally) || !ally.playerAI.isEnabled || ally.isZoneTerminal()) {
			continue
		}
		return true
	}
	return false
}

func (e campaignNPCActionRuntime) canApplyOperativeCage(
	sessionKey string, generation uint64, plan zonenpc.AttackPlan,
) bool {
	e.registry.mutex.RLock()
	defer e.registry.mutex.RUnlock()
	source, isFound := e.registry.sessions[sessionKey]
	return isFound && source.generation == generation && e.canCageTargetLocked(source, plan.SourceObjectID, plan.TargetObjectID)
}

func (e campaignNPCActionRuntime) canCageTargetLocked(source gameplayPeerSession, sourceID, targetID uint32) bool {
	if source.zone == nil || source.zone.NPCs().SilenceRemaining(sourceID, e.now()) > 0 || source.zone.Horde().IsActive() {
		return false
	}
	for _, target := range e.registry.sessions {
		if target.zone == source.zone && target.deployedObjectID == targetID &&
			!target.isRejoinPending && target.deployedHitPoint() > 0 && target.operativeCage == nil {
			return e.registry.hasOperativeRescuerLocked(target)
		}
	}
	return false
}

func (e campaignNPCActionRuntime) bindOperativeCage(
	source gameplayPeerSession, run *campaignNPCModifierRun,
) ([][]byte, bool, error) {
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	if run.record.GUID == util.HashID("NomadSpecialFour_CageModifier") {
		return e.bindNomadFrogCage(source, run)
	}
	state := source.operativeChannels[run.record.SourceObjectID]
	if state == nil || state.isComplete || state.run != nil {
		return nil, false, nil
	}
	enemy, isEnemyFound := source.zone.NPCs().NPC(run.record.SourceObjectID)
	if !isEnemyFound || enemy.ActionGeneration != state.plan.ActionGeneration ||
		enemy.TargetObjectID != state.plan.TargetObjectID {
		return nil, false, nil
	}
	for sessionKey, target := range e.registry.sessions {
		if target.zone != source.zone || target.deployedObjectID != run.record.TargetObjectID ||
			target.operativeCage != nil || target.isRejoinPending || target.deployedHitPoint() <= 0 ||
			!e.registry.hasOperativeRescuerLocked(target) {
			continue
		}
		packets, err := stopEnemyControlledHeroMovement(&target, e.now())
		if err != nil {
			return nil, false, fmt.Errorf("cageStop: %w", err)
		}
		target.basicSequenceSession().ReleaseHeld()
		target.campaignPlayerPursuitSession().Cancel()
		target.followTargetUserID = 0
		state.connectedPlayerCount = e.registry.operativePlayerCountLocked(source.zone)
		run.operativeCage = state
		state.run = run
		target.operativeCage = run
		e.registry.sessions[sessionKey] = target
		return packets, true, nil
	}
	return nil, false, nil
}

func (e *gameplaySessionRegistry) isOperativeChannelLocked(
	source gameplayPeerSession, sourceObjectID uint32, targetObjectID uint32,
) bool {
	state := source.operativeChannels[sourceObjectID]
	if source.zone.Horde().IsActive() || state == nil || state.connectedPlayerCount != e.operativePlayerCountLocked(source.zone) {
		return false
	}
	for _, target := range e.sessions {
		if target.zone == source.zone && target.deployedObjectID == targetObjectID &&
			target.operativeCage != nil &&
			target.operativeCage.record.SourceObjectID == sourceObjectID &&
			target.isOperativeCaged(e.now()) && e.hasOperativeRescuerLocked(target) {
			return true
		}
	}
	return false
}

func (e gameplayPendingRuntime) pollOperativeCages(packet raknet.Packet) error {
	e.registry.mutex.Lock()
	target, isFound := e.registry.sessions[packet.Address.String()]
	run := target.operativeCage
	if !isFound || run == nil ||
		target.isCageContinuationValid(e.registry, e.now()) {
		e.registry.mutex.Unlock()
		return nil
	}
	packets, err := e.registry.retireOperativeCageLocked(run, e.modifierPool)
	if err != nil {
		e.registry.mutex.Unlock()
		return fmt.Errorf("cagePollRetire: %w", err)
	}
	target = e.registry.sessions[packet.Address.String()]
	target.queuePackets(packets)
	e.registry.sessions[packet.Address.String()] = target
	identity := gameplayProducerIdentityFromSession(packet.Address.String(), target, true)
	e.registry.mutex.Unlock()
	e.registry.queuePeerPresentation(identity, packets)
	return nil
}

// Called once at the modifier's target boundary, never once per observer.
// Clear every shared reference before another poll can publish a second delete.
func (e *gameplaySessionRegistry) retireOperativeCageLocked(
	run *campaignNPCModifierRun, pool *modifierPool,
) ([][]byte, error) {
	if run == nil {
		return nil, nil
	}
	isTracked := false
	for _, member := range e.sessions {
		if member.operativeCage == run || member.campaignNPCModifiers[run.instanceID] == run {
			isTracked = true
			break
		}
	}
	if !isTracked {
		return nil, nil
	}
	deletedPacket, err := effectraknet.ModifierDelete(run.record.TargetObjectID, run.instanceID)
	if err != nil {
		return nil, fmt.Errorf("cageRetireDelete: %w", err)
	}
	packets := [][]byte{deletedPacket}
	if run.operativeCage != nil || run.frogCage != nil {
		timestamp := run.cageStartTimestamp + uint64(max(0, e.now().Sub(run.cageStartedAt))/time.Millisecond)
		resetPacket, resetErr := npcraknet.ResetAnimation(run.record.TargetObjectID, timestamp)
		if resetErr != nil {
			return nil, fmt.Errorf("cageRetireReset: %w", resetErr)
		}
		freedPacket, marshalErr := raknet.MarshalApplication(raknet.ClientEventMessage{
			ClientEventID: operativePlayerFreedEvent, ObjectID: run.record.TargetObjectID,
		})
		if marshalErr != nil {
			return nil, fmt.Errorf("cageRetireEvent: %w", marshalErr)
		}
		packets = append(packets, resetPacket, freedPacket)
		if run.record.GUID == util.HashID("NomadSpacetimeAgent_CageModifier") {
			dropPacket, dropErr := npcraknet.AnimationState(run.record.TargetObjectID, "gravitystorm_target_drop", timestamp)
			if dropErr != nil {
				return nil, fmt.Errorf("cageRetireDrop: %w", dropErr)
			}
			packets = append(packets, dropPacket)
		}
	}
	isCreated, err := run.release(pool)
	if err != nil {
		return nil, fmt.Errorf("cageRetireRelease: %w", err)
	}
	if isCreated && run.cancel != nil {
		run.cancel()
	}
	if run.operativeCage != nil {
		run.operativeCage.isComplete = true
	}
	for sessionKey, member := range e.sessions {
		if member.operativeCage == run {
			member.operativeCage = nil
			if member.deployedObjectID == run.record.TargetObjectID {
				attribute, attributeErr := nativeSilenceAttribute(member, e.now())
				if attributeErr != nil {
					return packets, fmt.Errorf("cageReleaseSilence: %w", attributeErr)
				}
				packets = append(packets, attribute)
			}
		}
		if member.campaignNPCModifiers[run.instanceID] == run && member.zone != nil {
			member.zone.Effect().Remove(run.instanceID)
		}
		member.untrackCampaignNPCModifier(run)
		e.sessions[sessionKey] = member
	}
	return packets, nil
}

// Retire before a transport reset or member removal discards its action maps.
// Queue deletes directly to each remaining zone member because the departing
// connection's guarded scheduler can no longer commit a peer publication.
func (e *gameplaySessionRegistry) retireOperativeChannelsLocked(
	member *gameplayPeerSession, pool *modifierPool,
) error {
	if member == nil {
		return nil
	}
	silenceErr := e.retireSilenceFieldRecipientsLocked(member, pool)
	if silenceErr != nil {
		return fmt.Errorf("fieldRecipientCleanup: %w", silenceErr)
	}
	plasmaPackets, plasmaErr := member.stopPlasmaWalls(0)
	if plasmaErr != nil {
		return fmt.Errorf("plasmaRetire: %w", plasmaErr)
	}
	member.queuePackets(plasmaPackets)
	poolErr := e.retireNomadFrogPoolsLocked(member)
	if poolErr != nil {
		return fmt.Errorf("frogPoolsRetire: %w", poolErr)
	}
	runs := make(map[uint32]*campaignNPCModifierRun)
	var packets [][]byte
	if member.operativeCage != nil {
		runs[member.operativeCage.instanceID] = member.operativeCage
	}
	var effectRetireErr error
	for _, state := range member.operativeChannels {
		effectPackets, effectErr := state.retireSupportEffects()
		packets = append(packets, effectPackets...)
		effectRetireErr = errors.Join(effectRetireErr, effectErr)
		state.isComplete = true
		state.cancelSchedule()
		packets = append(packets, state.retirementPackets...)
		state.retirementPackets = nil
		if state.run != nil {
			runs[state.run.instanceID] = state.run
		}
	}
	retireErr := effectRetireErr
	for _, run := range runs {
		deletePackets, err := e.retireOperativeCageLocked(run, pool)
		if err != nil {
			retireErr = errors.Join(retireErr, err)
			continue
		}
		packets = append(packets, deletePackets...)
		member.untrackCampaignNPCModifier(run)
		if member.operativeCage == run {
			member.operativeCage = nil
		}
	}
	member.operativeChannels = nil
	for sessionKey, observer := range e.sessions {
		if observer.zone != member.zone || observer.binding.UserID == member.binding.UserID ||
			observer.isRejoinPending || !observer.stage.IsDungeon() {
			continue
		}
		observer.queuePackets(packets)
		e.sessions[sessionKey] = observer
	}
	if retireErr != nil {
		return fmt.Errorf("cageTeardown: %w", retireErr)
	}
	return nil
}

func (e *gameplaySessionRegistry) operativePlayerCountLocked(targetZone *zone.Zone) int {
	count := 0
	for _, member := range e.sessions {
		if member.zone == targetZone && member.stage.IsDungeon() && !member.isRejoinPending {
			count++
		}
	}
	return count
}

// Retire one defeated/interrupted source across every party member. The source
// channel and the target modifier may be owned by different transport sessions.
func (e *gameplaySessionRegistry) retireOperativeSourceLocked(targetZone *zone.Zone, sourceID uint32, pool *modifierPool) ([][]byte, error) {
	var packets [][]byte
	for memberKey, member := range e.sessions {
		if member.zone != targetZone {
			continue
		}
		state := member.operativeChannels[sourceID]
		if state == nil {
			continue
		}
		effectPackets, effectErr := state.retireSupportEffects()
		if effectErr != nil {
			return packets, fmt.Errorf("operativeSourceEffect: %w", effectErr)
		}
		packets = append(packets, effectPackets...)
		state.isComplete = true
		state.cancelSchedule()
		deletePackets, err := e.retireOperativeCageLocked(state.run, pool)
		if err != nil {
			return packets, fmt.Errorf("operativeSourceModifier: %w", err)
		}
		packets = append(packets, deletePackets...)
		packets = append(packets, state.retirementPackets...)
		state.retirementPackets = nil
		member = e.sessions[memberKey]
		delete(member.operativeChannels, sourceID)
		e.sessions[memberKey] = member
	}
	return packets, nil
}
