package gameplay

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneeffect "github.com/darkspinnet/darkspin/server/zone/effect"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const (
	campaignNPCDiseaseSpreadRadius   = float32(5)
	campaignNPCDiseaseImmunityPeriod = 7 * time.Second
)

type campaignNPCDiseaseRun struct {
	activeObjectIDs map[uint32]struct{}
	immuneObjectIDs map[uint32]struct{}
}

func newCampaignNPCDiseaseRun() *campaignNPCDiseaseRun {
	return &campaignNPCDiseaseRun{
		activeObjectIDs: make(map[uint32]struct{}),
		immuneObjectIDs: make(map[uint32]struct{}),
	}
}

func (e *campaignNPCDiseaseRun) admit(objectID uint32) bool {
	if e == nil || objectID == 0 {
		return false
	}
	if _, isActive := e.activeObjectIDs[objectID]; isActive {
		return false
	}
	if _, isImmune := e.immuneObjectIDs[objectID]; isImmune {
		return false
	}
	e.activeObjectIDs[objectID] = struct{}{}
	return true
}

func (e *campaignNPCDiseaseRun) canAdmit(objectID uint32) bool {
	if e == nil || objectID == 0 {
		return false
	}
	if _, isActive := e.activeObjectIDs[objectID]; isActive {
		return false
	}
	_, isImmune := e.immuneObjectIDs[objectID]
	return !isImmune
}

func (e *campaignNPCDiseaseRun) expire(objectID uint32) {
	if e == nil || objectID == 0 {
		return
	}
	delete(e.activeObjectIDs, objectID)
	e.immuneObjectIDs[objectID] = struct{}{}
}

func (e *campaignNPCDiseaseRun) rollback(objectID uint32) {
	if e == nil || objectID == 0 {
		return
	}
	delete(e.activeObjectIDs, objectID)
}

type campaignNPCPoisonRun struct {
	key                    campaignNPCPoisonKey
	modifier               *campaignNPCModifierRun
	packet                 raknet.Packet
	plan                   zonenpc.AttackPlan
	binding                game.GameplayBinding
	tickDamage             game.DamageRange
	revision               uint64
	stackCount             uint32
	cancel                 raknet.CancelSchedule
	disease                *campaignNPCDiseaseRun
	stackingExpiryRevision uint64
	stackingExpiryCancel   raknet.CancelSchedule
	stackingExpiresAt      time.Time
	stackingTickAt         time.Time
	stackingTickTimestamp  uint64
}

type campaignNPCPoisonKey struct {
	targetObjectID uint32
	modifierName   string
	sourceObjectID uint32
}

type campaignNPCPoisonStep struct {
	isExpiry       bool
	runtime        campaignNPCActionRuntime
	sessionKey     string
	generation     uint64
	timestamp      uint64
	tickIndex      uint32
	revision       uint64
	run            *campaignNPCPoisonRun
	stackingTickAt time.Time
}

