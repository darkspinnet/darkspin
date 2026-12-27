package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
)

const fireRavagerChargedEffect = "el_fireravager_passive_blinking_light.ServerEventDef"

type fireRavagerStunCast struct {
	startedAt time.Time
	isArmed   bool
	targets   map[uint32]bool
}

type fireRavagerUse struct {
	startedAt time.Time
	isBasic   bool
}

type fireRavagerGrant struct {
	linkID         uint32
	overdriveStart time.Time
}

type fireRavagerPassiveState struct {
	grant             fireRavagerGrant
	useCount          uint32
	isReady           bool
	isOverdrive       bool
	counterStackCount uint32
	counterRank       uint32
	isChargeLit       bool
	uses              map[uint64]fireRavagerUse
	casts             map[uint64]*fireRavagerStunCast
}

func (e *fireRavagerPassiveState) addCounterStack(rank, threshold uint32) {
	if e.counterStackCount == 0 {
		e.counterRank = rank
	}
	e.counterStackCount++
	e.isChargeLit = e.counterStackCount >= threshold
}

func (e *gameplayPeerSession) clearFireRavagerCounter() {
	e.fireRavagerPassive.counterStackCount = 0
	e.fireRavagerPassive.counterRank = 0
	e.fireRavagerPassive.isChargeLit = false
	e.retireFireRavagerGlow()
}

// Chunk 417 re-requests squad passives after Overdrive. A fresh grant
// must not inherit charged hits or activation records from the previous one.
func (e gameplayPeerSession) fireRavagerGrantAt(at time.Time) (fireRavagerGrant, bool) {
	if e.deployedCreatureIndex >= uint32(len(e.binding.Creatures)) {
		return fireRavagerGrant{}, false
	}
	id := util.HashID("FireRavagerPassive")
	if e.binding.Creatures[e.deployedCreatureIndex].PassiveAbility == id {
		return fireRavagerGrant{}, true
	}
	if e.binding.Mode != game.ModeChain || !e.hasBorrowedPassive(id, at) {
		return fireRavagerGrant{}, false
	}
	if e.isOverdriveActiveAt(at) {
		return fireRavagerGrant{overdriveStart: e.overdriveStartsAt}, true
	}
	link := e.activeSoulLink(at)
	if link == nil {
		return fireRavagerGrant{}, false
	}
	return fireRavagerGrant{linkID: link.instanceID}, true
}

func (e gameplayPeerSession) isFireRavagerCounterActive(at time.Time) bool {
	grant, isActive := e.fireRavagerGrantAt(at)
	return (e.zone != nil || e.binding.Mode == game.ModeArena && e.isArenaCombatActive) && isActive && grant == e.fireRavagerPassive.grant
}

func (e *gameplayPeerSession) retireFireRavagerGlow() {
	e.fireRavagerGlow.Retire()
	e.fireRavagerGlow = nil
}

type fireRavagerUseCommit struct {
	grant        fireRavagerGrant
	registry     *gameplaySessionRegistry
	sessionKey   string
	generation   uint64
	objectID     uint32
	activationID uint64
	isBasic      bool
	startedAt    time.Time
}

type fireRavagerHitStep struct {
	runtime        campaignDamageRuntime
	packet         raknet.Packet
	sessionKey     string
	generation     uint64
	sourceObjectID uint32
	timestamp      uint64
	result         zoneability.AreaResult
}

func (e fireRavagerHitStep) produce() ([][]byte, error) {
	packets, err := e.runtime.commitFireRavagerStun(e.packet, e.sessionKey, e.generation, e.sourceObjectID, e.timestamp, e.result)
	if err != nil {
		return nil, fmt.Errorf("fireRavagerHit: %w", err)
	}
	return packets, nil
}

