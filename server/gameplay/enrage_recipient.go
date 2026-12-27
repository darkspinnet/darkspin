package gameplay

import (
	"errors"
	"fmt"
	"log"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zonecompanion "github.com/darkspinnet/darkspin/server/zone/companion"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonehero "github.com/darkspinnet/darkspin/server/zone/hero"
)

type pendingEnrage struct {
	sourceObjectID uint32
	targetObjectID uint32
	targetIndex    uint32
	target         game.GameplayCreature
	isCompanion    bool
	payment        *targetedAreaPayment
	cancel         raknet.CancelSchedule
}

func (e campaignAbilityCommandRuntime) releaseEnrageInstance(instanceID uint32) {
	if instanceID == 0 {
		return
	}
	err := e.modifierPool.Release(instanceID)
	if err != nil && e.logger != nil {
		e.logger.Printf("Enrage instance release failed instance=%d: %v", instanceID, err)
	}
}

// Chunks 247 and 50 pay after the wind-up, then validate the recipient.
// The existing buff keeps ticking until its replacement actually lands.
func (e *enrageSchedule) activateLocked(member *gameplayPeerSession) error {
	cast := e.pending
	if member.binding.Mode == game.ModeArena && !member.isArenaCombatActive {
		return nil
	}
	if cast.payment.isPaid || member.isCampaignWindupInterrupted(cast.sourceObjectID, e.creatureIndex, e.runtime.now()) ||
		!member.abilityReleaseSession().IsCurrent(e.releaseReservation) {
		return nil
	}
	packets, err := cast.payment.payAtImpact(e.runtime, member, cast.sourceObjectID, e.creatureIndex)
	if err != nil {
		return fmt.Errorf("enragePayment: %w", err)
	}
	member.queueCampaignPackets(packets)
	e.runtime.registry.sessions[e.sessionKey] = *member
	state := campaignEnrageAdapter(member, e.recipient, true)
	target, isFound := state.EnrageTarget(cast.targetIndex, cast.targetObjectID, cast.isCompanion)
	if !isFound || !target.Character.IsAvailable || target.Character.HitPoints <= 0 || target.ObjectID != cast.targetObjectID {
		return nil
	}
	instanceID, err := e.runtime.modifierPool.Allocate()
	if err != nil {
		return fmt.Errorf("enrageInstance: %w", err)
	}
	run, err := abilityraknet.NewEnrageRun(cast.targetIndex, cast.targetObjectID, cast.isCompanion,
		instanceID, cast.sourceObjectID, cast.target, e.runtime.effectPool)
	if err != nil {
		e.runtime.releaseEnrageInstance(instanceID)
		return fmt.Errorf("enrageRun: %w", err)
	}
	previous := member.enrageRuns[cast.targetObjectID]
	if previous.run != nil {
		run.Replace(previous.run)
		previous.run.Cancel()
		e.runtime.releaseEnrageInstance(previous.run.InstanceID())
	}
	run.SetCancel(cast.cancel)
	e.instanceID, e.run = instanceID, run
	member.enrageRuns[cast.targetObjectID] = enrageTargetRun{run: run, recipient: e.recipient}
	e.runtime.registry.sessions[e.sessionKey] = *member
	return nil
}

type enrageRecipient struct {
	registry   *gameplaySessionRegistry
	userID     uint64
	generation uint64
	companions *zonecompanion.Session
}

// Native Unique admission belongs to each recipient's modifier owner, so
// another allied target keeps its independent Enrage lifetime.
type enrageTargetRun struct {
	run       *abilityraknet.EnrageRun
	recipient *enrageRecipient
}

func (e *enrageSchedule) replaceOtherEnrageLocked(source gameplayPeerSession) gameplayPeerSession {
	for _, member := range e.runtime.registry.sessions {
		if e.replaceMemberEnrage(source, member) {
			return member
		}
	}
	for _, retained := range e.runtime.registry.retainedSessions {
		if e.replaceMemberEnrage(source, retained.peerSession) {
			return retained.peerSession
		}
	}
	return gameplayPeerSession{}
}

func (e *enrageSchedule) replaceMemberEnrage(source, member gameplayPeerSession) bool {
	if member.zone != source.zone || member.binding.GameID != source.binding.GameID ||
		member.binding.UserID == source.binding.UserID {
		return false
	}
	previous := member.enrageRuns[e.run.TargetObjectID()]
	return e.run.Replace(previous.run)
}

type sharedEnrageState struct {
	source           *gameplayPeerSession
	recipient        *enrageRecipient
	isRegistryLocked bool
}

type enrageMember struct {
	state      sharedEnrageState
	session    gameplayPeerSession
	sessionKey string
	retained   *gameplayRetainedSession
}

func campaignEnrageAdapter(source *gameplayPeerSession, recipient *enrageRecipient, isRegistryLocked bool) abilityraknet.EnrageState {
	if recipient == nil {
		return campaignEnrageState{session: source}
	}
	return sharedEnrageState{source: source, recipient: recipient, isRegistryLocked: isRegistryLocked}
}

