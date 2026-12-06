package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/zone"
	barrierraknet "github.com/darkspinnet/darkspin/server/zone/barrier/raknet103"
	zoneboss "github.com/darkspinnet/darkspin/server/zone/boss"
	bossraknet "github.com/darkspinnet/darkspin/server/zone/boss/raknet103"
	zonecallback "github.com/darkspinnet/darkspin/server/zone/callback"
	zonehorde "github.com/darkspinnet/darkspin/server/zone/horde"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
	zoneunlock "github.com/darkspinnet/darkspin/server/zone/unlock"
	unlockraknet "github.com/darkspinnet/darkspin/server/zone/unlock/raknet103"
)

// Shared by movement and stationary polling; callers hold the session registry.
func (e campaignEncounterRuntime) acceptTriggerPublicationsLocked(
	packet raknet.Packet, peerSession *gameplayPeerSession, result campaignEncounterAdvance,
	now time.Time,
) (campaignEncounterAdvance, error) {
	for _, publication := range result.publications {
		if zonehorde.IsTrigger(publication) && !peerSession.zone.IsHordeTriggerEnabled(publication) {
			// Consume the trigger without spawning actors or closing barriers.
			// Disabling only the agent left an orphan opening wave on early runs.
			err := peerSession.zone.AcceptPublication(publication)
			if err != nil {
				return result, fmt.Errorf("hordeDisabledAccept: %w", err)
			}
			continue
		}
		if publication.IsDwellComplete && zoneboss.IsNamedCallback(publication.CallbackName) {
			if publication.CallbackName == zoneboss.GenericCallback {
				// The named-boss operation owns its transactional admission.
				continue
			}
			if peerSession.zone.Boss().IsDormant() {
				plan, err := peerSession.zone.PlanBossFromTrigger(publication,
					peerSession.binding.GameID, peerSession.binding.ChainLevelIndex)
				if err != nil {
					return result, fmt.Errorf("tutorialTriggerPlan: %w", err)
				}
				plan.Publication.CallbackName = publication.CallbackName
				err = e.startTutorialActivationLocked(peerSession, plan, false)
				if err != nil {
					return result, fmt.Errorf("tutorialTriggerStart: %w", err)
				}
			}
			err := peerSession.zone.AcceptPublication(publication)
			if err != nil {
				return result, fmt.Errorf("tutorialTriggerAccept: %w", err)
			}
			continue
		}
		if zonehorde.IsTrigger(publication) &&
			peerSession.zone.Horde().IsAdmitted(publication.MarkerSetName) {
			// Consume re-entry publications while the original encounter owns
			// its actors and barriers, including the delay between waves.
			acceptErr := peerSession.zone.AcceptPublication(publication)
			if acceptErr != nil {
				return result, fmt.Errorf(
					"moveCampaignAdmittedHordeAccept: %w", acceptErr,
				)
			}
			continue
		}
		if zonecallback.IsClientOnly(publication.CallbackName) &&
			publication.EventName == "" {
			if publication.CallbackName == zonecallback.OverdriveClient {
				peerSession.isClientBossBoundaryPending = true
			}
			acceptErr := peerSession.zone.AcceptPublication(publication)
			if acceptErr != nil {
				return result, fmt.Errorf(
					"moveCampaignClientCallbackAccept: %w", acceptErr,
				)
			}
			continue
		}
		encounterPlan, planErr := peerSession.zone.PlanInitialEncounter(
			publication, peerSession.binding.GameID,
			peerSession.binding.ChainLevelIndex,
		)
		if planErr != nil {
			return result, fmt.Errorf("moveCampaignEncounterPlan: %w", planErr)
		}
		if len(encounterPlan.Boss) == 1 && zoneboss.IsFinalBossNoun(encounterPlan.Boss[0].NounName) {
			plans := encounterPlan.Boss
			err := peerSession.zone.ArmBossEncounter(publication, peerSession.deployedObjectID, plans)
			if err != nil {
				return result, fmt.Errorf("destructorArm: %w", err)
			}
			plans, err = peerSession.zone.AdmitBossPlans(peerSession.deployedObjectID, plans)
			if err != nil {
				return result, fmt.Errorf("destructorAdmit: %w", err)
			}
			packets, err := npcraknet.TargetedSpawns(plans, peerSession.deployedObjectID)
			if err != nil {
				return result, fmt.Errorf("destructorSpawn: %w", err)
			}
			if !isCampaignBossIntroDelayed(plans[0]) {
				activePacket, activeErr := bossraknet.Active(plans[0].ObjectID, true)
				if activeErr != nil {
					return result, fmt.Errorf("destructorActive: %w", activeErr)
				}
				packets = append(packets, activePacket)
			}
			result.namedBossPlans = append(result.namedBossPlans, plans...)
			result.namedBossPackets = append(result.namedBossPackets, packets...)
			continue
		}
		abilityCount, isAbilityCountFound := peerSession.zone.AbilityCount(
			zoneResultMember(*peerSession),
		)
		if zoneunlock.IsRandomPublication(publication) {
			unlockKey := ""
			unlockErr := peerSession.zone.CanAcceptPublication(publication)
			if unlockErr != nil {
				return result, fmt.Errorf("randomPartyCheck: %w", unlockErr)
			}
			if e.hasPartyAbilityUnlockLocked(*peerSession, zoneunlock.InitialAbilityBoundary) {
				unlockKey, unlockErr = e.startPartyAbilityUnlockLocked(*peerSession,
					publication, zonecallback.RandomUnlock)
				if unlockErr != nil {
					return result, fmt.Errorf("randomPartySchedule: %w", unlockErr)
				}
			}
			unlockErr = peerSession.zone.AcceptPublication(publication)
			if unlockErr != nil {
				cancelPartyAbilityUnlock(peerSession.zone, unlockKey)
				return result, fmt.Errorf("moveCampaignRandomUnlockAccept: %w", unlockErr)
			}
			continue
		}
		if zoneunlock.IsSupportPublication(publication) {
			unlockKey := ""
			unlockErr := peerSession.zone.CanAcceptPublication(publication)
			if unlockErr != nil {
				return result, fmt.Errorf("moveCampaignSupportUnlockCheck: %w", unlockErr)
			}
			if len(encounterPlan.Boss) == 0 &&
				e.hasPartyAbilityUnlockLocked(*peerSession, zoneunlock.FullAbilityBoundary) {
				unlockKey, unlockErr = e.startPartyAbilityUnlockLocked(*peerSession,
					publication, zonecallback.SupportUnlock)
				if unlockErr != nil {
					return result, fmt.Errorf("supportPartySchedule: %w", unlockErr)
				}
			}
			// The initial 1-1 final-arena trigger owns both the support
			// presentation and Illust's encounter. Let ArmBossEncounter accept
			// that shared publication so the support route cannot consume it
			// before boss planning.
			if len(encounterPlan.Boss) == 0 {
				unlockErr = peerSession.zone.AcceptPublication(publication)
				if unlockErr != nil {
					cancelPartyAbilityUnlock(peerSession.zone, unlockKey)
					return result, fmt.Errorf("moveCampaignSupportUnlockAccept: %w", unlockErr)
				}
			}
			if len(encounterPlan.Boss) == 0 {
				continue
			}
		}
		if encounterPlan.IsBossDeferred {
			if isAbilityCountFound &&
				abilityCount == zoneunlock.RandomAbilityBoundary {
				unlockPacket, marshalErr := unlockraknet.AbilityCount(
					peerSession.binding.Slot,
					zoneunlock.FullAbilityBoundary,
				)
				if marshalErr != nil {
					return result, fmt.Errorf(
						"moveCampaignBossAbilityMarshal: %w", marshalErr,
					)
				}
				isRaised := peerSession.zone.RaiseAbilityCount(
					zoneResultMember(*peerSession),
					zoneunlock.FullAbilityBoundary,
				)
				if isRaised {
					result.unlockPackets = append(
						result.unlockPackets, unlockPacket,
					)
					e.logger.Printf(
						"RakNet campaign squad ability unlocked at deferred boss arena for user=%d",
						peerSession.binding.UserID,
					)
				}
			}
			if result.supportUnlockRun != nil {
				result.supportUnlockRun.Stop()
				result.supportUnlockRun = nil
			}
			continue
		}
		plannedHorde := encounterPlan.Horde
		if len(plannedHorde) == 0 {
			plannedBoss := encounterPlan.Boss
			if len(plannedBoss) == 0 {
				continue
			}
			plannedBossPackets, marshalErr := npcraknet.TargetedSpawns(
				plannedBoss[1:], peerSession.deployedObjectID,
			)
			if marshalErr != nil {
				return result, fmt.Errorf("moveCampaignBossMarshal: %w", marshalErr)
			}
			activePacket, marshalErr := bossraknet.AddPhase()
			if marshalErr != nil {
				return result, fmt.Errorf("moveCampaignBossStateMarshal: %w", marshalErr)
			}
			bossErr := peerSession.zone.ArmBossEncounter(
				publication, peerSession.deployedObjectID, plannedBoss,
			)
			if bossErr != nil {
				if result.supportUnlockRun != nil {
					result.supportUnlockRun.Stop()
					result.supportUnlockRun = nil
				}
				if errors.Is(bossErr, zoneboss.ErrHordeActive) {
					continue
				}
				return result, fmt.Errorf("moveCampaignBossArm: %w", bossErr)
			}
			if result.supportUnlockRun != nil {
				installErr := peerSession.campaignUnlockPresentationSession().
					InstallSupport(result.supportUnlockRun)
				if installErr != nil {
					result.supportUnlockRun.Stop()
					return result, fmt.Errorf(
						"moveCampaignBossSupportInstall: %w", installErr,
					)
				}
				result.supportUnlockPublication = publication
			}
			result.bossPlans = plannedBoss
			result.bossPackets = append(plannedBossPackets, activePacket)
			result.bossPublication = publication
			if e.logger != nil {
				e.logger.Printf(
					"Campaign boss admission stage=planned level=%q marker_set=%q trigger=%d leader=%q actors=%d source=initial",
					peerSession.binding.Level, publication.MarkerSetName,
					publication.TriggerMarkerID, plannedBoss[0].NounName,
					len(plannedBoss),
				)
			}
			continue
		}
		if zoneunlock.IsTutorialActivationCallback(publication.CallbackName) {
			activationErr := e.startTutorialActivationLocked(peerSession,
				zone.NamedBossPlan{Publication: publication, Actors: plannedHorde}, true)
			if activationErr != nil {
				return result, fmt.Errorf("hordeActivation: %w", activationErr)
			}
			continue
		}
		barrierPlans := peerSession.zone.HordeBarrierPlans(publication.MarkerSetName)
		barrierPackets := make([][]byte, 0)
		if len(barrierPlans) != 0 {
			var marshalErr error
			barrierPackets, marshalErr = barrierraknet.Create(barrierPlans)
			if marshalErr != nil {
				return result, fmt.Errorf("moveCampaignHordeBarrierMarshal: %w", marshalErr)
			}
		}
		hordeStatePacket, stateErr := raknet.MarshalApplication(raknet.DirectorStateMessage{
			IsHordeSpawned: true, IsHordeSpawnedPresent: true,
		})
		if stateErr != nil {
			return result, fmt.Errorf("hordeState: %w", stateErr)
		}
		alertPacket, alertErr := marshalCampaignHordeAlert(tutorialHordeIncomingClientEventID)
		if alertErr != nil {
			return result, fmt.Errorf("hordeIncoming: %w", alertErr)
		}
		if len(barrierPlans) > 0 {
			advanceErr := e.advanceHordeParticipantsLocked(peerSession, now)
			if advanceErr != nil {
				return result, fmt.Errorf("hordeEntryAdvance: %w", advanceErr)
			}
			result.current = game.Vec3(peerSession.playerPosition)
		}
		plannedHorde, hordeErr := peerSession.zone.AdmitFirstHordePlans(
			publication, peerSession.deployedObjectID, plannedHorde,
		)
		if hordeErr != nil {
			if errors.Is(hordeErr, zone.ErrHordeDeferred) {
				continue
			}
			return result, fmt.Errorf("moveCampaignHordeAdmit: %w", hordeErr)
		}
		plannedPackets, marshalErr := npcraknet.TargetedSpawns(plannedHorde, peerSession.deployedObjectID)
		if marshalErr != nil {
			return result, fmt.Errorf("moveCampaignHordeMarshal: %w", marshalErr)
		}
		plannedPackets = append(barrierPackets, plannedPackets...)
		plannedPackets = append(plannedPackets, hordeStatePacket)
		plannedPackets = append([][]byte{alertPacket}, plannedPackets...)
		result.hordePlans = append(result.hordePlans, plannedHorde...)
		result.hordePackets = append(result.hordePackets, plannedPackets...)
	}

	return result, nil
}

// Trigger polling samples retained movement without consuming it. Commit that
// elapsed travel while the fence is still open, so activating its collider
// cannot invalidate an older movement origin behind the arriving hero.
func (e campaignEncounterRuntime) advanceHordeParticipantsLocked(
	caller *gameplayPeerSession, now time.Time,
) error {
	for sessionKey, member := range e.registry.sessions {
		isCaller := member.binding.UserID == caller.binding.UserID &&
			member.generation == caller.generation
		if isCaller {
			member = *caller
		}
		if member.zone != caller.zone || !isCampaignTriggerParticipant(member) ||
			member.playerMotion == nil {
			continue
		}
		err := member.advancePlayerPosition(now, raknet.Vector3{})
		if err != nil {
			return fmt.Errorf("hordeMemberAdvance: %w", err)
		}
		err = member.syncZoneHeroPose()
		if err != nil {
			return fmt.Errorf("hordeMemberPose: %w", err)
		}
		e.registry.sessions[sessionKey] = member
		if isCaller {
			*caller = member
		}
	}
	return nil
}