func (e fireRavagerUseCommit) commit() {
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	peerSession, isFound := e.registry.sessions[e.sessionKey]
	if !isFound || peerSession.generation != e.generation ||
		peerSession.deployedObjectID != e.objectID || peerSession.deployedHitPoint() <= 0 {
		return
	}
	grant, isActive := peerSession.fireRavagerGrantAt(e.startedAt)
	if !isActive || grant != e.grant {
		return
	}
	state := &peerSession.fireRavagerPassive
	if state.grant != grant {
		peerSession.retireFireRavagerGlow()
		*state = fireRavagerPassiveState{grant: grant}
	}
	if state.uses == nil {
		state.uses = make(map[uint64]fireRavagerUse)
	}
	previousUse := state.uses[e.activationID]
	if !previousUse.startedAt.IsZero() {
		return
	}
	state.uses[e.activationID] = fireRavagerUse{startedAt: e.startedAt, isBasic: e.isBasic}
	if e.isBasic {
		e.registry.sessions[e.sessionKey] = peerSession
		return
	}
	isOverdrive := peerSession.isOverdriveActiveAt(e.startedAt)
	if isOverdrive && !state.isOverdrive {
		// The Overdrive passive starts with the counter already full.
		state.useCount = 2
		peerSession.clearFireRavagerCounter()
	}
	state.isOverdrive = isOverdrive
	if !state.isReady {
		if isOverdrive {
			// Build 103 chunk 555 increments twice on the use that reaches
			// the ranked threshold, leaving the next use ready to stun.
			if state.useCount < 2 {
				state.addCounterStack(peerSession.deployedPassiveModifierRank(e.startedAt), 1)
				state.useCount = 2
			} else {
				state.isReady = true
			}
			// Four nonbasic uses charge the passive. The following use sets the
			// ready flag (UsedAbility PCs35–69); readiness is consumed by damage.
		} else if state.useCount < 4 {
			state.useCount++
			state.addCounterStack(peerSession.deployedPassiveModifierRank(e.startedAt), 4)
		} else {
			state.isReady = true
		}
	}
	// AbilitiesCleanup calls table.remove on the selected record, whose only
	// fields are timeActivated and targets. It does not remove the outer key.
	// Keep both snapshot metadata and target dedupe for this passive lifetime.
	e.registry.sessions[e.sessionKey] = peerSession
}

func (e campaignAbilityCommandRuntime) recordFireRavagerUse(
	packet raknet.Packet, command raknet.ActionCommandData,
	peerSession gameplayPeerSession, packets [][]byte, startedAt time.Time,
) error {
	grant, isActive := peerSession.fireRavagerGrantAt(startedAt)
	if command.Ability == nil || !isActive {
		return nil
	}
	abilityID, isAccepted := acceptedAbilityID(packets)
	if !isAccepted {
		return nil
	}
	commit := fireRavagerUseCommit{
		grant:    grant,
		registry: e.registry, sessionKey: packet.Address.String(), generation: peerSession.generation,
		objectID: peerSession.deployedObjectID, activationID: e.damage.activationID,
		isBasic:   command.Ability.Index == 0 || abilityID == util.HashID("FireRavagerBasic"),
		startedAt: startedAt,
	}
	err := packet.AfterResponseCommit(commit.commit)
	if err != nil {
		return fmt.Errorf("fireRavagerUseCommit: %w", err)
	}
	return nil
}

func (e campaignDamageRuntime) applyFireRavagerStun(
	packet raknet.Packet, sessionKey string, generation uint64,
	sourceObjectID uint32, timestamp uint64, result zoneability.AreaResult,
) ([][]byte, error) {
	if result.Definition.Name == "" || result.Definition.Name == "FireRavagerBasic" ||
		result.ActivationDefinitionID == util.HashID("FireRavagerBasic") ||
		result.Definition.DescriptorMask&((1<<1)|(1<<18)) != 0 ||
		result.Damage.ResolvedDamage <= 0 || result.Damage.IsDefeated {
		return nil, nil
	}
	e.registry.mutex.RLock()
	peerSession, isFound := e.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == generation && peerSession.deployedObjectID == sourceObjectID
	if isCurrent {
		_, isCurrent = peerSession.fireRavagerGrantAt(e.npc.now())
	}
	e.registry.mutex.RUnlock()
	if !isCurrent {
		return nil, nil
	}
	// Immediate area handlers can commit damage before returning their accepted
	// response. A production producer waits for response publication, after the
	// UsedAbility commit has admitted the activation identity.
	step := fireRavagerHitStep{
		runtime: e, packet: packet.Autonomous(), sessionKey: sessionKey, generation: generation,
		sourceObjectID: sourceObjectID, timestamp: timestamp, result: result,
	}
	if step.packet.ScheduleFunc == nil {
		return nil, errors.New("fire ravager hit scheduler unavailable")
	}
	err := step.packet.ScheduleFunc(0, step.produce)
	if err != nil {
		return nil, fmt.Errorf("fireRavagerHitSchedule: %w", err)
	}
	return nil, nil
}

