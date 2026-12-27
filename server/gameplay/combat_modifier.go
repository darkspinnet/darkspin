package gameplay

import (
	"context"
	"errors"
	"fmt"
	"strings"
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

type campaignNPCTimedModifierExpiryStep struct {
	isSilence      bool
	runtime        campaignNPCActionRuntime
	sessionKey     string
	generation     uint64
	targetObjectID uint32
	run            *campaignNPCModifierRun
	expiresAt      time.Time
}

func (e campaignNPCTimedModifierExpiryStep) produce() ([][]byte, error) {
	if e.run.frogCage != nil {
		e.runtime.registry.mutex.Lock()
		packets, err := e.runtime.registry.retireOperativeCageLocked(e.run, e.runtime.modifierPool)
		e.runtime.registry.mutex.Unlock()
		if err != nil {
			return nil, fmt.Errorf("frogCageExpiry: %w", err)
		}
		return packets, nil
	}
	e.runtime.registry.mutex.Lock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	isCurrent := isFound && peerSession.generation == e.generation &&
		peerSession.campaignNPCModifiers[e.run.instanceID] == e.run
	if isCurrent && !e.expiresAt.IsZero() && e.run.record.ExpiresAt != e.expiresAt {
		isCurrent = false
	}
	if isCurrent {
		peerSession.untrackCampaignNPCModifier(e.run)
		if peerSession.zone != nil && peerSession.zone.Effect() != nil {
			peerSession.zone.Effect().Remove(e.run.instanceID)
		}
		e.runtime.registry.sessions[e.sessionKey] = peerSession
		if e.run.cancel != nil {
			e.run.cancel()
		}
	}
	e.runtime.registry.mutex.Unlock()
	if !isCurrent {
		return nil, nil
	}
	isCreated, err := e.run.release(e.runtime.modifierPool)
	if err != nil {
		return nil, fmt.Errorf("enemyTimedModifierRelease: %w", err)
	}
	if !isCreated {
		return nil, nil
	}
	packet, err := effectraknet.ModifierDelete(
		e.targetObjectID, e.run.instanceID,
	)
	if err != nil {
		return nil, fmt.Errorf("enemyTimedModifierDelete: %w", err)
	}
	packets := [][]byte{packet}
	if e.isSilence {
		packets, err = e.runtime.registry.appendSilenceAttribute(packets, peerSession.zone, e.targetObjectID)
		if err != nil {
			return packets, fmt.Errorf("timedSilenceExpiry: %w", err)
		}
	}
	if e.run.record.GUID == fistTauntGUID {
		e.runtime.registry.mutex.Lock()
		member, isMemberFound := e.runtime.registry.sessions[e.sessionKey]
		if isMemberFound && member.generation == e.generation {
			member.clearHeroControl(e.run.instanceID, e.targetObjectID)
			mindControlPackets, mindControlErr := member.refreshEnemyMindControl(e.runtime.now())
			if mindControlErr != nil {
				e.runtime.registry.mutex.Unlock()
				return packets, fmt.Errorf("fistTauntExpiry: %w", mindControlErr)
			}
			e.runtime.registry.sessions[e.sessionKey] = member
			packets = append(packets, mindControlPackets...)
		}
		e.runtime.registry.mutex.Unlock()
	}
	if e.run.record.MovementSpeedBuff != 0 {
		speedPackets, speedErr := e.runtime.refreshCampaignStatusSpeeds(e.sessionKey, e.generation,
			e.run.record.AttackSpeed != 0, e.targetObjectID)
		if speedErr != nil {
			return nil, fmt.Errorf("dazeExpirySpeed: %w", speedErr)
		}
		packets = append(packets, speedPackets...)
	}
	return packets, nil
}

func (r campaignNPCActionRuntime) applyCampaignNPCTimedModifier(
	packet raknet.Packet,
	sessionKey string,
	generation uint64,
	plan zonenpc.AttackPlan,
	timestamp uint64,
) ([][]byte, error) {
	profile := plan.Profile
	isFistTaunt := profile.ModifierGUID() == fistTauntGUID
	isCage := zonenpc.IsOperativeCage(profile.ModifierName)
	isStun := profile.ModifierName == "StalkerShock" || profile.ModifierName == "CitadelSpecialTwo_StunModifier" ||
		profile.ModifierName == "AcFreeze" || profile.ModifierName == "CryosBossShock"
	if profile.MovementSpeedBuff < 0 || isStun || isFistTaunt ||
		profile.ModifierName == "SleepModifier" || profile.ModifierName == "SilenceModifier" ||
		profile.ModifierName == "EntangleModifier" || profile.ModifierName == "VerdanthBasicRootmobModifier" {
		r.registry.mutex.RLock()
		sourceMember, isSourceFound := r.registry.sessions[sessionKey]
		if isSourceFound {
			target, isTargetFound := sourceMember.campaignNPCAttackTarget(sourceMember.generation, plan.SourceObjectID, plan.TargetObjectID)
			for targetKey, targetMember := range r.registry.sessions {
				if isTargetFound && targetMember.zone == sourceMember.zone && targetMember.binding.UserID == target.UserID &&
					targetMember.generation == target.PeerGeneration {
					sessionKey = targetKey
					generation = targetMember.generation
					break
				}
			}
		}
		r.registry.mutex.RUnlock()
	}
	if isCage &&
		!r.canApplyOperativeCage(sessionKey, generation, plan) {
		return nil, nil
	}
	isIndefinite := zonenpc.IsOperativeCage(profile.ModifierName) && profile.ModifierDuration == 0
	if profile.ModifierDuration > 0 && r.now == nil {
		return nil, errors.New("enemy modifier clock unavailable")
	}
	if sessionKey == "" || generation == 0 || plan.SourceObjectID == 0 ||
		plan.TargetObjectID == 0 || profile.ModifierName == "" ||
		(profile.ModifierDuration < 0 || profile.ModifierDuration == 0 && !isIndefinite) {
		return nil, errors.New("enemy timed modifier request invalid")
	}
	isRoot := profile.ModifierName == "EntangleModifier" ||
		profile.ModifierName == "VerdanthBasicRootmobModifier"
	if (profile.ModifierName == "SleepModifier" || isStun ||
		profile.ModifierName == "SilenceModifier" || profile.ModifierName == "CitadelMinionSuicide_Daze" || isRoot) && r.now == nil {
		return nil, errors.New("enemy modifier clock unavailable")
	}
	r.registry.mutex.RLock()
	member, isMemberFound := r.registry.sessions[sessionKey]
	isBlocked := isMemberFound && member.zone != nil &&
		r.registry.isNativeIrreplaceableModifierBlocked(&member, plan.TargetObjectID, profile.ModifierGUID())
	r.registry.mutex.RUnlock()
	if isBlocked {
		return nil, nil
	}
	run, err := newCampaignNPCModifierRun(r.modifierPool)
	if err != nil {
		return nil, fmt.Errorf("enemyTimedModifierRun: %w", err)
	}
	run.record = zoneeffect.Modifier{
		InstanceID: run.instanceID, GUID: profile.ModifierGUID(),
		SourceObjectID: plan.SourceObjectID, TargetObjectID: plan.TargetObjectID,
		Rank: uint32(max(int32(1), profile.AbilityRank)), Duration: profile.ModifierDuration, IsIndefinite: isIndefinite,
		Kind: zoneeffect.ModifierKindDebuff, InitiatorObject: plan.SourceObjectID,
		MovementSpeedBuff: profile.MovementSpeedBuff,
	}
	if isCage {
		run.cageStartedAt = r.now()
		run.cageStartTimestamp = timestamp
	}
	if !isIndefinite {
		run.record.ExpiresAt = r.now().Add(profile.ModifierDuration)
	}
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		peerSession.zone != nil
	var target zone.NPCTarget
	if isCurrent {
		target, isCurrent = peerSession.campaignNPCAttackTarget(
			generation, plan.SourceObjectID, plan.TargetObjectID,
		)
		if profile.ModifierName == "AcFreeze" {
			target, isCurrent = peerSession.zone.NPCContactTarget(plan.TargetObjectID)
		}
	}
	if isCurrent {
		var isImmune bool
		if isFistTaunt {
			isCurrent = !r.isTargetDebuffImmuneLocked(&peerSession, plan.TargetObjectID) &&
				(peerSession.binding.Mode != game.ModeChain || !peerSession.isOverdriveActiveAt(r.now()))
			recipient, recipientKey := r.heroTargetSession(&peerSession, target)
			_ = recipientKey // Admission only reads the recipient.
			isImmune = !isCurrent && target.HitPoint > 0 && recipient != nil
		} else {
			var isBlocked bool
			isBlocked, isImmune = r.npcStatusRecipientBlockLocked(&peerSession, target)
			// Build 103 cage template 426 has IsCage without IsDebuff.
			isCurrent = !isBlocked || (isCage && isImmune)
			isImmune = isImmune && !isCage && (isStun || isRoot || profile.MovementSpeedBuff < 0 ||
				profile.ModifierName == "SleepModifier" || profile.ModifierName == "SilenceModifier" ||
				profile.ModifierName == "CitadelMinionSuicide_Daze")
		}
		if isImmune {
			r.registry.queueControlImmunityLocked(&peerSession, plan.SourceObjectID, plan.TargetObjectID)
		}
	}
	if isCurrent && r.registry.isNativeIrreplaceableModifierBlocked(&peerSession, plan.TargetObjectID, profile.ModifierGUID()) {
		isCurrent = false
	}
	if isCurrent {
		isBlocked, isImmune := r.equipmentModifierBlockLocked(&peerSession, target, profile.ModifierName)
		isCurrent = !isBlocked
		if isImmune {
			r.registry.queueControlImmunityLocked(&peerSession, plan.SourceObjectID, plan.TargetObjectID)
		}
	}
	if isCurrent {
		profile.ModifierDuration, err = projectCampaignTimedModifierDuration(
			profile, peerSession, plan.TargetObjectID,
		)
		if err != nil {
			r.registry.mutex.Unlock()
			_, releaseErr := run.release(r.modifierPool)
			return nil, fmt.Errorf("enemyTimedDuration: %w", errors.Join(err, releaseErr))
		}
		run.record.Duration = profile.ModifierDuration
		if !isIndefinite {
			run.record.ExpiresAt = r.now().Add(profile.ModifierDuration)
		}
	}
	if isCurrent && profile.ModifierName == "VerdanthMeleeSlow" {
		packets, slowErr := r.applyVerdanthMeleeSlowLocked(packet, sessionKey, &peerSession, run, profile.ModifierMaximumStack, timestamp)
		r.registry.mutex.Unlock()
		if slowErr != nil {
			return nil, fmt.Errorf("verdanthSlow: %w", slowErr)
		}
		if run.isActive() {
			objectiveErr := peerSession.zone.RecordModifierCreated(context.Background(), run.instanceID,
				plan.SourceObjectID, plan.TargetObjectID, campaignNPCDebuffDescriptor(profile.ModifierName))
			if objectiveErr != nil && r.logger != nil {
				r.logger.Printf("RakNet Verdanth modifier objective skipped source=%d target=%d: %v",
					plan.SourceObjectID, plan.TargetObjectID, objectiveErr)
			}
		}
		speeds, speedErr := r.refreshCampaignStatusSpeeds(sessionKey, generation, true, plan.TargetObjectID)
		if speedErr != nil {
			return packets, fmt.Errorf("verdanthSlowSpeed: %w", speedErr)
		}
		return append(packets, speeds...), nil
	}
	if isCurrent {
		err = peerSession.trackCampaignNPCModifier(run)
		if err == nil {
			r.registry.sessions[sessionKey] = peerSession
		}
	}
	r.registry.mutex.Unlock()
	if !isCurrent || err != nil {
		_, releaseErr := run.release(r.modifierPool)
		if err != nil {
			return nil, fmt.Errorf(
				"enemyTimedModifierTrack: %w", errors.Join(err, releaseErr),
			)
		}
		if releaseErr != nil {
			return nil, fmt.Errorf("enemyTimedModifierRelease: %w", releaseErr)
		}
		return nil, nil
	}
	createPacket, err := effectraknet.ModifierCreate(
		effectraknet.ModifierCreateRequest{
			SourceObjectID: plan.SourceObjectID,
			TargetObjectID: plan.TargetObjectID,
			ModifierID:     profile.ModifierGUID(),
			InstanceID:     run.instanceID,
			Rank:           run.record.Rank,
			Duration:       profile.ModifierDuration, IsIndefinite: isIndefinite,
			Timestamp: timestamp, IsBound: isStun || isCage || profile.ModifierName == "SleepModifier" || profile.ModifierName == "NocturnaSpecialHomerFear",
		},
	)
	if err != nil {
		r.rollbackCampaignNPCTimedModifier(sessionKey, generation, run)
		return nil, fmt.Errorf("enemyTimedModifierCreate: %w", err)
	}
	expiry := campaignNPCTimedModifierExpiryStep{
		isSilence: profile.ModifierName == "SilenceModifier",
		runtime:   r, sessionKey: sessionKey, generation: generation,
		targetObjectID: plan.TargetObjectID, run: run,
	}
	cancel := raknet.CancelSchedule(operativeIndefiniteCancel)
	var scheduleErr error
	if !isIndefinite {
		cancel, scheduleErr = scheduleNPCProducers(r.registry, packet, []raknet.ScheduledPacketProducer{{
			Delay: profile.ModifierDuration, Produce: expiry.produce,
		}})

	}
	if scheduleErr == nil && cancel == nil {
		scheduleErr = errors.New("nil cancellation")
	}
	if scheduleErr != nil {
		r.rollbackCampaignNPCTimedModifier(sessionKey, generation, run)
		return nil, fmt.Errorf("enemyTimedModifierSchedule: %w", scheduleErr)
	}
	if !run.create() {
		cancel()
		return nil, nil
	}
	run.cancel = cancel
	err = peerSession.zone.Effect().Put(run.record)
	if err != nil {
		cancel()
		r.rollbackCampaignNPCTimedModifier(sessionKey, generation, run)
		return nil, fmt.Errorf("enemyTimedModifierInventory: %w", err)
	}
	descriptor := campaignNPCDebuffDescriptor(profile.ModifierName)
	if descriptor != 0 {
		objectiveErr := peerSession.zone.RecordModifierCreated(
			context.Background(), run.instanceID, plan.SourceObjectID,
			plan.TargetObjectID, descriptor,
		)
		if objectiveErr != nil && r.logger != nil {
			r.logger.Printf(
				"RakNet campaign modifier objective skipped source=%d target=%d: %v",
				plan.SourceObjectID, plan.TargetObjectID, objectiveErr,
			)
		}
	}
	packets := [][]byte{createPacket}
	if profile.ModifierName == "AcFreeze" {
		freezePackets, freezeErr := r.attachACFreeze(sessionKey, generation, run)
		if freezeErr != nil {
			cancel()
			r.rollbackCampaignNPCTimedModifier(sessionKey, generation, run)
			return nil, fmt.Errorf("acFreezeEffect: %w", freezeErr)
		}
		packets = append(packets, freezePackets...)
	}
	if profile.ModifierName == "MarkOfZelem" {
		visualPackets, visualErr := r.attachPolarisMark(sessionKey, generation, run, profile.TargetEffectName)
		if visualErr != nil {
			cancel()
			r.rollbackCampaignNPCTimedModifier(sessionKey, generation, run)
			return nil, fmt.Errorf("markReticle: %w", visualErr)
		}
		packets = append(packets, visualPackets...)
	}
	if isCage {
		trapAnimation, animationErr := npcraknet.AnimationState(plan.TargetObjectID, operativeCageAnimation(profile.ModifierName), timestamp)
		if animationErr != nil {
			cancel()
			r.rollbackCampaignNPCTimedModifier(sessionKey, generation, run)
			return nil, fmt.Errorf("cageTrapAnimation: %w", animationErr)
		}
		trappedPacket, marshalErr := raknet.MarshalApplication(raknet.ClientEventMessage{
			ClientEventID: operativePlayerTrappedEvent, ObjectID: plan.TargetObjectID,
		})
		if marshalErr != nil {
			cancel()
			r.rollbackCampaignNPCTimedModifier(sessionKey, generation, run)
			return nil, fmt.Errorf("cageTrapEvent: %w", marshalErr)
		}
		stopPackets, isBound, bindErr := r.bindOperativeCage(peerSession, run)
		if bindErr != nil || !isBound {
			cancel()
			r.rollbackCampaignNPCTimedModifier(sessionKey, generation, run)
			if bindErr != nil {
				return nil, fmt.Errorf("cageBind: %w", bindErr)
			}
			return nil, nil
		}
		packets = append(packets, stopPackets...)
		packets = append(packets, trapAnimation, trappedPacket)
		packets, err = r.registry.appendSilenceAttribute(packets, peerSession.zone, plan.TargetObjectID)
		if err != nil {
			return packets, fmt.Errorf("cageSilence: %w", err)
		}
	}
	if profile.ModifierName == "SleepModifier" {
		at := r.now()
		expiresAt := run.record.ExpiresAt
		r.registry.mutex.Lock()
		for targetSessionKey, targetSession := range r.registry.sessions {
			if targetSession.zone != peerSession.zone ||
				!targetSession.admitHeroControl(heroControlSleep, run, plan.TargetObjectID, expiresAt) {
				continue
			}
			interruptedBasic := targetSession.resetInterruptibleActionAdmission()
			if interruptedBasic != nil {
				interruptedBasic.Stop()
			}
			stopPackets, stopErr := stopEnemyControlledHeroMovement(&targetSession, at)
			if stopErr != nil {
				r.logger.Printf("RakNet sleeping hero stop omitted target=%d: %v", plan.TargetObjectID, stopErr)
			} else {
				packets = append(packets, stopPackets...)
			}
			controlPackets, controlErr := targetSession.refreshEnemyImmobilizedAttributes(at)
			if controlErr != nil {
				r.registry.mutex.Unlock()
				return nil, fmt.Errorf("enemySleepAttribute: %w", controlErr)
			}
			packets = append(packets, controlPackets...)
			r.registry.sessions[targetSessionKey] = targetSession
		}
		r.registry.mutex.Unlock()
	}
	if isStun {
		at := r.now()
		expiresAt := run.record.ExpiresAt
		r.registry.mutex.Lock()
		for targetSessionKey, targetSession := range r.registry.sessions {
			if targetSession.zone != peerSession.zone ||
				!targetSession.admitHeroControl(heroControlStun, run, plan.TargetObjectID, expiresAt) {
				continue
			}
			stopPackets, stopErr := stopEnemyControlledHeroMovement(&targetSession, at)
			if stopErr != nil {
				r.logger.Printf("RakNet stunned hero stop omitted target=%d: %v", plan.TargetObjectID, stopErr)
			} else {
				packets = append(packets, stopPackets...)
			}
			controlPackets, controlErr := targetSession.refreshEnemyImmobilizedAttributes(at)
			if controlErr != nil {
				r.registry.mutex.Unlock()
				return nil, fmt.Errorf("enemyStunAttribute: %w", controlErr)
			}
			packets = append(packets, controlPackets...)
			r.registry.sessions[targetSessionKey] = targetSession
		}
		r.registry.mutex.Unlock()
	}
	if profile.ModifierName == "SilenceModifier" {
		expiresAt := run.record.ExpiresAt
		r.registry.mutex.Lock()
		for targetSessionKey, targetSession := range r.registry.sessions {
			if targetSession.zone != peerSession.zone ||
				!targetSession.admitHeroControl(heroControlSilence, run, plan.TargetObjectID, expiresAt) {
				continue
			}
			r.registry.sessions[targetSessionKey] = targetSession
		}
		packets, err = r.registry.appendSilenceAttributeLocked(packets, peerSession.zone, plan.TargetObjectID)
		r.registry.mutex.Unlock()
		if err != nil {
			return packets, fmt.Errorf("timedSilence: %w", err)
		}
	}
	if isRoot {
		expiresAt := run.record.ExpiresAt
		rootStopPackets := make([][]byte, 0, 1)
		r.registry.mutex.Lock()
		for targetSessionKey, targetSession := range r.registry.sessions {
			if targetSession.zone != peerSession.zone ||
				!targetSession.admitHeroControl(heroControlRoot, run, plan.TargetObjectID, expiresAt) {
				continue
			}
			// Stop queued approach callbacks as well as the current route; they
			// otherwise restart movement toward an attack or trap on their next tick.
			targetSession.campaignPlayerPursuitSession().Cancel()
			rootPosition := targetSession.playerPosition
			if targetSession.playerMotion != nil {
				stoppedPosition, stopErr := targetSession.playerMotion.Stop(r.now())
				if stopErr == nil {
					rootPosition = toRakNetPosition(stoppedPosition)
					targetSession.playerPosition = rootPosition
					syncErr := targetSession.syncZoneHeroPose()
					if syncErr != nil && r.logger != nil {
						r.logger.Printf(
							"RakNet rooted hero pose sync omitted target=%d: %v",
							plan.TargetObjectID, syncErr,
						)
					}
				} else if r.logger != nil {
					r.logger.Printf(
						"RakNet rooted hero movement stop omitted target=%d: %v",
						plan.TargetObjectID, stopErr,
					)
				}
			}
			targetSession.playerMovementGoal = rootPosition
			stopPackets, stopErr := marshalPlayerMovementCorrection(
				plan.TargetObjectID, rootPosition, raknet.Quaternion{W: 1},
			)
			if stopErr != nil {
				r.registry.mutex.Unlock()
				return nil, fmt.Errorf("enemyRootStopMarshal: %w", stopErr)
			}
			rootStopPackets = append(rootStopPackets, stopPackets...)
			rootAttributes, rootAttributeErr := targetSession.refreshEnemyImmobilizedAttributes(r.now())
			if rootAttributeErr != nil {
				r.registry.mutex.Unlock()
				return nil, fmt.Errorf("enemyRootAttribute: %w", rootAttributeErr)
			}
			rootStopPackets = append(rootStopPackets, rootAttributes...)
			r.registry.sessions[targetSessionKey] = targetSession
		}
		r.registry.mutex.Unlock()
		packets = append(packets, rootStopPackets...)
	}
	if profile.ModifierName == "EntangleModifier" {
		err = peerSession.zone.NPCs().FocusAllies(
			plan.SourceObjectID, plan.TargetObjectID, 20,
		)
		if err != nil {
			return nil, fmt.Errorf("enemyEntangleFocus: %w", err)
		}
	}
	if profile.ModifierName == "SleepModifier" {
		// Native pose corrections must finish before SleepModifier takes
		// animation ownership; otherwise the stop can replace status_sleep.
		packets = append(packets[1:], createPacket)
	}
	if isFistTaunt {
		controlPackets, controlErr := r.admitFistTaunt(sessionKey, generation, run)
		if controlErr != nil {
			cancel()
			r.rollbackCampaignNPCTimedModifier(sessionKey, generation, run)
			return nil, fmt.Errorf("fistTauntControl: %w", controlErr)
		}
		packets = append(packets, controlPackets...)
	}
	if isVerifiedNativeReplacingModifier(profile.ModifierGUID()) {
		admission := campaignAbilityCommandRuntime{
			registry: r.registry, modifierPool: r.modifierPool, logger: r.logger,
		}
		r.registry.mutex.Lock()
		current, isCurrentFound := r.registry.sessions[sessionKey]
		isCurrent = isCurrentFound && current.generation == generation &&
			current.campaignNPCModifiers[run.instanceID] == run
		if !isCurrent {
			r.registry.mutex.Unlock()
			return nil, nil
		}
		replacements, replacementErr := admission.prepareNativeUniqueReplacementsLocked(&current, run)
		if replacementErr != nil {
			r.registry.mutex.Unlock()
			cancel()
			r.rollbackCampaignNPCTimedModifier(sessionKey, generation, run)
			return nil, fmt.Errorf("controlReplacement: %w", replacementErr)
		}
		deletes := admission.commitNativeUniqueReplacementsLocked(sessionKey, &current, replacements)
		r.registry.mutex.Unlock()
		packets = append(deletes, packets...)
	}
	if profile.ModifierName == "CitadelMinionSuicide_Daze" {
		r.registry.mutex.Lock()
		current, isFound := r.registry.sessions[sessionKey]
		if isFound && current.generation == generation && current.deployedObjectID == plan.TargetObjectID &&
			current.campaignNPCModifiers[run.instanceID] == run {
			releaseErr := current.releaseControlledAttackLocked()
			if releaseErr != nil {
				r.logger.Printf("RakNet daze attack release failed target=%d: %v", plan.TargetObjectID, releaseErr)
			}
			r.registry.sessions[sessionKey] = current
		}
		r.registry.mutex.Unlock()
	}
	if profile.MovementSpeedBuff != 0 {
		speedPackets, speedErr := r.refreshScarabDazeMovement(sessionKey, generation, plan.TargetObjectID)
		if speedErr != nil {
			return nil, fmt.Errorf("scarabDazeSpeed: %w", speedErr)
		}
		packets = append(packets, speedPackets...)
	}
	if profile.ModifierName == "NocturnaSpecialHaunt_Snare" {
		// Build 103 chunk 351 attaches the beam to the initiator for the
		// lifetime of the snare, independent of the later lockdown.
		r.registry.mutex.Lock()
		current, isFound := r.registry.sessions[sessionKey]
		if isFound && current.generation == generation && current.campaignNPCModifiers[run.instanceID] == run && run.isActive() {
			beamErr := r.attachModifierEffectLocked(current, run, raknet.AttachedEffectMessage{
				ObjectID: plan.SourceObjectID, SecondaryObjectID: plan.TargetObjectID,
				Asset: util.HashID("shadow_agent_lockdown_effect.ServerEventDef"),
			})
			if beamErr != nil && r.logger != nil {
				r.logger.Printf("Haunt snare beam omitted source=%d target=%d: %v", plan.SourceObjectID, plan.TargetObjectID, beamErr)
			}
		}
		r.registry.mutex.Unlock()
	}
	return packets, nil
}

func (e campaignNPCActionRuntime) attachModifierEffectLocked(member gameplayPeerSession, run *campaignNPCModifierRun, message raknet.AttachedEffectMessage) error {
	effects, err := e.registry.allocateChannelEffectsLocked(member.zone, e.effectPool, []uint32{message.ObjectID})
	if err != nil {
		return fmt.Errorf("modifierEffectAllocate: %w", err)
	}
	message.Slot = effects.Slots()[0].slot + 1
	message.IsForceAttached = true
	packet, err := raknet.MarshalApplication(message)
	if err != nil {
		effects.Retire()
		return fmt.Errorf("modifierEffectMarshal: %w", err)
	}
	err = e.registry.publishChannelEffectsLocked(effects, [][]byte{packet})
	if err != nil {
		effects.Retire()
		return fmt.Errorf("modifierEffectPublish: %w", err)
	}
	run.mu.Lock()
	if run.isReleased {
		effects.Retire()
	} else {
		run.attachedEffects = effects
	}
	run.mu.Unlock()
	return nil
}

func campaignNPCDebuffDescriptor(modifierName string) uint32 {
	normalized := strings.ToLower(strings.TrimSpace(modifierName))
	if normalized == "citadelspecifictwo_tauntmodifier" {
		return 512
	}
	if strings.Contains(normalized, "root") || strings.Contains(normalized, "entangle") {
		return 1
	}
	if strings.Contains(normalized, "slow") || strings.Contains(normalized, "stagnant") || normalized == "chilled" || normalized == "citadelspecialtwo_snare" {
		return 2
	}
	return 0
}

func (r campaignNPCActionRuntime) rollbackCampaignNPCTimedModifier(
	sessionKey string, generation uint64, run *campaignNPCModifierRun,
) {
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation &&
		peerSession.campaignNPCModifiers[run.instanceID] == run
	if isCurrent {
		peerSession.untrackCampaignNPCModifier(run)
		if peerSession.zone != nil && peerSession.zone.Effect() != nil {
			peerSession.zone.Effect().Remove(run.instanceID)
		}
		r.registry.sessions[sessionKey] = peerSession
	}
	r.registry.mutex.Unlock()
	if isCurrent {
		_, _ = run.release(r.modifierPool)
	}
}

// Indefinite cages retire through their source/target lifecycle, not a deadline.
func operativeIndefiniteCancel() {}
