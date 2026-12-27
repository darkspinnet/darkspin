package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
)

func (e gameplayPendingRuntime) syncHeroPassiveAttachmentsLocked(observerKey string, observer *gameplayPeerSession, now time.Time) error {
	if observer.zone == nil && observer.binding.Mode != game.ModeArena {
		return nil
	}
	if e.isHeroPassivePresentationActive(*observer) {
		err := observer.observeTargetLockArrival(now)
		if err != nil {
			return fmt.Errorf("targetLockArrival: %w", err)
		}
	}
	e.registry.sessions[observerKey] = *observer
	for sessionKey, source := range e.registry.sessions {
		if !samePassivePresentationRealm(source, *observer) {
			continue
		}
		isActive := e.isHeroPassivePresentationActive(source)
		err := e.syncRampantGrowthAuraLocked(sessionKey, source, now, isActive)
		if err != nil {
			return fmt.Errorf("rampantCasterAura: %w", err)
		}
		source = e.registry.sessions[sessionKey]
		err = e.syncTargetLockGlowLocked(sessionKey, source, now, isActive)
		if err != nil {
			return fmt.Errorf("targetLockCasterGlow: %w", err)
		}
		source = e.registry.sessions[sessionKey]
		err = e.syncTargetLockScannerLocked(sessionKey, source, now, isActive)
		if err != nil {
			return fmt.Errorf("targetLockScanner: %w", err)
		}
		source = e.registry.sessions[sessionKey]
		err = e.syncFireRavagerGlowLocked(sessionKey, source, now, isActive)
		if err != nil {
			return fmt.Errorf("fireRavagerCasterGlow: %w", err)
		}
		source = e.registry.sessions[sessionKey]
		err = e.syncThornBarkAuraLocked(sessionKey, source, now, isActive)
		if err != nil {
			return fmt.Errorf("thornBarkCasterAura: %w", err)
		}
		source = e.registry.sessions[sessionKey]
		err = e.syncGraspingDeadAuraLocked(sessionKey, source, now, isActive)
		if err != nil {
			return fmt.Errorf("graspingDeadCasterAura: %w", err)
		}
	}
	if observer.binding.Mode == game.ModeArena {
		err := e.registry.syncArenaPetTeamColorsLocked(observer.binding.GameID)
		if err != nil {
			return fmt.Errorf("arenaPetTeams: %w", err)
		}
	}
	*observer = e.registry.sessions[observerKey]
	return nil
}

func (e gameplayPendingRuntime) syncGraspingDeadAuraLocked(sessionKey string, source gameplayPeerSession,
	now time.Time, isActive bool,
) error {
	passiveID := util.HashID("GraspingDead")
	isAuraActive := isActive && source.deployedCreatureIndex < uint32(len(source.binding.Creatures)) &&
		(source.binding.Creatures[source.deployedCreatureIndex].PassiveAbility == passiveID || source.hasBorrowedPassive(passiveID, now))
	if !isAuraActive {
		if source.graspingDeadAura != nil {
			source.graspingDeadAura.Retire()
			source.graspingDeadAura = nil
			e.registry.sessions[sessionKey] = source
		}
		return nil
	}
	if source.graspingDeadAura != nil {
		return nil
	}
	effects, err := e.publishHeroPassiveAttachmentsLocked(source, "snare_aura_effect.ServerEventDef")
	if err != nil {
		return fmt.Errorf("graspingDeadAttachment: %w", err)
	}
	source = e.registry.sessions[sessionKey]
	source.graspingDeadAura = effects
	e.registry.sessions[sessionKey] = source
	return nil
}

func (e gameplayPendingRuntime) syncThornBarkAuraLocked(sessionKey string, source gameplayPeerSession, now time.Time, isActive bool) error {
	isThornBarkActive := isActive && source.thornBarkReflectionFraction(now) > 0
	if source.thornBarkAura != nil {
		slots := source.thornBarkAura.Slots()
		if isThornBarkActive && len(slots) == 1 && slots[0].objectID == source.deployedObjectID {
			return nil
		}
		source.thornBarkAura.Retire()
		source.thornBarkAura = nil
		e.registry.sessions[sessionKey] = source
	}
	if !isThornBarkActive {
		return nil
	}
	effects, err := e.publishHeroPassiveAttachmentsLocked(source, "ScaldronBasicThorno_ThornsPassive.ServerEventDef")
	if err != nil {
		return fmt.Errorf("thornBarkAttachment: %w", err)
	}
	source = e.registry.sessions[sessionKey]
	source.thornBarkAura = effects
	e.registry.sessions[sessionKey] = source
	return nil
}

func (e gameplayPendingRuntime) syncFireRavagerGlowLocked(sessionKey string, source gameplayPeerSession, now time.Time, isActive bool) error {
	isCurrent := source.isFireRavagerCounterActive(now)
	if !isCurrent && source.fireRavagerPassive.grant != (fireRavagerGrant{}) {
		source.fireRavagerPassive = fireRavagerPassiveState{}
		e.registry.sessions[sessionKey] = source
	}
	isCharged := isActive && isCurrent && source.fireRavagerPassive.isChargeLit
	if !isCharged {
		if source.fireRavagerGlow != nil {
			source.retireFireRavagerGlow()
			e.registry.sessions[sessionKey] = source
		}
		return nil
	}
	if source.fireRavagerGlow != nil {
		return nil
	}
	effects, err := e.publishHeroPassiveAttachmentsLocked(source, fireRavagerChargedEffect)
	if err != nil {
		return fmt.Errorf("fireRavagerAttachment: %w", err)
	}
	source = e.registry.sessions[sessionKey]
	source.fireRavagerGlow = effects
	e.registry.sessions[sessionKey] = source
	return nil
}

