package gameplay

import (
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	zoneeffect "github.com/darkspinnet/darkspin/server/zone/effect"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

type campaignNPCSupportKey struct {
	objectID    uint32
	abilityName string
}

type campaignNPCSupportStep struct {
	runtime    campaignNPCActionRuntime
	packet     raknet.Packet
	sessionKey string
	generation uint64
	timestamp  uint64
	startedAt  time.Time
	plan       zonenpc.AttackPlan
	spell      zonenpc.SupportSpell
	rank       uint32
	isReleased atomic.Bool
}

// The named support families have three independent gambits and no basic attack.
func (e campaignNPCActionRuntime) produceNPCSupport(packet raknet.Packet,
	sessionKey string, generation uint64, objectID uint32, timestamp uint64,
) ([][]byte, bool, error) {
	e.registry.mutex.Lock()
	member, isFound := e.registry.sessions[sessionKey]
	if !isFound || !member.isCampaignNPCSourceActive(generation, objectID) {
		e.registry.mutex.Unlock()
		return nil, false, nil
	}
	source, isSourceFound := member.zone.NPCs().NPC(objectID)
	spells := zonenpc.SupportSpells(source.Plan)
	if !isSourceFound || len(spells) == 0 {
		e.registry.mutex.Unlock()
		return nil, false, nil
	}
	var selected zonenpc.SupportSpell
	var selectedTarget npcSupportTarget
	startedAt := e.now()
	if member.isCampaignNPCActionActiveAt(generation, objectID, startedAt) &&
		member.zone.NPCs().SilenceRemaining(objectID, startedAt) == 0 {
		for _, spell := range spells {
			spell.Profile = zonenpc.ApplyAffixTiming(spell.Profile, source.Plan)
			if !source.IsSupportSpellReady(spell, startedAt) {
				continue
			}
			target := member.selectNPCSupportTarget(source, spell, 0)
			if target.objectID != 0 {
				selected, selectedTarget = spell, target
				break
			}
		}
	}
	if selectedTarget.objectID == 0 {
		target, isTargetFound := member.campaignNPCTarget(generation, source.TargetObjectID)
		maximumRange := float32(0)
		for _, spell := range spells {
			maximumRange = max(maximumRange, min(spell.ConditionRadius, spell.Profile.Range))
		}
		if isTargetFound && target.Position.Sub(source.Plan.Position).Length() > maximumRange+
			source.Plan.ActorFootprintRadius()+target.ActorFootprintRadius {
			member.clearNPCSupportIdles(objectID)
			e.registry.sessions[sessionKey] = member
			e.registry.mutex.Unlock()
			return nil, false, nil
		}
		e.registry.mutex.Unlock()
		packets, err := e.produceNPCSupportIdle(packet, sessionKey, generation, source, timestamp)
		if err != nil {
			return nil, true, fmt.Errorf("supportIdle: %w", err)
		}
		return packets, true, nil
	}
	profile := selected.Profile
	member.clearNPCSupportIdles(objectID)
	source.Plan.SupportIdleMovementBuff = 0
	plan := zonenpc.AttackPlan{SourceObjectID: objectID, TargetObjectID: selectedTarget.objectID,
		SourcePosition: source.Plan.Position, TargetPosition: selectedTarget.position,
		ActionGeneration: source.ActionGeneration, Profile: profile}
	// Build 103 chunks 483 and 1025 wait before InstantCast plays the
	// animation. Its WaitUntilTime still measures the hit from activation.
	if profile.AbilityName == "CastScopeBurn" || profile.AbilityName == "CastScopeDebuff" {
		plan.CastAnimationDelay = 300 * time.Millisecond
	}
	e.registry.sessions[sessionKey] = member
	e.registry.mutex.Unlock()
	step := &campaignNPCSupportStep{runtime: e, packet: packet, sessionKey: sessionKey,
		generation: generation, timestamp: timestamp, startedAt: startedAt,
		plan: plan, spell: selected, rank: uint32(zonenpc.EffectiveNPCRank(source.Plan))}
	packets, err := step.begin(selectedTarget.castRange)
	if err != nil {
		e.releaseActionGeneration(sessionKey, generation, objectID, source.ActionGeneration)
		return nil, true, fmt.Errorf("supportBegin: %w", err)
	}
	return packets, true, nil
}

func (e *campaignNPCSupportStep) arrive(timestamp uint64) ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	id := e.plan.SourceObjectID
	if !isFound || !member.isCampaignNPCSourceGenerationActive(e.generation, id, e.plan.ActionGeneration) {
		e.runtime.registry.mutex.RUnlock()
		return nil, nil
	}
	source, isSourceFound := member.zone.NPCs().NPC(id)
	now := e.runtime.now()
	target := member.selectNPCSupportTarget(source, e.spell, e.plan.TargetObjectID)
	isReady := isSourceFound && target.objectID != 0 && source.IsSupportSpellReady(e.spell, now) &&
		member.isCampaignNPCActionActiveAt(e.generation, id, now) && member.zone.NPCs().SilenceRemaining(id, now) == 0
	e.runtime.registry.mutex.RUnlock()
	if !isReady {
		packets, err := e.resumeAt(timestamp)
		if err != nil {
			return nil, fmt.Errorf("supportReselect: %w", err)
		}
		return packets, nil
	}
	e.timestamp, e.startedAt = timestamp, now
	e.plan.SourcePosition, e.plan.TargetPosition = source.Plan.Position, target.position
	packets, err := e.begin(target.castRange)
	if err != nil {
		return nil, fmt.Errorf("supportArrival: %w", err)
	}
	return packets, nil
}