func (e campaignNPCPoisonStep) produce() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation &&
		peerSession.campaignNPCPoisons[e.run.key] == e.run &&
		e.run.revision == e.revision
	if !isCurrent {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	if e.isExpiry {
		packet, err := effectraknet.ModifierDelete(e.run.plan.TargetObjectID, e.run.modifier.instanceID)
		if err != nil {
			e.runtime.registry.mutex.Unlock()
			return nil, fmt.Errorf("poisonExpiryDelete: %w", err)
		}
		delete(peerSession.campaignNPCPoisons, e.run.key)
		peerSession.untrackCampaignNPCModifier(e.run.modifier)
		e.expireDiseaseLocked(&peerSession)
		e.runtime.registry.sessions[e.sessionKey] = peerSession
		e.runtime.registry.mutex.Unlock()
		isCreated, err := e.run.modifier.release(e.runtime.modifierPool)
		if err != nil {
			return nil, fmt.Errorf("poisonExpiryRelease: %w", err)
		}
		if !isCreated {
			return nil, nil
		}
		return [][]byte{packet}, nil
	}
	profile := e.run.plan.Profile
	if isCadencedNPCPoison(profile.ModifierName) &&
		(e.run.stackingTickAt != e.stackingTickAt || e.stackingTickAt.After(e.run.stackingExpiresAt)) {
		e.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	if profile.ModifierName == "ShadowCurse" {
		// Build 103 chunk 649 inherits OnAgentDeath from DoT149; the initiator's damage is already snapshotted.
		target, isTargetFound := peerSession.campaignNPCTarget(e.generation, e.run.plan.TargetObjectID)
		if !isTargetFound || target.HitPoint <= 0 || peerSession.isZoneTerminal() {
			delete(peerSession.campaignNPCPoisons, e.run.key)
			peerSession.untrackCampaignNPCModifier(e.run.modifier)
			e.runtime.registry.sessions[e.sessionKey] = peerSession
			if e.run.cancel != nil {
				e.run.cancel()
			}
			e.runtime.registry.mutex.Unlock()
			packets, err := releaseNashiraCurse(e.run, e.runtime.modifierPool)
			if err != nil {
				return nil, fmt.Errorf("curseRetire: %w", err)
			}
			return packets, nil
		}
	}
	if peerSession.zone.NPCRandom() == nil {
		e.runtime.registry.mutex.Unlock()
		return nil, errors.New("enemy poison random unavailable")
	}
	selectedDamage, err := sim.SelectRankDamage(
		peerSession.zone.NPCRandom(),
		sim.DamageRange{
			Minimum: e.run.tickDamage.Minimum,
			Maximum: e.run.tickDamage.Maximum,
		},
	)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("enemyPoisonSelect: %w", err)
	}
	result := zonenpc.AttackResult{
		Damage: selectedDamage * float32(e.run.stackCount),
	}
	packets, statDelta, isApplied, err := e.runtime.applyEnemyStatusDamage(
		&peerSession, e.generation, e.run.plan, result, e.timestamp,
	)
	if err != nil {
		e.runtime.registry.mutex.Unlock()
		return nil, fmt.Errorf("enemyPoisonDamage: %w", err)
	}
	if isCadencedNPCPoison(profile.ModifierName) {
		e.run.stackingTickAt = e.stackingTickAt.Add(profile.ModifierTickDuration)
		e.run.stackingTickTimestamp = e.timestamp + uint64(profile.ModifierTickDuration/time.Millisecond)
	}
	isFinal := time.Duration(e.tickIndex)*profile.ModifierTickDuration >=
		profile.ModifierDuration
	if isCadencedNPCPoison(profile.ModifierName) {
		isFinal = false
	}
	if isFinal {
		delete(peerSession.campaignNPCPoisons, e.run.key)
		peerSession.untrackCampaignNPCModifier(e.run.modifier)
		e.expireDiseaseLocked(&peerSession)
	}
	spreadPlan := make([]zonenpc.AttackPlan, 0)
	if isApplied && e.run.disease != nil && isCampaignNPCDiseaseProfile(profile) {
		target, isTargetFound := peerSession.campaignNPCTarget(
			e.generation, e.run.plan.TargetObjectID,
		)
		if isTargetFound {
			for _, candidate := range peerSession.zone.LiveNPCTargets() {
				if candidate.ObjectID == target.ObjectID || candidate.HitPoint <= 0 ||
					!e.run.disease.canAdmit(candidate.ObjectID) ||
					!zonegeometry.ContainsSphereStrict(candidate.Position, target.Position,
						campaignNPCDiseaseSpreadRadius+peerSession.zone.NPCTargetSpatialRadius(candidate)) {
					continue
				}
				plan := e.run.plan
				plan.TargetObjectID = candidate.ObjectID
				plan.TargetPosition = candidate.Position
				if profile.ModifierName == "VerdanthBossPrimaryPlague" {
					plan.Profile.ModifierName = "VerdanthBossSecondaryPlague"
				} else if isDiseasedPlague(profile.ModifierName) {
					plan.Profile.ModifierName = "SecondaryPlague"
					plan.Profile.ModifierID = 0xa672a96b
				}
				spreadPlan = append(spreadPlan, plan)
			}
		}
	}
	disease, packet, tickDamage := e.run.disease, e.run.packet, e.run.tickDamage
	e.runtime.registry.sessions[e.sessionKey] = peerSession
	e.runtime.registry.mutex.Unlock()
	var retainedTickDamages []game.DamageRange
	if isDiseasedPlague(profile.ModifierName) {
		retainedTickDamages = []game.DamageRange{tickDamage}
	}
	for index, plan := range spreadPlan {
		spreadPackets, spreadErr := e.runtime.applyCampaignNPCDisease(
			disease, packet, e.sessionKey, e.generation, plan, e.timestamp,
			retainedTickDamages...,
		)
		if spreadErr != nil {
			return nil, fmt.Errorf("enemyPoisonSpread[%d]: %w", index, spreadErr)
		}
		packets = append(packets, spreadPackets...)
	}

	if isFinal {
		isCreated, releaseErr := e.run.modifier.release(e.runtime.modifierPool)
		if releaseErr != nil {
			return nil, fmt.Errorf("enemyPoisonRelease: %w", releaseErr)
		}
		if isCreated {
			deletePacket, deleteErr := effectraknet.ModifierDelete(
				e.run.plan.TargetObjectID, e.run.modifier.instanceID,
			)
			if deleteErr != nil {
				return nil, fmt.Errorf("enemyPoisonDelete: %w", deleteErr)
			}
			packets = append(packets, deletePacket)
		}
	}
	err = e.runtime.stats.Record(context.Background(), e.run.binding, statDelta)
	if err != nil {
		return nil, fmt.Errorf("enemyPoisonStats: %w", err)
	}
	if isCadencedNPCPoison(profile.ModifierName) {
		err = e.scheduleStackingBurnTick()
		if err != nil {
			return packets, fmt.Errorf("burnTick: %w", err)
		}
	}
	return packets, nil
}