func (e gameplayPendingRuntime) syncRampantGrowthAuraLocked(sessionKey string, source gameplayPeerSession, now time.Time, isActive bool) error {
	passiveID := util.HashID("RampantGrowth")
	isRampantGrowthActive := isActive && source.deployedCreatureIndex < uint32(len(source.binding.Creatures)) &&
		(source.binding.Creatures[source.deployedCreatureIndex].PassiveAbility == passiveID || source.hasBorrowedPassive(passiveID, now))
	if source.rampantGrowthAura != nil {
		slots := source.rampantGrowthAura.Slots()
		if isRampantGrowthActive && len(slots) == 1 && slots[0].objectID == source.deployedObjectID {
			return nil
		}
		source.rampantGrowthAura.Retire()
		source.rampantGrowthAura = nil
		e.registry.sessions[sessionKey] = source
	}
	if !isRampantGrowthActive {
		return nil
	}
	effects, err := e.publishHeroPassiveAttachmentsLocked(source, "debuff_increase_aura_effect.ServerEventDef")
	if err != nil {
		return fmt.Errorf("rampantAttachment: %w", err)
	}
	source = e.registry.sessions[sessionKey]
	source.rampantGrowthAura = effects
	e.registry.sessions[sessionKey] = source
	return nil
}

func (e gameplayPendingRuntime) syncTargetLockGlowLocked(sessionKey string, source gameplayPeerSession, now time.Time, isActive bool) error {
	isFull := isActive && source.missileTargetingStacks(source.deployedCreatureIndex, now) == missileTargetingMaximumStack
	if !isFull {
		if source.targetLockGlow != nil {
			source.retireTargetLockGlow()
			e.registry.sessions[sessionKey] = source
		}
		return nil
	}
	if source.targetLockGlow != nil {
		return nil
	}
	effects, err := e.publishHeroPassiveAttachmentsLocked(source,
		"cyber_missileTempest_weaponGlow.ServerEventDef", "cyber_missileTempest_eyeGlow.ServerEventDef")
	if err != nil {
		return fmt.Errorf("targetLockAttachment: %w", err)
	}
	source = e.registry.sessions[sessionKey]
	source.targetLockGlow = effects
	e.registry.sessions[sessionKey] = source
	return nil
}

func (e gameplayPendingRuntime) syncTargetLockScannerLocked(sessionKey string, source gameplayPeerSession,
	now time.Time, isActive bool,
) error {
	// The installed passive adds the scanner when its first lock stack arrives.
	isScannerActive := isActive &&
		source.missileTargetingStacks(source.deployedCreatureIndex, now) > 0
	if !isScannerActive {
		if source.targetLockScanner != nil {
			source.targetLockScanner.Retire()
			source.targetLockScanner = nil
			e.registry.sessions[sessionKey] = source
		}
		return nil
	}
	if source.targetLockScanner != nil {
		return nil
	}
	effects, err := e.publishHeroPassiveAttachmentsLocked(source, missileTargetingEffectName)
	if err != nil {
		return fmt.Errorf("scannerAttachment: %w", err)
	}
	source = e.registry.sessions[sessionKey]
	source.targetLockScanner = effects
	e.registry.sessions[sessionKey] = source
	return nil
}

func (e gameplayPendingRuntime) publishHeroPassiveAttachmentsLocked(source gameplayPeerSession, assets ...string) (*channelEffects, error) {
	pool := e.damage.effectPool
	if source.binding.Mode == game.ModeArena && source.arenaEffectPool != nil {
		pool = source.arenaEffectPool
	}
	objectIDs := make([]uint32, len(assets))
	for index := range objectIDs {
		objectIDs[index] = source.deployedObjectID
	}
	effects, err := e.registry.allocateAbilityChannelEffectsLocked(source, pool, objectIDs)
	if errors.Is(err, errChannelAttachmentCapacity) {
		// Defer the visual until existing held slots finish retiring.
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("passiveAttachmentSlots: %w", err)
	}
	packets := make([][]byte, 0, len(assets))
	for index, attachment := range effects.Slots() {
		packet, marshalErr := raknet.MarshalApplication(raknet.AttachedEffectMessage{
			Slot: attachment.slot + 1, ObjectID: attachment.objectID, IsForceAttached: true, Asset: util.HashID(assets[index]),
		})
		if marshalErr != nil {
			effects.Retire()
			return nil, fmt.Errorf("passiveEffect[%d]: %w", index, marshalErr)
		}
		packets = append(packets, packet)
	}
	err = e.registry.publishChannelEffectsLocked(effects, packets)
	if err != nil {
		effects.Retire()
		return nil, fmt.Errorf("passiveAttachmentPublish: %w", err)
	}
	return effects, nil
}