func (e *campaignNPCSupportStep) begin(castRange float32) ([][]byte, error) {
	plan := e.plan
	profile := plan.Profile
	if plan.TargetPosition.Sub(plan.SourcePosition).Length() > castRange {
		pursuit := e.runtime.pursuit
		pursuit.supportSpell = &e.spell
		plan.Profile.Range = castRange
		packets, err := pursuit.approachSpell(e.packet, e.sessionKey, e.generation, e.timestamp, plan, e.arrive)
		if err != nil {
			return nil, fmt.Errorf("supportApproach: %w", err)
		}
		return packets, nil
	}
	packets, err := e.runtime.startNPCAttack(e.sessionKey, e.generation, plan, e.timestamp)
	if err != nil {
		return nil, fmt.Errorf("supportStart: %w", err)
	}
	producers := make([]raknet.ScheduledPacketProducer, 0, 3)
	if plan.CastAnimationDelay > 0 {
		producers = append(producers, raknet.ScheduledPacketProducer{Delay: plan.CastAnimationDelay, Produce: e.animate})
	}
	producers = append(producers,
		raknet.ScheduledPacketProducer{Delay: profile.HitDelay, Produce: e.hit},
		raknet.ScheduledPacketProducer{Delay: max(profile.HitDelay, profile.ReleaseDelay) + time.Millisecond, Produce: e.next},
	)
	cancel, err := scheduleNPCProducers(e.runtime.registry, e.packet, producers)
	if err == nil && cancel == nil {
		err = errors.New("nil cancellation")
	}
	if err != nil {
		return nil, fmt.Errorf("supportSchedule: %w", err)
	}
	return packets, nil
}

// Build 103 selects within the condition radius before MoveToRange (chunk 826).
type npcSupportTarget struct {
	objectID  uint32
	position  game.Vec3
	castRange float32
}