func (e campaignDamageRuntime) commitFireRavagerStun(
	packet raknet.Packet, sessionKey string, generation uint64,
	sourceObjectID uint32, timestamp uint64, result zoneability.AreaResult,
) ([][]byte, error) {
	if result.ActivationDefinitionID == util.HashID("FireRavagerBasic") {
		return nil, nil
	}
	e.registry.mutex.Lock()
	peerSession, isFound := e.registry.sessions[sessionKey]
	if !isFound || peerSession.generation != generation || peerSession.deployedObjectID != sourceObjectID ||
		peerSession.deployedHitPoint() <= 0 || !peerSession.isFireRavagerCounterActive(e.npc.now()) {
		e.registry.mutex.Unlock()
		return nil, nil
	}
	state := &peerSession.fireRavagerPassive
	activationID := result.ActivationID
	if activationID == 0 {
		activationID = e.activationID
	}
	if activationID == 0 {
		// An unowned damage callback cannot fabricate an activation identity.
		e.registry.mutex.Unlock()
		return nil, nil
	}
	use, isUsed := state.uses[activationID]
	if (isUsed && use.isBasic) || (peerSession.binding.Mode == game.ModeArena && !isUsed) {
		// A cloned basic snapshot retains its original definition identity even
		// when another callback (including Expunge) selects the damage amount.
		e.registry.mutex.Unlock()
		return nil, nil
	}
	cast := state.casts[activationID]
	// Chunk555 HandleEvent PCs119–147 admits the damage activation itself,
	// independent of the definition that raised UsedAbility. Child modifiers
	// can deal the first qualifying damage with their own definition identity.
	if cast == nil {
		if !state.isReady {
			e.registry.mutex.Unlock()
			return nil, nil
		}
		if state.casts == nil {
			state.casts = make(map[uint64]*fireRavagerStunCast)
		}
		cast = &fireRavagerStunCast{targets: make(map[uint32]bool)}
		state.casts[activationID] = cast
	}
	if state.isReady && !cast.isArmed {
		// Lua timeActivated starts when damage arms the activation, so a
		// delayed first hit retains the same window as an immediate hit.
		cast.startedAt = e.npc.now()
		cast.isArmed = true
		state.isReady = false
		state.useCount = 0
		peerSession.clearFireRavagerCounter()
	}
	if !cast.isArmed || cast.targets[result.Damage.ObjectID] {
		e.registry.mutex.Unlock()
		return nil, nil
	}
	if peerSession.binding.Mode == game.ModeArena {
		cast.targets[result.Damage.ObjectID] = true
		e.registry.sessions[sessionKey] = peerSession
		runtime := campaignAbilityCommandRuntime{registry: e.registry, npc: e.npc, damage: e, program: e.npc.program,
			modifierPool: e.npc.modifierPool, effectPool: peerSession.arenaEffectPool, now: e.npc.now, logger: e.logger}
		plan := zoneability.AreaPlan{SourceObjectID: sourceObjectID, Definition: sim.AbilityDefinition{
			Name: "FireRavagerPassive", StatusKind: sim.AbilityStatusKindStun,
			RootModifierID: util.HashID("FireRavagerStunModifier"), StatusDuration: 3 * time.Second,
		}}
		packets, err := runtime.applyArenaTargetStatusLocked(sessionKey, generation, sourceObjectID, timestamp, plan, []uint32{result.Damage.ObjectID})
		e.registry.mutex.Unlock()
		if err != nil {
			return nil, fmt.Errorf("arenaKrelStun: %w", err)
		}
		return packets, nil
	}
	duration, err := projectRecipientModifierDuration(3*time.Second, 1<<5, game.GameplayCreature{},
		peerSession.deployedEquipmentAttribute(equipmentDebuffDurationIncrease))
	if err != nil {
		e.registry.mutex.Unlock()
		return nil, fmt.Errorf("fireRavagerDuration: %w", err)
	}
	cast.targets[result.Damage.ObjectID] = true
	e.registry.sessions[sessionKey] = peerSession
	e.registry.mutex.Unlock()
	packets, err := e.publishNPCStuns(packet, sessionKey, generation, sourceObjectID, timestamp,
		[]zoneability.AreaResult{result}, util.HashID("FireRavagerStunModifier"), duration)
	if err != nil {
		return nil, fmt.Errorf("fireRavagerStun: %w", err)
	}
	return packets, nil
}