// Resolve the live or retained recipient on every operation; endpoint changes
// must not redirect a buff, and a replacement generation must not inherit it.
func (e sharedEnrageState) open() (enrageMember, bool) {
	registry := e.recipient.registry
	if !e.isRegistryLocked {
		registry.mutex.Lock()
	}
	for sessionKey, member := range registry.sessions {
		if member.binding.UserID == e.recipient.userID && member.generation == e.recipient.generation &&
			member.binding.GameID == e.source.binding.GameID && member.zone == e.source.zone {
			return enrageMember{state: e, session: member, sessionKey: sessionKey}, true
		}
	}
	key := gameplayMemberKey{gameID: e.source.binding.GameID, userID: e.recipient.userID}
	retained := registry.retainedSessions[key]
	if retained != nil && retained.peerSession.generation == e.recipient.generation && retained.peerSession.zone == e.source.zone {
		return enrageMember{state: e, session: retained.peerSession, retained: retained}, true
	}
	if !e.isRegistryLocked {
		registry.mutex.Unlock()
	}
	return enrageMember{}, false
}

func (e *enrageMember) enrageState() campaignEnrageState {
	return campaignEnrageState{session: &e.session, companions: e.state.recipient.companions}
}

func (e *enrageMember) close() {
	if e.retained != nil {
		e.retained.peerSession = e.session
	} else {
		e.state.recipient.registry.sessions[e.sessionKey] = e.session
	}
	if !e.state.isRegistryLocked {
		e.state.recipient.registry.mutex.Unlock()
	}
}

func (e sharedEnrageState) EnrageTarget(index, objectID uint32, isCompanion bool) (abilityraknet.EnrageTarget, bool) {
	member, isFound := e.open()
	if !isFound {
		return abilityraknet.EnrageTarget{}, false
	}
	defer member.close()
	return member.enrageState().EnrageTarget(index, objectID, isCompanion)
}

func (e sharedEnrageState) ApplyEnrage(index, objectID uint32, isCompanion bool, damageBonus, hitPoint float32) error {
	member, isFound := e.open()
	if !isFound {
		return errors.New("Enrage recipient unavailable")
	}
	defer member.close()
	err := member.enrageState().ApplyEnrage(index, objectID, isCompanion, damageBonus, hitPoint)
	if err != nil {
		return fmt.Errorf("recipientApply: %w", err)
	}
	return nil
}

func (e sharedEnrageState) ApplyEnrageHeroHealing(index uint32, damageBonus, previousHitPoint, hitPoint, requestedAmount float32) error {
	member, isFound := e.open()
	if !isFound {
		return errors.New("Enrage recipient unavailable")
	}
	defer member.close()
	err := member.enrageState().ApplyEnrageHeroHealing(index, damageBonus, previousHitPoint, hitPoint, requestedAmount)
	if err != nil {
		return fmt.Errorf("enrageRecipientHeal: %w", err)
	}
	return nil
}

func (e campaignEnrageState) ApplyEnrageHeroHealing(index uint32, damageBonus, previousHitPoint, hitPoint, requestedAmount float32) error {
	if e.session == nil || index >= uint32(len(e.session.binding.Creatures)) {
		return errors.New("Enrage hero unavailable")
	}
	profile := &e.session.binding.Creatures[index].DamageProfile
	previousDamage := profile.DirectAttackDamage
	profile.DirectAttackDamage += damageBonus
	packets, err := e.session.commitHeroHealing(index, previousHitPoint, hitPoint, requestedAmount)
	if err != nil {
		profile.DirectAttackDamage = previousDamage
		return fmt.Errorf("enrageHeroHeal: %w", err)
	}
	e.session.queueCampaignPackets(packets)
	return nil
}

func (e sharedEnrageState) RemoveEnrage(index, objectID uint32, isCompanion bool, damageBonus float32) error {
	member, isFound := e.open()
	if !isFound {
		return nil
	}
	defer member.close()
	err := member.enrageState().RemoveEnrage(index, objectID, isCompanion, damageBonus)
	if err != nil {
		return fmt.Errorf("recipientRemove: %w", err)
	}
	return nil
}

func (e sharedEnrageState) ApplyEnrageModifier(index, objectID uint32, isCompanion bool, instanceID, previousID uint32, damageBonus, hitPoint float32) error {
	member, isFound := e.open()
	if !isFound {
		return errors.New("Enrage recipient unavailable")
	}
	defer member.close()
	err := member.enrageState().ApplyEnrageModifier(index, objectID, isCompanion, instanceID, previousID, damageBonus, hitPoint)
	if err != nil {
		return fmt.Errorf("recipientModifier: %w", err)
	}
	return nil
}

func (e sharedEnrageState) RemoveEnrageModifier(index, objectID uint32, isCompanion bool, instanceID uint32, damageBonus float32) error {
	member, isFound := e.open()
	if !isFound {
		return nil
	}
	defer member.close()
	err := member.enrageState().RemoveEnrageModifier(index, objectID, isCompanion, instanceID, damageBonus)
	if err != nil {
		return fmt.Errorf("recipientModifierRemove: %w", err)
	}
	return nil
}