func (e *gameplayPeerSession) selectNPCSupportTarget(source zonenpc.Snapshot,
	spell zonenpc.SupportSpell, requiredID uint32,
) npcSupportTarget {
	sourceRadius := source.Plan.ActorFootprintRadius()
	if spell.IsAlly {
		for _, target := range e.zone.NPCs().LiveSnapshots() {
			if requiredID != 0 && target.Plan.ObjectID != requiredID {
				continue
			}
			padding := sourceRadius + target.Plan.ActorFootprintRadius()
			if target.IsDefeated || target.HitPoint <= 0 || (!spell.IsSelfAllowed && target.Plan.ObjectID == source.Plan.ObjectID) ||
				target.Faction != source.Faction || target.Plan.NPCProfile.NounType != game.NounTypeCreature ||
				target.Plan.Position.Sub(source.Plan.Position).Length() > spell.ConditionRadius+padding ||
				e.hasNPCSupportModifier(target.Plan.ObjectID, spell.Profile.ModifierName) {
				continue
			}
			return npcSupportTarget{objectID: target.Plan.ObjectID, position: target.Plan.Position, castRange: spell.Profile.Range + padding}
		}
		return npcSupportTarget{}
	}
	for _, target := range e.zone.LiveNPCTargets() {
		padding := sourceRadius + target.ActorFootprintRadius
		if requiredID != 0 && target.ObjectID != requiredID || target.HitPoint <= 0 ||
			target.Position.Sub(source.Plan.Position).Length() > spell.ConditionRadius+padding ||
			e.hasNPCSupportModifier(target.ObjectID, spell.Profile.ModifierName) {
			continue
		}
		return npcSupportTarget{objectID: target.ObjectID, position: target.Position, castRange: spell.Profile.Range + padding}
	}
	return npcSupportTarget{}
}

func (e *gameplayPeerSession) hasNPCSupportModifier(objectID uint32, name string) bool {
	for key, run := range e.campaignNPCPoisons {
		if run != nil && key.targetObjectID == objectID && key.modifierName == name {
			return true
		}
	}
	for _, modifier := range e.zone.Effect().Snapshot() {
		if modifier.TargetObjectID == objectID && modifier.GUID == util.HashID(name) {
			return true
		}
	}
	return false
}

func (e *campaignNPCSupportStep) animate() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && member.isCampaignNPCSourceGenerationActive(e.generation, e.plan.SourceObjectID, e.plan.ActionGeneration) &&
		member.isCampaignNPCActionActiveAt(e.generation, e.plan.SourceObjectID, e.runtime.now())
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	timestamp := e.timestamp + uint64(e.plan.CastAnimationDelay/time.Millisecond)
	packet, err := npcraknet.AnimationState(e.plan.SourceObjectID, e.plan.Profile.AnimationName, timestamp)
	if err != nil {
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.plan.SourceObjectID, e.plan.ActionGeneration)
		return nil, fmt.Errorf("supportAnimation: %w", err)
	}
	return [][]byte{packet}, nil
}

func (e *campaignNPCSupportStep) hit() ([][]byte, error) {
	packets, err := e.produceHit()
	if err != nil {
		// A failed producer cancels the group's remaining release callback.
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.plan.SourceObjectID, e.plan.ActionGeneration)
		return packets, fmt.Errorf("supportHit: %w", err)
	}
	return packets, nil
}

func (e *campaignNPCSupportStep) produceHit() ([][]byte, error) {
	e.runtime.registry.mutex.RLock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	now := e.runtime.now()
	isCurrent := isFound && member.isCampaignNPCSourceGenerationActive(e.generation, e.plan.SourceObjectID, e.plan.ActionGeneration) &&
		member.isCampaignNPCActionActiveAt(e.generation, e.plan.SourceObjectID, now)
	if isCurrent {
		// Build 103 0x9e07e0 checks silence on admission, before the cast starts.
		isCurrent = member.zone.NPCs().PaySupportSpellCooldown(e.plan.SourceObjectID, e.plan.ActionGeneration, e.spell, e.startedAt)
	}
	isRejectedTarget := isCurrent && e.spell.IsNomadScopeSpell() && !e.isScopeTargetValidLocked(&member, now)
	e.runtime.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	hitTimestamp := e.timestamp + uint64(e.plan.Profile.HitDelay/time.Millisecond)
	if isRejectedTarget {
		// InstantCast returns immediately on failed ValidateTarget after payment.
		packets, err := e.resumeAt(hitTimestamp)
		if err != nil {
			return packets, fmt.Errorf("scopeInvalidTarget: %w", err)
		}
		return packets, nil
	}
	var packets [][]byte
	var err error
	if isCampaignNPCDamageOverTimeProfile(e.plan.Profile) {
		packets, err = e.runtime.applyCampaignNPCPoison(e.packet, e.sessionKey, e.generation, e.plan, hitTimestamp)
	} else {
		packets, err = e.applyModifier()
	}
	if err != nil {
		return nil, fmt.Errorf("supportApply: %w", err)
	}
	if e.plan.Profile.ImpactEffectName != "" && len(packets) > 0 {
		impactPacket, impactErr := npcraknet.PositionedEffect(e.plan.Profile.ImpactEffectName, e.plan.TargetPosition)
		if impactErr != nil {
			return nil, fmt.Errorf("supportImpact: %w", impactErr)
		}
		packets = append(packets, impactPacket)
	}
	return packets, nil
}

