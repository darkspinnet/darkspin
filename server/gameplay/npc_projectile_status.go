package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/zone"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// A status is selected once, at accepted contact, against the struck object.
// Its existing modifier operation runs after the collision lock is released.
type campaignNPCProjectileStatus struct {
	plan           zonenpc.AttackPlan
	timestamp      uint64
	isTimedControl bool
	isSilence      bool
	isFear         bool
}

func isTimedProjectileControl(modifierName string) bool {
	return modifierName == "StalkerShock" || modifierName == "CitadelSpecialTwo_Snare" ||
		modifierName == "CitadelSpecialTwo_StunModifier"
}

func (e campaignNPCProjectileStep) selectStatusLocked(
	current *gameplayPeerSession, plan zonenpc.AttackPlan, isEligible bool,
) *campaignNPCProjectileStatus {
	if !isEligible || plan.Profile.ModifierName == "" {
		return nil
	}
	isTimedControl := isTimedProjectileControl(plan.Profile.ModifierName)
	isSilence := plan.Profile.ModifierName == "NocturnaBasicRanged_SilenceModifier"
	isFear := plan.Profile.ModifierName == "NocturnaSpecialHomerFear"
	target, isFound := current.campaignNPCTarget(current.generation, plan.TargetObjectID)
	if !isFound {
		return nil
	}
	runtime := e.schedule.runtime
	isBlocked, isImmune := runtime.npcStatusRecipientBlockLocked(current, target)
	if isBlocked {
		// Keep the original random stream. A chance-based status that never
		// rolled cannot be reported as a blocked application.
		if isImmune && (isSilence || isFear || isTimedControl && plan.Profile.ModifierChance >= 100) {
			runtime.registry.queueControlImmunityLocked(current, plan.SourceObjectID, plan.TargetObjectID)
		}
		return nil
	}
	if !isTimedControl && !isSilence && !isFear && !isCampaignNPCDamageOverTimeProfile(plan.Profile) {
		return nil
	}
	// Timed control always rolls its chance; damage-over-time profiles with no
	// positive chance apply unconditionally, preserving the existing rules.
	if isTimedControl || (!isSilence && !isFear && plan.Profile.ModifierChance > 0) {
		draw := current.zone.NPCRandom().Float64() * 100
		if draw >= float64(plan.Profile.ModifierChance) {
			return nil
		}
	}
	return &campaignNPCProjectileStatus{
		plan: plan, isTimedControl: isTimedControl, isSilence: isSilence, isFear: isFear,
		timestamp: e.schedule.timestamp + uint64(e.deadline/time.Millisecond),
	}
}

func (e campaignNPCProjectileStatus) apply(schedule campaignNPCProjectileSchedule) ([][]byte, error) {
	if e.isFear {
		packets, err := schedule.runtime.applyCampaignNPCFear(
			schedule.packet, schedule.sessionKey, schedule.generation,
			schedule.source, zone.NPCTarget{ObjectID: e.plan.TargetObjectID}, e.plan.Profile, e.timestamp,
		)
		if err != nil {
			return nil, fmt.Errorf("projectileFear: %w", err)
		}
		return packets, nil
	}
	if e.isSilence {
		packets, err := schedule.runtime.applyCampaignNPCSilence(
			schedule.packet, schedule.sessionKey, schedule.generation, e.plan, e.timestamp,
		)
		if err != nil {
			return nil, fmt.Errorf("projectileSilence: %w", err)
		}
		return packets, nil
	}
	if e.isTimedControl {
		packets, err := schedule.runtime.applyCampaignNPCTimedModifier(
			schedule.packet, schedule.sessionKey, schedule.generation, e.plan, e.timestamp,
		)
		if err != nil {
			return nil, fmt.Errorf("projectileControl: %w", err)
		}
		return packets, nil
	}
	packets, err := schedule.runtime.applyCampaignNPCPoison(
		schedule.packet, schedule.sessionKey, schedule.generation, e.plan, e.timestamp,
	)
	if err != nil {
		return nil, fmt.Errorf("projectileStatus: %w", err)
	}
	return packets, nil
}