func (e campaignNPCPoisonStep) expireDiseaseLocked(member *gameplayPeerSession) {
	if e.run.disease == nil {
		return
	}
	objectID := e.run.plan.TargetObjectID
	e.run.disease.expire(objectID)
	if member.campaignNPCDiseaseImmunityEnds == nil {
		member.campaignNPCDiseaseImmunityEnds = make(map[uint32]uint64)
	}
	member.campaignNPCDiseaseImmunityEnds[objectID] = e.timestamp + uint64(campaignNPCDiseaseImmunityPeriod/time.Millisecond)
}

func (r campaignNPCActionRuntime) applyCampaignNPCPoison(
	packet raknet.Packet,
	sessionKey string,
	generation uint64,
	plan zonenpc.AttackPlan,
	timestamp uint64,
) ([][]byte, error) {
	return r.applyCampaignNPCDisease(
		nil, packet, sessionKey, generation, plan, timestamp,
	)
}

func (r campaignNPCActionRuntime) applyCampaignNPCDisease(
	disease *campaignNPCDiseaseRun,
	packet raknet.Packet,
	sessionKey string,
	generation uint64,
	plan zonenpc.AttackPlan,
	timestamp uint64,
	retainedTickDamages ...game.DamageRange,
) ([][]byte, error) {
	profile := plan.Profile
	if sessionKey == "" || generation == 0 ||
		plan.SourceObjectID == 0 || plan.TargetObjectID == 0 ||
		!isCampaignNPCDamageOverTimeProfile(profile) ||
		(!isCadencedNPCPoison(profile.ModifierName) && !isDiseasedPlague(profile.ModifierName) &&
			profile.ModifierDuration%profile.ModifierTickDuration != 0) {
		return nil, errors.New("enemy damage over time request invalid")
	}

	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		peerSession.zone != nil && peerSession.zone.NPCs() != nil
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	target, isTargetFound := peerSession.campaignNPCTarget(
		generation, plan.TargetObjectID,
	)
	if profile.ModifierName == "MushroomCryosPoison" {
		target, isTargetFound = peerSession.zone.NPCContactTarget(plan.TargetObjectID)
	}
	if !isTargetFound {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	// Build 103 modifiers 508 and 485 are Unique. DOT 149 checks immunity only on spread.
	isDirectPlague := disease == nil && (profile.ModifierName == "PrimaryPlague" ||
		profile.ModifierName == "VerdanthBossPrimaryPlague")
	if !isDirectPlague && isCampaignNPCDiseaseProfile(profile) &&
		timestamp < peerSession.campaignNPCDiseaseImmunityEnds[plan.TargetObjectID] {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	if !isDirectPlague && (isDiseasedPlague(profile.ModifierName) || profile.ModifierName == "VerdanthBossSecondaryPlague") &&
		r.hasDiseasedPlagueProtectionLocked(&peerSession, plan.TargetObjectID, timestamp, profile.ModifierName) {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	if r.isNPCStatusRecipientImmuneLocked(&peerSession, target) {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	if immunity := equipmentDamageOverTimeImmunity(profile.ModifierName); immunity != 0 {
		recipient, recipientKey := r.heroTargetSession(&peerSession, target)
		_ = recipientKey // Admission only reads the recipient.
		if recipient.hasChainEquipmentImmunity(immunity) {
			r.registry.mutex.Unlock()
			return nil, nil
		}
	}
	if target.IsHero && hasNativeNPCPoisonDuration(profile.ModifierName) {
		recipient, recipientKey := r.heroTargetSession(&peerSession, target)
		if recipient == nil || recipient.deployedCreatureIndex >= uint32(len(recipient.binding.Creatures)) {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("poisonRecipient: unavailable target=%d session=%s", plan.TargetObjectID, recipientKey)
		}
		duration, err := projectRecipientModifierDuration(profile.ModifierDuration, 36,
			recipient.binding.Creatures[recipient.deployedCreatureIndex], 0)
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("poisonDuration: %w", err)
		}
		profile.ModifierDuration = duration
		plan.Profile = profile
	}
	tickDamage := game.DamageRange{
		Minimum: profile.ModifierTickDamage,
		Maximum: profile.ModifierTickDamage,
	}
	if len(retainedTickDamages) != 0 {
		tickDamage = retainedTickDamages[0]
	} else {
		source, isSourceFound := peerSession.zone.NPCs().NPC(plan.SourceObjectID)
		if !isSourceFound {
			r.registry.mutex.Unlock()
			return nil, nil
		}
		if profile.ModifierName == "MushroomCryosPoison" && (!source.IsPublished || source.IsDefeated || source.HitPoint <= 0) {
			r.registry.mutex.Unlock()
			return nil, nil
		}
		if profile.ModifierMinimumTickDamage > 0 {
			var err error
			tickDamage, err = zonenpc.ResolveModifierTickDamage(source, profile)
			if err != nil {
				r.registry.mutex.Unlock()
				return nil, fmt.Errorf("enemyPoisonTickDamage: %w", err)
			}
		}
	}
	if peerSession.campaignNPCPoisons == nil {
		peerSession.campaignNPCPoisons = make(map[campaignNPCPoisonKey]*campaignNPCPoisonRun)
	}
	key := nativeNPCPoisonKey(plan)
	previous := peerSession.campaignNPCPoisons[key]
	if previous != nil && isCadencedNPCPoison(profile.ModifierName) {
		var packets [][]byte
		var refreshErr error
		if profile.ModifierName == "MushroomCryosPoison" {
			packets, refreshErr = r.refreshMushroomPoisonLocked(packet, sessionKey, generation, previous, timestamp)
		} else {
			packets, refreshErr = r.refreshStackingBurnLocked(packet, sessionKey, generation, previous, plan, timestamp)
		}
		r.registry.mutex.Unlock()
		if refreshErr != nil {
			return nil, fmt.Errorf("burnRefresh: %w", refreshErr)
		}
		return packets, nil
	}
	if previous != nil && !isDirectPlague && (isCampaignNPCDiseaseProfile(profile) ||
		profile.ModifierName == "ShadowCurse" || profile.ModifierName == "NomadSpecialFour_Poison") {
		r.registry.mutex.Unlock()
		return nil, nil
	}
	isNew := previous == nil
	run := previous
	if isNew {
		if isCampaignNPCDiseaseProfile(profile) {
			if disease == nil {
				disease = newCampaignNPCDiseaseRun()
			}
			if !disease.admit(plan.TargetObjectID) {
				r.registry.mutex.Unlock()
				return nil, nil
			}
		}
		modifier, err := newCampaignNPCModifierRun(r.modifierPool)
		if err != nil {
			if disease != nil {
				disease.rollback(plan.TargetObjectID)
			}
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("enemyPoisonRun: %w", err)
		}
		run = &campaignNPCPoisonRun{
			key: key, modifier: modifier, binding: peerSession.binding,
			packet: packet, disease: disease,
		}
		if profile.ModifierName == "MushroomCryosPoison" {
			modifier.record = zoneeffect.Modifier{InstanceID: modifier.instanceID, GUID: profile.ModifierGUID(), SourceObjectID: plan.SourceObjectID, TargetObjectID: plan.TargetObjectID, Duration: profile.ModifierDuration, Rank: uint32(max(int32(1), profile.AbilityRank)), Kind: zoneeffect.ModifierKindDebuff}
		}
		err = peerSession.trackCampaignNPCModifier(modifier)
		if err != nil {
			if disease != nil {
				disease.rollback(plan.TargetObjectID)
			}
			r.registry.mutex.Unlock()
			_, releaseErr := modifier.release(r.modifierPool)
			return nil, fmt.Errorf(
				"enemyPoisonTrack: %w", errors.Join(err, releaseErr),
			)
		}
	}
	previousPlan := run.plan
	previousTickDamage := run.tickDamage
	previousRevision := run.revision
	previousStackCount := run.stackCount
	previousCancel := run.cancel
	tickPlan := plan
	if profile.IsModifierDamageProfileKnown {
		tickPlan.Profile.DescriptorMask = profile.ModifierDescriptorMask
		tickPlan.Profile.DamageType = profile.ModifierDamageType
		tickPlan.Profile.DamageSource = profile.ModifierDamageSource
		tickPlan.Profile.IsDamageProfileKnown = true
	}
	run.plan = tickPlan
	run.tickDamage = tickDamage
	run.revision++
	if isDirectPlague {
		run.stackCount = 1
	} else {
		run.stackCount = min(profile.ModifierMaximumStack, run.stackCount+1)
	}
	if isCadencedNPCPoison(profile.ModifierName) {
		startedAt := r.now()
		run.stackingTickAt = startedAt.Add(profile.ModifierTickDuration)
		run.stackingTickTimestamp = timestamp + uint64(profile.ModifierTickDuration/time.Millisecond)
		run.stackingExpiresAt = startedAt.Add(profile.ModifierDuration)
	}
	revision := run.revision
	stackCount := run.stackCount
	peerSession.campaignNPCPoisons[key] = run
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()

	createPacket, err := effectraknet.ModifierCreate(
		effectraknet.ModifierCreateRequest{
			SourceObjectID: plan.SourceObjectID,
			TargetObjectID: plan.TargetObjectID,
			ModifierID:     profile.ModifierGUID(),
			InstanceID:     run.modifier.instanceID,
			Rank:           uint32(max(1, profile.AbilityRank)),
			StackCount:     stackCount,
			Duration:       profile.ModifierDuration,
			Timestamp:      timestamp,
		},
	)
	if err != nil {
		r.rollbackCampaignNPCPoison(
			sessionKey, generation, run, isNew, previousPlan,
			previousTickDamage, previousRevision, revision,
			previousStackCount, previousCancel,
		)
		return nil, fmt.Errorf("enemyPoisonCreate: %w", err)
	}

	tickCount := uint32(profile.ModifierDuration / profile.ModifierTickDuration)
	if profile.ModifierDuration%profile.ModifierTickDuration != 0 {
		tickCount++
	}
	if isCadencedNPCPoison(profile.ModifierName) {
		tickCount = 1
	}
	producers := make([]raknet.ScheduledPacketProducer, 0, tickCount)
	for tickIndex := uint32(1); tickIndex <= tickCount; tickIndex++ {
		delay := time.Duration(tickIndex) * profile.ModifierTickDuration
		isExpiry := !isCadencedNPCPoison(profile.ModifierName) && delay > profile.ModifierDuration
		if isExpiry {
			delay = profile.ModifierDuration
		}
		step := campaignNPCPoisonStep{
			isExpiry: isExpiry,
			runtime:  r, sessionKey: sessionKey, generation: generation,
			timestamp: timestamp + uint64(delay/time.Millisecond),
			tickIndex: tickIndex, revision: revision, run: run,
			stackingTickAt: run.stackingTickAt,
		}
		producers = append(producers, raknet.ScheduledPacketProducer{
			Delay: delay, Produce: step.produce,
		})
	}
	cancel, scheduleErr := scheduleNPCProducers(r.registry, packet, producers)
	if scheduleErr == nil && cancel == nil {
		scheduleErr = errors.New("nil cancellation")
	}
	if scheduleErr != nil {
		r.rollbackCampaignNPCPoison(
			sessionKey, generation, run, isNew, previousPlan,
			previousTickDamage, previousRevision, revision,
			previousStackCount, previousCancel,
		)
		return nil, fmt.Errorf("enemyPoisonSchedule: %w", scheduleErr)
	}
	r.registry.mutex.Lock()
	latest, isLatestFound := r.registry.sessions[sessionKey]
	isLatest := isLatestFound && latest.generation == generation &&
		latest.campaignNPCPoisons[key] == run &&
		run.revision == revision
	if isLatest {
		if isDirectPlague && !isNew {
			run.disease.expire(plan.TargetObjectID)
			run.disease = newCampaignNPCDiseaseRun()
			run.disease.activeObjectIDs[plan.TargetObjectID] = struct{}{}
			run.packet = packet
		}
		run.cancel = cancel
		r.registry.sessions[sessionKey] = latest
	}
	r.registry.mutex.Unlock()
	if !isLatest {
		cancel()
		if isNew && run.disease != nil {
			r.registry.mutex.Lock()
			run.disease.rollback(plan.TargetObjectID)
			r.registry.mutex.Unlock()
		}
		return nil, nil
	}
	if previousCancel != nil {
		previousCancel()
	}
	if isNew {
		run.modifier.create()
	}
	if isCadencedNPCPoison(profile.ModifierName) {
		r.registry.mutex.Lock()
		latest, isLatestFound := r.registry.sessions[sessionKey]
		var refreshErr error
		if isLatestFound && latest.generation == generation && latest.campaignNPCPoisons[key] == run &&
			run.stackingExpiryRevision == 0 {
			refreshErr = r.scheduleStackingBurnExpiryLocked(packet, sessionKey, generation, run, timestamp)
		}
		r.registry.mutex.Unlock()
		if refreshErr != nil {
			cancel()
			r.rollbackCampaignNPCPoison(sessionKey, generation, run, isNew, previousPlan,
				previousTickDamage, previousRevision, revision, previousStackCount, previousCancel)
			return nil, fmt.Errorf("burnExpiry: %w", refreshErr)
		}
	}
	if isNew && profile.ModifierName == "MushroomCryosPoison" {
		r.registry.mutex.Lock()
		member, isFound := r.registry.sessions[sessionKey]
		var effectErr error
		if isFound && member.generation == generation && member.campaignNPCPoisons[key] == run {
			effectErr = r.attachMushroomPoisonLocked(member, run.modifier)
		}
		r.registry.mutex.Unlock()
		if errors.Is(effectErr, errChannelAttachmentCapacity) {
			// All effect slots of the hero are in use. The poison still works; only
			// its visual is missing. Failing here would repeat on every world poll.
			r.logger.Printf("RakNet mushroom poison visual skipped object=%d: %v", run.plan.TargetObjectID, effectErr)
			effectErr = nil
		}
		if effectErr != nil {
			r.rollbackCampaignNPCPoison(sessionKey, generation, run, isNew, previousPlan, previousTickDamage, previousRevision, revision, previousStackCount, previousCancel)
			return nil, fmt.Errorf("mushroomPoisonEffect: %w", effectErr)
		}
	}
	return [][]byte{createPacket}, nil
}

func isCampaignNPCDamageOverTimeProfile(profile zonenpc.ActionProfile) bool {
	return profile.ModifierName != "" && profile.ModifierDuration > 0 &&
		profile.ModifierTickDuration > 0 && profile.ModifierMaximumStack > 0 &&
		(profile.ModifierTickDamage > 0 || profile.ModifierMinimumTickDamage > 0)
}

func isCampaignNPCDiseaseProfile(profile zonenpc.ActionProfile) bool {
	return profile.ModifierName == "LifePlagueSpread" ||
		profile.ModifierName == "VerdanthBossPrimaryPlague" ||
		profile.ModifierName == "VerdanthBossSecondaryPlague" || isDiseasedPlague(profile.ModifierName)
}

func isDiseasedPlague(name string) bool {
	return name == "PrimaryPlague" || name == "SecondaryPlague"
}

func (r campaignNPCActionRuntime) hasDiseasedPlagueProtectionLocked(
	peerSession *gameplayPeerSession, targetObjectID uint32, timestamp uint64, modifierName string,
) bool {
	primary := campaignNPCPoisonKey{targetObjectID: targetObjectID, modifierName: "PrimaryPlague"}
	secondary := campaignNPCPoisonKey{targetObjectID: targetObjectID, modifierName: "SecondaryPlague"}
	if modifierName == "VerdanthBossSecondaryPlague" {
		primary.modifierName = "VerdanthBossPrimaryPlague"
		secondary.modifierName = "VerdanthBossSecondaryPlague"
	}
	for _, member := range r.registry.sessions {
		if member.zone != peerSession.zone {
			continue
		}
		if member.campaignNPCPoisons[primary] != nil || member.campaignNPCPoisons[secondary] != nil ||
			timestamp < member.campaignNPCDiseaseImmunityEnds[targetObjectID] {
			return true
		}
	}
	return false
}

func (r campaignNPCActionRuntime) rollbackCampaignNPCPoison(
	sessionKey string,
	generation uint64,
	run *campaignNPCPoisonRun,
	isNew bool,
	previousPlan zonenpc.AttackPlan,
	previousTickDamage game.DamageRange,
	previousRevision uint64,
	revision uint64,
	previousStackCount uint32,
	previousCancel raknet.CancelSchedule,
) {
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		peerSession.campaignNPCPoisons[run.key] == run &&
		run.revision == revision
	if isCurrent {
		if isNew {
			delete(peerSession.campaignNPCPoisons, run.key)
			peerSession.untrackCampaignNPCModifier(run.modifier)
			if run.disease != nil {
				run.disease.rollback(run.plan.TargetObjectID)
			}
		} else {
			run.plan = previousPlan
			run.tickDamage = previousTickDamage
			run.revision = previousRevision
			run.stackCount = previousStackCount
			run.cancel = previousCancel
		}
		r.registry.sessions[sessionKey] = peerSession
	}
	r.registry.mutex.Unlock()
	if isNew && isCurrent {
		_, _ = run.modifier.release(r.modifierPool)
	}
}