func (e *campaignNPCSupportStep) isScopeTargetValidLocked(member *gameplayPeerSession, now time.Time) bool {
	world := member.zone
	if e.spell.IsAlly {
		source, isSourceFound := world.NPCs().NPC(e.plan.SourceObjectID)
		target, isTargetFound := world.NPCs().NPC(e.plan.TargetObjectID)
		return isSourceFound && isTargetFound && target.IsPublished && !target.IsBirthPending &&
			!target.IsDefeated && target.HitPoint > 0 && source.Faction == target.Faction && !target.IsIntangibleAt(now)
	}
	// The captured enemy can cloak during windup. ValidateHostileTarget checks
	// combatant life and Intangible without reading the AI visibility filter.
	hero, isHeroFound := world.Hero().SnapshotByObjectID(e.plan.TargetObjectID)
	if isHeroFound {
		return hero.HitPoint > 0 && !e.runtime.isNPCTargetIntangibleLocked(member, zone.NPCTarget{
			ObjectID: hero.ObjectID, UserID: hero.UserID, PeerGeneration: hero.PeerGeneration, IsHero: true,
		}, now)
	}
	companion, isCompanionFound := world.Companion().Snapshot(e.plan.TargetObjectID)
	return isCompanionFound && companion.IsCombatant && companion.HitPoint > 0 && !companion.IsIntangible
}

func (e *campaignNPCSupportStep) next() ([][]byte, error) {
	timestamp := e.timestamp + uint64(max(e.plan.Profile.HitDelay, e.plan.Profile.ReleaseDelay)/time.Millisecond) + 1
	packets, err := e.resumeAt(timestamp)
	if err != nil {
		e.runtime.releaseActionGeneration(e.sessionKey, e.generation, e.plan.SourceObjectID, e.plan.ActionGeneration)
		return packets, fmt.Errorf("supportRelease: %w", err)
	}
	return packets, nil
}

func (e *campaignNPCSupportStep) resumeAt(timestamp uint64) ([][]byte, error) {
	if !e.isReleased.CompareAndSwap(false, true) {
		return nil, nil
	}
	if e.runtime.finishScenarioNPCManualAction(e.sessionKey, e.generation, e.plan.SourceObjectID, e.plan.ActionGeneration) {
		return nil, nil
	}
	step := campaignNPCFirstActionStep{runtime: e.runtime, packet: e.packet, sessionKey: e.sessionKey,
		generation: e.generation, objectID: e.plan.SourceObjectID, actionGeneration: e.plan.ActionGeneration,
		timestamp: timestamp}
	packets, err := step.produce()
	if err != nil {
		return nil, fmt.Errorf("supportNext: %w", err)
	}
	return packets, nil
}