func (e campaignAbilityCommandRuntime) enrageRecipientLocked(source gameplayPeerSession, objectID uint32) (gameplayPeerSession, uint32, bool, *enrageRecipient, bool) {
	companions := e.enrageCompanionsLocked(source)
	for _, member := range e.registry.sessions {
		if member.zone != source.zone || member.squad == nil || member.isZoneTerminal() ||
			!isPassiveAuraRecipient(member, source) {
			continue
		}
		index := member.deployedCreatureIndex
		isCompanion := false
		isTargetFound := false
		for candidateIndex := uint32(0); candidateIndex < uint32(len(member.binding.Creatures)); candidateIndex++ {
			if zonehero.ObjectID(member.binding.Slot, candidateIndex) != objectID {
				continue
			}
			character, isCharacterFound := member.squad.Character(candidateIndex)
			isTargetFound = isCharacterFound && character.IsAvailable && character.HitPoints > 0
			index = candidateIndex
			break
		}
		if !isTargetFound && companions != nil {
			actor, isActorFound := companions.Snapshot(objectID)
			isCompanion = isActorFound && actor.UserID == member.binding.UserID && actor.PeerGeneration == member.generation && actor.HitPoint > 0
			isTargetFound = isCompanion
		}
		if !isTargetFound || index >= uint32(len(member.binding.Creatures)) {
			continue
		}
		var recipient *enrageRecipient
		if member.binding.UserID != source.binding.UserID || isCompanion && source.binding.Mode == game.ModeArena {
			recipient = &enrageRecipient{registry: e.registry, userID: member.binding.UserID, generation: member.generation}
			if isCompanion {
				recipient.companions = companions
			}
		}
		return member, index, isCompanion, recipient, true
	}
	return gameplayPeerSession{}, 0, false, nil, false
}

func (e campaignAbilityCommandRuntime) enrageCompanionsLocked(source gameplayPeerSession) *zonecompanion.Session {
	if source.binding.Mode == game.ModeArena {
		match := e.registry.arenaMatches[source.binding.GameID]
		if match != nil && match.isCombatActive && match.abilityWorld != nil {
			return match.abilityWorld.companion
		}
		return nil
	}
	return (campaignEnrageState{session: &source}).companionSession()
}

// Build-103 CastEnrage uses the instant-target template's ten-unit friendly
// search around the stored point, then falls back to the caster.
func (e campaignAbilityCommandRuntime) nearestEnrageTargetLocked(source gameplayPeerSession, position game.Vec3) uint32 {
	if !zonegeometry.IsFinite(position) {
		return source.deployedObjectID
	}
	selectedID := source.deployedObjectID
	minimumDistance := float32(10)
	actors := e.enrageCompanionsLocked(source).Snapshots()
	for _, member := range e.registry.sessions {
		if member.zone != source.zone || member.isZoneTerminal() || !isPassiveAuraRecipient(member, source) {
			continue
		}
		if member.deployedHitPoint() > 0 {
			distance := game.Vec3(member.playerPosition).Sub(position).Length()
			if distance < minimumDistance || distance == minimumDistance && member.deployedObjectID < selectedID {
				selectedID, minimumDistance = member.deployedObjectID, distance
			}
		}
		for _, actor := range actors {
			if actor.UserID != member.binding.UserID || actor.PeerGeneration != member.generation || actor.HitPoint <= 0 {
				continue
			}
			distance := actor.Position.Sub(position).Length()
			if distance < minimumDistance || distance == minimumDistance && actor.ObjectID < selectedID {
				selectedID, minimumDistance = actor.ObjectID, distance
			}
		}
	}
	return selectedID
}

func (e *gameplayPeerSession) retireSharedEnrage(isRegistryLocked bool) {
	for objectID, targetRun := range e.enrageRuns {
		if targetRun.recipient == nil {
			continue
		}
		e.retireSharedEnrageTarget(targetRun, isRegistryLocked)
		targetRun.recipient = nil
		e.enrageRuns[objectID] = targetRun
	}
}

func (e *gameplayPeerSession) retireSharedEnrageTarget(targetRun enrageTargetRun, isRegistryLocked bool) {
	registry := targetRun.recipient.registry
	packets, err := targetRun.run.Expire(campaignEnrageAdapter(e, targetRun.recipient, isRegistryLocked))
	if err != nil {
		targetRun.run.ReleaseEffect()
		log.Printf("RakNet shared Enrage cleanup user=%d: %v", e.binding.UserID, err)
	}
	if !isRegistryLocked {
		registry.mutex.Lock()
	}
	for sessionKey, member := range registry.sessions {
		if member.binding.GameID != e.binding.GameID || member.zone != e.zone {
			continue
		}
		if member.binding.UserID == e.binding.UserID {
			e.queueCampaignPackets(packets)
			continue
		}
		member.queueCampaignPackets(packets)
		registry.sessions[sessionKey] = member
	}
	if !isRegistryLocked {
		registry.mutex.Unlock()
	}
}