func (e *campaignNPCSupportStep) applyModifier() ([][]byte, error) {
	profile := e.plan.Profile
	run, err := newCampaignNPCModifierRun(e.runtime.modifierPool)
	if err != nil {
		return nil, fmt.Errorf("supportAllocate: %w", err)
	}
	kind := zoneeffect.ModifierKindDebuff
	if e.spell.IsAlly {
		kind = zoneeffect.ModifierKindBuff
	}
	run.record = zoneeffect.Modifier{InstanceID: run.instanceID, GUID: profile.ModifierGUID(),
		SourceObjectID: e.plan.SourceObjectID, TargetObjectID: e.plan.TargetObjectID,
		Rank: e.rank, Duration: profile.ModifierDuration, Kind: kind, IsIndefinite: e.spell.IsIndefinite,
		InitiatorObject: e.plan.SourceObjectID, StackCount: 1, EnergyDamageTakenIncrease: e.spell.EnergyDamageIncrease}
	if !e.spell.IsIndefinite {
		run.record.ExpiresAt = e.runtime.now().Add(profile.ModifierDuration)
	}
	e.runtime.registry.mutex.Lock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && member.generation == e.generation && member.zone != nil &&
		member.isCampaignNPCSourceGenerationActive(e.generation, e.plan.SourceObjectID, e.plan.ActionGeneration) &&
		!member.hasNPCSupportModifier(e.plan.TargetObjectID, profile.ModifierName)
	if isCurrent && e.spell.IsAlly {
		target, isTargetFound := member.zone.NPCs().NPC(e.plan.TargetObjectID)
		source, isSourceFound := member.zone.NPCs().NPC(e.plan.SourceObjectID)
		isCurrent = isTargetFound && isSourceFound && !target.IsDefeated && target.HitPoint > 0 && target.Faction == source.Faction
	} else if isCurrent {
		target, isTargetFound := member.campaignNPCTarget(e.generation, e.plan.TargetObjectID)
		isCurrent = isTargetFound && target.HitPoint > 0 && !e.runtime.isTargetDebuffImmuneLocked(&member, e.plan.TargetObjectID)
	}
	if isCurrent {
		err = member.trackCampaignNPCModifier(run)
		if err == nil {
			err = member.zone.Effect().Put(run.record)
		}
		if err == nil {
			e.runtime.registry.sessions[e.sessionKey] = member
		}
	}
	e.runtime.registry.mutex.Unlock()
	if !isCurrent || err != nil {
		e.runtime.rollbackCampaignNPCTimedModifier(e.sessionKey, e.generation, run)
		isReleased, releaseErr := run.release(e.runtime.modifierPool)
		if isReleased {
			return nil, errors.New("support uncreated modifier released as created")
		}
		if err != nil || releaseErr != nil {
			return nil, fmt.Errorf("supportTrack: %w", errors.Join(err, releaseErr))
		}
		return nil, nil
	}
	createPacket, err := effectraknet.ModifierCreate(effectraknet.ModifierCreateRequest{
		SourceObjectID: e.plan.SourceObjectID, TargetObjectID: e.plan.TargetObjectID,
		ModifierID: profile.ModifierGUID(), InstanceID: run.instanceID, Rank: run.record.Rank, StackCount: 1, Duration: profile.ModifierDuration,
		Timestamp: e.timestamp + uint64(profile.HitDelay/time.Millisecond), IsIndefinite: e.spell.IsIndefinite})
	if err != nil {
		e.runtime.rollbackCampaignNPCTimedModifier(e.sessionKey, e.generation, run)
		return nil, fmt.Errorf("supportCreate: %w", err)
	}
	if !e.spell.IsIndefinite {
		expiry := campaignNPCTimedModifierExpiryStep{runtime: e.runtime, sessionKey: e.sessionKey,
			generation: e.generation, targetObjectID: e.plan.TargetObjectID, run: run}
		cancel, scheduleErr := scheduleNPCProducers(e.runtime.registry, e.packet, []raknet.ScheduledPacketProducer{
			{Delay: profile.ModifierDuration, Produce: expiry.produce},
		})
		if scheduleErr == nil && cancel == nil {
			scheduleErr = errors.New("nil cancellation")
		}
		if scheduleErr != nil {
			e.runtime.rollbackCampaignNPCTimedModifier(e.sessionKey, e.generation, run)
			return nil, fmt.Errorf("supportExpiry: %w", scheduleErr)
		}
		run.cancel = cancel
	}
	if !run.create() {
		if run.cancel != nil {
			run.cancel()
		}
		return nil, nil
	}
	return [][]byte{createPacket}, nil
}
