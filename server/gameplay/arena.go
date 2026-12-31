package gameplay

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/darkspinnet/darkspin/server/combat"
	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	actionraknet "github.com/darkspinnet/darkspin/server/zone/action/raknet103"
	zonecontent "github.com/darkspinnet/darkspin/server/zone/content"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonehero "github.com/darkspinnet/darkspin/server/zone/hero"
)

const (
	arenaLobbyTransitionRetryInterval = time.Second
	// Build 103 starts PvP_HUD_countdown.swf at frame 11 for a 5.17-second
	// timer (sub_41BA00). Keep the combat gate aligned with that timeline.
	arenaOpeningCountdownDuration = 5170 * time.Millisecond
	// Native 103 sub_41BA00 waits while the remaining timer is at least
	// 5.17 seconds, then starts its authored countdown movie. Keep a short
	// preparation pause before that threshold instead of stretching the movie.
	arenaPreparationPauseDuration = 4 * time.Second
	arenaOpeningDuration          = arenaPreparationPauseDuration + arenaOpeningCountdownDuration
)

type arenaMatchState struct {
	clock                    *arenaRoundClock
	fireVents                arenaFireVents
	cryosGeysers             arenaCryosGeysers
	abilityWorld             *arenaAbilityWorld
	effectPool               *attachedEffectPool
	navigation               *navigation.Mesh
	recentDamages            map[uint32][]arenaRecentDamage
	controlHistoriesByTarget map[arenaControlTarget][arenaControlBucketCount]arenaControlHistory
	result                   arenaResultState
	isCountdownScheduled     bool
	isCombatActive           bool
	isTransferActive         bool
	variantOffsets           [2]int
	random                   *sim.SimulatorRandom
	cancel                   func()
}

type arenaCountdownJob struct {
	registry     *gameplaySessionRegistry
	program      *Programs
	modifierPool *modifierPool
	gameID       uint32
	logger       *log.Logger
	match        *arenaMatchState
	round        int
	timestamp    uint64
	startedAt    time.Time
	members      map[string]arenaTransferMember
}

type gameplayArenaRuntime struct {
	ratingConversions []float32
	gameplayJoin      *game.GameplayJoin
	registry          *gameplaySessionRegistry
	logger            *log.Logger
}

// Arena has no campaign zone. Bind its match mesh explicitly so ordinary
// movement cannot fall back to straight-line motion through level obstacles.
func (e *gameplaySessionRegistry) bindArenaMotionLocked(member *gameplayPeerSession) {
	match := e.arenaMatches[member.binding.GameID]
	if member.playerMotion == nil || match == nil || match.navigation == nil {
		return
	}
	member.playerMotion.SetActorNavigation(match.navigation, member.deployedCampaignNavigationRadius(),
		member.deployedObjectID, uint8(member.binding.Mode))
}

func (r gameplaySwitchRuntime) handleArenaSwitch(
	packet raknet.Packet, command raknet.ActionCommandData,
	commandSession gameplayPeerSession, switchStartTime time.Time,
) ([][]byte, error) {
	sessionKey := packet.Address.String()
	r.registry.mutex.Lock()
	peerSession, isFound := r.registry.sessions[sessionKey]
	match := r.registry.arenaMatches[peerSession.binding.GameID]
	if match != nil && match.effectPool != nil {
		r.effectPool = match.effectPool
	}
	isCurrent := isFound && peerSession.generation == commandSession.generation &&
		match != nil && match.isCombatActive && !match.isTransferActive &&
		peerSession.binding.Mode == game.ModeArena &&
		peerSession.stage.IsDungeon() && peerSession.squad != nil &&
		peerSession.deployedCreatureIndex <
			uint32(len(peerSession.binding.Creatures)) &&
		command.Common.ObjectID == peerSession.deployedObjectID &&
		command.Value < uint32(len(peerSession.binding.Creatures)) &&
		command.Value != peerSession.deployedCreatureIndex &&
		peerSession.binding.Creatures[command.Value].Noun != 0 &&
		(peerSession.isHeroSelectionPending || !peerSession.isOverdriveActiveAt(switchStartTime)) &&
		peerSession.squad.IsDeployReady(switchStartTime)
	if !isCurrent {
		r.registry.mutex.Unlock()
		return r.rejectArenaSwitch(command, "admission unavailable")
	}
	targetCharacter, isTargetFound := peerSession.squad.Character(command.Value)
	sourceCharacter, isSourceFound := peerSession.squad.Character(
		peerSession.deployedCreatureIndex,
	)
	if !isTargetFound || !isSourceFound || !targetCharacter.IsAvailable ||
		targetCharacter.HitPoints <= 0 {
		r.registry.mutex.Unlock()
		return r.rejectArenaSwitch(command, "character unavailable")
	}
	sourceCreatureIndex := peerSession.deployedCreatureIndex
	sourceObjectID := peerSession.deployedObjectID
	targetObjectID := zonehero.ObjectID(peerSession.binding.Slot, command.Value)
	if targetObjectID == 0 {
		r.registry.mutex.Unlock()
		return r.rejectArenaSwitch(command, "target object unavailable")
	}
	// Stop advances the retained motion to this switch's time. Build arrival
	// and departure from that same pose instead of the last command's pose.
	err := peerSession.stopPlayerMovement(switchStartTime)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaSwitchStop: %w", err)
	}
	switchPackets, err := peerSession.marshalCampaignCharacterSwitch(
		uint8(peerSession.binding.Slot), sourceObjectID, targetObjectID,
		command.Value, peerSession.binding.Creatures[sourceCreatureIndex],
		peerSession.binding.Creatures[command.Value],
		sourceCharacter.HitPoints, sourceCharacter.ManaPoints,
		targetCharacter.HitPoints, targetCharacter.ManaPoints,
		peerSession.playerPosition, command.Common.Orientation,
		packet.SourceTime+uint64(campaignCreatureWarpOutDelay/time.Millisecond),
		packet.SourceTime+uint64(arenaCreatureSwapCooldown/time.Millisecond),
		true,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaSwitchMarshal: %w", err)
	}
	departurePackets, err := marshalCampaignCharacterDeparture(
		sourceObjectID, peerSession.binding.Creatures[sourceCreatureIndex],
		peerSession.playerPosition, packet.SourceTime,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaSwitchDeparture: %w", err)
	}
	err = peerSession.squad.DeployWithCooldown(
		command.Value, switchStartTime, arenaCreatureSwapCooldown,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaSwitchSquad: %w", err)
	}
	// Owner cleanup queues client removals into the stored sessions. Publish
	// the stopped pose first, then retain those queued packets below rather
	// than overwriting them with this pre-cleanup session copy.
	r.registry.sessions[sessionKey] = peerSession
	r.registry.retireArenaClaymoresForOwnerLocked(peerSession.binding.GameID, sourceObjectID)
	r.registry.retireArenaSpritesForOwnerLocked(peerSession.binding.GameID, sourceObjectID)
	r.registry.retireArenaCombatPetsForOwnerLocked(peerSession.binding.GameID, sourceObjectID)
	r.registry.retireArenaChargeForOwnerLocked(peerSession.binding.GameID, sourceObjectID)
	r.registry.retireArenaGravityStormForOwnerLocked(peerSession.binding.GameID, sourceObjectID)
	r.registry.retireArenaSproutsForOwnerLocked(peerSession.binding.GameID, sourceObjectID)
	r.registry.retireArenaInfectionsForOwnerLocked(peerSession.binding.GameID, sourceObjectID)
	r.registry.retireArenaRideForOwnerLocked(peerSession.binding.GameID, sourceObjectID)
	if peerSession.heroDeployShield != nil {
		peerSession.heroDeployShield.retireLocked(nil)
	}
	peerSession = r.registry.sessions[sessionKey]
	peerSession.heroDeployShield = nil
	blinkErr := peerSession.retireQuantumBlinkLocked(switchStartTime)
	if blinkErr != nil && r.logger != nil {
		r.logger.Printf("Arena Quantum Blink switch cleanup failed owner=%d: %v", sourceObjectID, blinkErr)
	}
	// Retire recipient control while its old object/slot identity is intact.
	peerSession.retireArenaHitStatuses()
	stealthPackets, stealthErr := peerSession.stopTrapperStealth()
	if stealthErr != nil && r.logger != nil {
		r.logger.Printf("Arena switch stealth cleanup failed: %v", stealthErr)
	}
	departurePackets = append(departurePackets, stealthPackets...)
	peerSession.clearScenarioHeroAbilityRank()
	flakPacket, flakErr := stopMissileFlak(&peerSession, r.modifierPool)
	if flakErr != nil && r.logger != nil {
		r.logger.Printf("Arena swap Flak cleanup failed: %v", flakErr)
	}
	if len(flakPacket) != 0 {
		departurePackets = append(departurePackets, flakPacket)
	}
	peerSession.resetPassiveDamageReduction(sourceCreatureIndex)
	peerSession.resetFireRavagerBasic(sourceCreatureIndex)
	peerSession.resetTCShield(sourceCreatureIndex)
	r.registry.retirePlasmaWreathLocked(&peerSession)
	departurePackets = append(departurePackets, peerSession.takeHeroInfections()...)
	interruptedBasic := peerSession.resetAbilityAdmissionForSwitch()
	peerSession.deployedCreatureIndex = command.Value
	peerSession.deployedObjectID = targetObjectID
	r.registry.bindArenaMotionLocked(&peerSession)
	peerSession.heroInputLockedObjectID = sourceObjectID
	peerSession.heroInputLockedUntil = switchStartTime.Add(campaignCreatureWarpOutDelay)
	peerSession.isHeroSelectionPending = false
	peerSession.isHeroSelectionScheduled = false
	peerSession.heroSelectionReadyAt = time.Time{}
	peerSession.passiveStationarySince[command.Value] = switchStartTime
	initialShieldPackets, err := peerSession.activateTCShield(command.Value, switchStartTime, r.effectPool, r.registry)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaInitialShield: %w", err)
	}
	switchPackets = append(switchPackets, initialShieldPackets...)
	r.registry.sessions[sessionKey] = peerSession
	r.registry.mutex.Unlock()
	if interruptedBasic != nil {
		interruptedBasic.Stop()
	}
	if r.logger != nil {
		r.logger.Printf(
			"RakNet Arena squad swap accepted game=%d user=%d source=%d target=%d creature=%d",
			peerSession.binding.GameID, peerSession.binding.UserID,
			sourceObjectID, targetObjectID, command.Value,
		)
	}
	step := gameplaySwitchArrivalStep{
		runtime: r, packets: switchPackets, sessionKey: sessionKey,
		packet: packet.Autonomous(), isKnockback: true,
		generation: commandSession.generation, targetObjectID: targetObjectID,
		timestamp: packet.SourceTime + uint64(campaignCreatureWarpOutDelay/time.Millisecond),
	}
	producer := raknet.ScheduledPacketProducer{
		Delay: campaignCreatureWarpOutDelay, Produce: step.produce,
	}
	producers := r.registry.producerGuard.scheduledProducers(
		sessionKey, []raknet.ScheduledPacketProducer{producer},
	)
	cancel, scheduleErr := packet.Autonomous().ScheduleProducers(producers)
	if scheduleErr == nil && cancel == nil {
		scheduleErr = errors.New("arena switch arrival cancellation unavailable")
	}
	if scheduleErr == nil {
		return departurePackets, nil
	}
	if r.logger != nil {
		r.logger.Printf(
			"RakNet Arena squad swap arrival schedule failed source=%d target=%d: %v",
			sourceObjectID, targetObjectID, scheduleErr,
		)
	}
	arrivalPackets, err := step.produce()
	if err != nil {
		return nil, fmt.Errorf("arenaArrivalFallback: %w", err)
	}
	return append(departurePackets, arrivalPackets...), nil
}

func (r gameplaySwitchRuntime) rejectArenaSwitch(
	command raknet.ActionCommandData, reason string,
) ([][]byte, error) {
	packet, err := actionraknet.Reject(command)
	if err != nil {
		return nil, fmt.Errorf("arenaSwitchReject: %w", err)
	}
	if r.logger != nil {
		r.logger.Printf(
			"RakNet Arena squad swap rejected source=%d creature=%d reason=%s",
			command.Common.ObjectID, command.Value, reason,
		)
	}
	return [][]byte{packet}, nil
}

func (r gameplayMovementRuntime) handleArena(
	packet raknet.Packet, command raknet.ActionCommandData,
	commandSession gameplayPeerSession,
) ([][]byte, error) {
	if command.Movement == nil ||
		!isFiniteZonePosition(command.Common.Position) ||
		!isFiniteZonePosition(command.Movement.GoalPosition) {
		return nil, errors.New("arena movement invalid")
	}
	r.campaign.registry.mutex.Lock()
	peerSession, isFound := r.campaign.registry.sessions[packet.Address.String()]
	isCurrent := isFound && peerSession.generation == commandSession.generation &&
		peerSession.stage.IsDungeon() &&
		peerSession.binding.Mode == game.ModeArena &&
		peerSession.deployedObjectID == command.Common.ObjectID &&
		peerSession.deployedHitPoint() > 0
	if !isCurrent {
		r.campaign.registry.mutex.Unlock()
		return nil, errors.New("arena movement unavailable")
	}
	match := r.campaign.registry.arenaMatches[peerSession.binding.GameID]
	if match != nil && match.isTransferActive {
		r.campaign.registry.mutex.Unlock()
		return nil, nil
	}
	at := r.campaign.now()
	if peerSession.isKnockbackActive(at) {
		r.campaign.registry.mutex.Unlock()
		return nil, nil
	}
	goal := command.Movement.GoalPosition
	isNewCloudMovement := peerSession.isSleepingCloudActive(at) && command.Movement.GoalFlags&0x20 == 0 &&
		goal != peerSession.playerPosition && goal != peerSession.playerMovementGoal && match != nil && match.navigation != nil
	if isNewCloudMovement {
		r.campaign.registry.bindArenaMotionLocked(&peerSession)
		actor := peerSession.playerMotion.NavigationSettings()
		actor.Mode = uint8(peerSession.binding.Mode)
		admission, err := zoneaction.AdmitMovement(zoneaction.MovementCommand{
			ObjectID: command.Common.ObjectID, DeployedObjectID: peerSession.deployedObjectID,
			Position: game.Vec3(command.Common.Position), NavigationStart: game.Vec3(peerSession.playerPosition),
			Goal: game.Vec3(goal), FootprintRadius: peerSession.deployedCampaignNavigationRadius(),
			Navigation: match.navigation, NavigationActor: actor,
		})
		if err != nil {
			r.campaign.registry.mutex.Unlock()
			return nil, fmt.Errorf("arenaCloudMoveGoal: %w", err)
		}
		if !admission.IsAccepted {
			r.campaign.registry.mutex.Unlock()
			return nil, nil
		}
		goal = raknet.Vector3(admission.Goal)
	}
	r.campaign.registry.mutex.Unlock()
	if isNewCloudMovement {
		err := r.campaign.registry.startedMovementAction(packet.Address.String(), commandSession.generation,
			command.Common.ObjectID, game.Vec3(goal), false, at, packet.SourceTime)
		if err != nil {
			return nil, fmt.Errorf("arenaMoveActionEvent: %w", err)
		}
	}
	interruption := r.campaign.action.interruptMovement(packet.Address.String(), commandSession.generation,
		command.Common.ObjectID, game.Vec3(goal), r.campaign.now(), packet.SourceTime)
	if interruption.isAttackBlocked {
		return r.campaign.rejectActiveAttackMovement(command, interruption.playerPosition,
			interruption.basicSyncStamp, interruption.attackPose)
	}
	r.campaign.registry.clearPursuitActionLeases(packet.Address.String(), commandSession.transportGeneration, command.Common.ObjectID)
	if interruption.basicAttack != nil {
		r.campaign.registry.clearActionLeasesForSync(packet.Address.String(), commandSession.transportGeneration,
			command.Common.ObjectID, interruption.basicSyncStamp)
	}
	interruptionPackets, err := interruption.stopPackets(command.Common.ObjectID, packet.SourceTime)
	if err != nil {
		return nil, fmt.Errorf("arenaMoveInterrupt: %w", err)
	}
	r.campaign.registry.mutex.Lock()
	peerSession, isFound = r.campaign.registry.sessions[packet.Address.String()]
	if !isFound || peerSession.generation != commandSession.generation ||
		peerSession.transportGeneration != commandSession.transportGeneration ||
		peerSession.deployedObjectID != command.Common.ObjectID {
		r.campaign.registry.mutex.Unlock()
		return nil, errors.New("arena movement actor changed during interruption")
	}
	r.campaign.registry.bindArenaMotionLocked(&peerSession)
	_, _, err = peerSession.advancePlayerMovement(
		r.campaign.now(), command.Common.Position,
		goal, command.Movement.GoalFlags&0x20 != 0,
		r.campaign.registry.passiveMovementIncrease(peerSession),
	)
	if err != nil {
		r.campaign.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaMovementAdvance: %w", err)
	}
	goal = peerSession.playerMovementGoal
	r.campaign.registry.sessions[packet.Address.String()] = peerSession
	r.campaign.registry.commitChannelRemovalsLocked()
	r.campaign.registry.mutex.Unlock()
	packets, err := marshalZonePlayerMove(
		command.Common.ObjectID, goal,
	)
	if err != nil {
		return nil, fmt.Errorf("arenaMovePackets: %w", err)
	}
	return append(packets, interruptionPackets...), nil
}

func (r campaignAbilityCommandRuntime) handleArenaCharacter(
	packet raknet.Packet, command raknet.ActionCommandData,
	commandSession gameplayPeerSession,
) ([][]byte, error) {
	if command.Common.Type != raknet.ActionUseCharacterAbility ||
		command.Ability == nil {
		return r.rejectArenaCharacter(command, "character ability unavailable")
	}
	sessionKey := packet.Address.String()
	r.registry.mutex.Lock()
	attackTime := r.now()
	peerSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && peerSession.generation == commandSession.generation &&
		peerSession.stage.IsDungeon() &&
		peerSession.binding.Mode == game.ModeArena &&
		peerSession.deployedObjectID == command.Common.ObjectID &&
		peerSession.deployedHitPoint() > 0 &&
		peerSession.deployedCreatureIndex < uint32(len(peerSession.binding.Creatures))
	if !isCurrent {
		r.registry.mutex.Unlock()
		return r.rejectArenaCharacter(command, "source unavailable")
	}
	if peerSession.isEnemyStunActive(attackTime) {
		r.registry.mutex.Unlock()
		return r.rejectArenaCharacter(command, "stunned")
	}
	if command.Ability.Index != 0 && peerSession.isEnemySilenceActive(attackTime) {
		r.registry.mutex.Unlock()
		return r.rejectArenaCharacter(command, "silenced")
	}
	if !peerSession.isArenaCombatActive {
		r.registry.mutex.Unlock()
		return r.rejectArenaCharacter(command, "round preparing")
	}
	matchState := r.registry.arenaMatches[peerSession.binding.GameID]
	if matchState == nil || !matchState.isCombatActive || matchState.random == nil {
		r.registry.mutex.Unlock()
		return r.rejectArenaCharacter(command, "match unavailable")
	}
	r.effectPool = matchState.effectPool
	r.damage.effectPool = matchState.effectPool
	random := matchState.random
	err := peerSession.advancePlayerPosition(attackTime, command.Common.Position)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaAttackPosition: %w", err)
	}
	creature := r.registry.projectPassiveCreature(peerSession, peerSession.deployedCreatureIndex, attackTime)
	definition, abilityID, isActive, isDefinitionFound :=
		r.arenaCharacterAbility(creature, command.Ability.Index, command.Ability.Rank)
	if !isDefinitionFound {
		r.registry.mutex.Unlock()
		return r.rejectArenaCharacter(command, "ability definition unavailable")
	}
	projected, err := zoneability.ProjectTiming(creature, definition)
	if err != nil {
		r.registry.mutex.Unlock()
		return r.rejectArenaCharacter(command, "ability timing unavailable")
	}
	remainingManaPoint := peerSession.deployedManaPoint()
	cooldownKey := zoneability.HeroAbilityCooldown(abilityID)
	if !peerSession.isAbilityReleaseReady(attackTime) ||
		!isActive && (peerSession.basicAttack != nil || !peerSession.basicSequenceSession().IsReady(attackTime)) {
		r.registry.mutex.Unlock()
		return r.rejectArenaCharacter(command, "ability release or basic cycle unavailable")
	}
	if !peerSession.abilityCooldownSession().IsReady(cooldownKey, attackTime) {
		r.registry.mutex.Unlock()
		return r.rejectArenaCharacter(command, "ability cooldown unavailable")
	}
	if isActive {
		manaCost, manaErr := game.ResolveAbilityManaCost(
			projected.ManaCost, creature.DamageProfile.PrimaryAttribute,
			projected.ManaCoefficient, peerSession.isOverdriveActiveAt(attackTime),
		)
		if manaErr != nil || remainingManaPoint < manaCost {
			r.registry.mutex.Unlock()
			return r.rejectArenaCharacter(command, "ability power unavailable")
		}
		remainingManaPoint -= manaCost
	}
	damageRange, err := zoneability.ProjectDamage(
		creature, projected, projected.MinimumDamage, projected.MaximumDamage,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return r.rejectArenaCharacter(command, "ability damage unavailable")
	}
	targetKey, targetSession, isTargetFound := r.arenaEnemyTargetLocked(
		peerSession, command.Ability.TargetID, command.Ability.CursorPosition,
	)
	if !isTargetFound {
		r.registry.mutex.Unlock()
		return r.rejectArenaCharacter(command, "enemy target unavailable")
	}
	err = targetSession.advancePlayerPosition(attackTime, raknet.Vector3{})
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaTargetPosition: %w", err)
	}
	maximumRange := heroAbilityAdmissionRange(creature, projected)
	if projected.Kind == sim.AbilityKindMelee {
		maximumRange += peerSession.deployedCampaignActorFootprintRadius() +
			targetSession.deployedCampaignActorFootprintRadius()
		maximumRange += campaignHeldMeleeCursorRadius
	} else {
		actorRadius, actorRadiusErr := r.program.FootprintRadiusByNoun(creature.Noun)
		if actorRadiusErr == nil && actorRadius > 0 {
			maximumRange += actorRadius
		}
		targetCreature := targetSession.binding.Creatures[targetSession.deployedCreatureIndex]
		targetRadius, targetRadiusErr := r.program.FootprintRadiusByNoun(targetCreature.Noun)
		if targetRadiusErr == nil && targetRadius > 0 {
			maximumRange += targetRadius
		}
	}
	distance := zonegeometry.Distance(
		game.Vec3(peerSession.playerPosition), game.Vec3(targetSession.playerPosition),
	)
	if maximumRange <= 0 || distance > maximumRange {
		r.registry.sessions[sessionKey] = peerSession
		r.registry.sessions[targetKey] = targetSession
		r.registry.mutex.Unlock()
		if r.logger != nil {
			r.logger.Printf(
				"RakNet Arena ability range rejected source=%d target=%d index=%d distance=%.3f maximum=%.3f",
				peerSession.deployedObjectID, targetSession.deployedObjectID,
				command.Ability.Index, distance, maximumRange,
			)
		}
		return r.rejectArenaCharacter(command, "enemy target out of range")
	}
	selectedDamage, err := sim.SelectRankDamage(random, sim.DamageRange{
		Minimum: damageRange.Minimum, Maximum: damageRange.Maximum,
	})
	if err != nil {
		r.registry.mutex.Unlock()
		return r.rejectArenaCharacter(command, "ability damage selection unavailable")
	}
	critical, err := sim.ResolveCriticalDamage(
		random, selectedDamage, peerSession.binding.Difficulty,
		sim.CriticalProfile{
			Rating: creature.CriticalRating, AutoCrit: creature.AutoCrit,
			DamageIncrease: creature.CriticalDamageIncrease,
		},
		r.program.Critical,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return r.rejectArenaCharacter(command, "ability critical unavailable")
	}
	defenseReq := combat.DefenseRequest{
		Damage: critical.Damage, DamageSource: uint8(projected.DamageSource),
		DamageType: uint8(projected.DamageType), IsSourceKnown: projected.IsDamageSourceFound,
		IsTypeKnown: projected.IsDamageTypeFound, IsArea: projected.DescriptorMask&8 != 0,
		IsPeriodic:     projected.DescriptorMask&4 != 0,
		IsDirectAttack: true, IsProjectileContact: isGhostFormProjectile(projected),
	}
	defenseFlags, defenseErr := targetSession.rollDefense(random, defenseReq, r.program.Critical)
	if defenseErr != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaDefense: %w", defenseErr)
	}
	if targetSession.isHeroDamageImmune(attackTime) {
		defenseFlags = 0x40
	}
	damage := critical.Damage
	damage = r.registry.arenaDamageAfterReduction(
		targetSession, peerSession, r.program, damage, uint8(projected.DamageSource), true, attackTime,
	)
	damage = combat.ReduceIncomingDamage(damage, targetSession.equipmentDefense(), defenseReq)
	if defenseFlags != 0 {
		damage = 0
	}
	if damage <= 0 && defenseFlags == 0 {
		defenseFlags = 0x40
	}
	// Stage shield state on the session copy. No effect-pool mutations occur
	// until the attack and its resource reservations have been accepted.
	shieldPreview := targetSession
	shield, shieldErr := shieldPreview.absorbTCShield(damage, attackTime, nil)
	if shieldErr != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaShieldPreview: %w", shieldErr)
	}
	manaShield := targetSession.prepareEquipmentManaShield(shield.Damage, random)
	shield.Damage = manaShield.damage
	distribution, err := targetSession.prepareSoulLinkDamage(shield.Damage)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaSoulLinkPlan: %w", err)
	}
	damage = max(float32(0), min(distribution.activeDamage, targetSession.deployedHitPoint()))
	hitPoint := max(float32(0), targetSession.deployedHitPoint()-damage)
	targetObjectID := targetSession.deployedObjectID
	acceptPacket, err := actionraknet.Accept(
		command, projected.Name, packet.SourceTime,
		projected.HitDelay, projected.ReleaseDelay,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaAttackAccept: %w", err)
	}
	releasePacket, err := abilityraknet.ReleaseResponse(
		command.Common.Unknown[0], util.HashID(projected.Name),
		command.Ability.Index, packet.SourceTime,
		projected.HitDelay, projected.ReleaseDelay,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaAttackRelease: %w", err)
	}
	direction := zonegeometry.Direction(
		game.Vec3(peerSession.playerPosition), game.Vec3(targetSession.playerPosition),
	)
	presentationPackets := make([][]byte, 0, 5)
	if isActive {
		animationPacket, animationErr := abilityraknet.ActionAnimation(
			peerSession.deployedObjectID, projected, packet.SourceTime, command.Common.Unknown[0],
		)
		if animationErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("arenaAbilityAnimation: %w", animationErr)
		}
		presentationPackets = append(presentationPackets, animationPacket)
		spendPackets, spendErr := abilityraknet.SpendPresentation(
			peerSession.deployedObjectID, abilityID, projected.Cooldown,
			packet.SourceTime, remainingManaPoint,
		)
		if spendErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("arenaAbilitySpend: %w", spendErr)
		}
		presentationPackets = append(presentationPackets, spendPackets...)
	} else {
		posePackets, poseErr := marshalZonePlayerAttackPose(
			peerSession.deployedObjectID, peerSession.playerPosition,
			raknet.Vector3(direction), targetSession.playerPosition,
		)
		if poseErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("arenaAttackPose: %w", poseErr)
		}
		presentationPackets = append(presentationPackets, posePackets...)
	}
	if projected.MuzzleEffectName != "" {
		muzzlePacket, muzzleErr := raknet.MarshalApplication(raknet.ObjectEffectMessage{
			Asset:    util.HashID(projected.MuzzleEffectName),
			ObjectID: peerSession.deployedObjectID, AttackerID: peerSession.deployedObjectID,
			Facing: raknet.Vector3(direction),
		})
		if muzzleErr != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("arenaAbilityMuzzle: %w", muzzleErr)
		}
		presentationPackets = append(presentationPackets, muzzlePacket)
	}
	flags := uint16(0x0001)
	if hitPoint == 0 {
		flags |= 0x0004
	}
	if critical.IsCritical {
		flags |= 0x0008
	}
	if defenseFlags != 0 {
		flags = defenseFlags
		critical.IsCritical = false
	}
	eventPacket, err := raknet.MarshalApplication(raknet.DamageCombatEventMessage{
		Flags: flags, DeltaHealth: damage, TargetID: targetObjectID,
		SourceID: peerSession.deployedObjectID, IntegerHPChange: -int32(damage),
	})
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaAttackEvent: %w", err)
	}
	if totalAbsorbed := shield.Absorbed + manaShield.absorbed; totalAbsorbed > 0 {
		eventPacket, err = shieldCombatEvent(peerSession.deployedObjectID, targetObjectID,
			damage, totalAbsorbed, hitPoint, critical.IsCritical)
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("arenaShieldEvent: %w", err)
		}
	}
	impactPacket, err := arenaImpactPresentation(
		projected, peerSession.deployedObjectID, targetObjectID,
		targetSession.playerPosition, raknet.Vector3(direction), critical.IsCritical,
	)
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaAttackImpact: %w", err)
	}
	var ghostPacket []byte
	if defenseFlags == 0x20 && defenseReq.IsProjectileContact && !defenseReq.IsPeriodic && targetSession.isGhostFormActive() {
		ghostPacket, err = ghostFormPassthroughPacket(targetObjectID)
		if err != nil {
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("arenaGhostEffect: %w", err)
		}
		impactPacket = nil
	}
	healthPacket, err := raknet.MarshalApplication(raknet.CombatantDataDeltaMessage{
		ObjectID: targetObjectID, HitPoints: hitPoint, IsHitPointChanged: true,
	})
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaAttackHealth: %w", err)
	}
	targetCreature := targetSession.binding.Creatures[targetSession.deployedCreatureIndex]
	squadHealthPacket, err := raknet.MarshalApplication(raknet.LabsPlayerCharacterResourceMessage{
		PlayerSlot: uint8(targetSession.binding.Slot), CreatureIndex: targetSession.deployedCreatureIndex,
		Resource: raknet.LabsCharacterResource{
			Health: hitPoint, MaxHealth: targetSession.characterHitPointMaximum(targetSession.deployedCreatureIndex),
			Mana: manaShield.manaPoint, MaxMana: targetCreature.PowerPoint,
		},
	})
	if err != nil {
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaSquadHealth: %w", err)
	}
	previousManaPoint := peerSession.deployedManaPoint()
	cooldownReservation, isReserved := peerSession.abilityCooldownSession().Reserve(
		cooldownKey, attackTime, projected.Cooldown,
	)
	if !isReserved {
		r.registry.mutex.Unlock()
		return r.rejectArenaCharacter(command, "ability cooldown unavailable")
	}
	// The fallback still owns an attack cycle even though it commits damage
	// immediately. Reserve it before damage so repeated packets cannot bypass
	// the same cooldown/release boundary used by shared basic execution. Keep
	// cooldown separate so it does not prevent another ability after release.
	releaseDelay := max(projected.ReleaseDelay, projected.HitDelay)
	releaseReservation, isReserved := peerSession.abilityReleaseSession().Reserve(attackTime, releaseDelay)
	if !isReserved {
		peerSession.abilityCooldownSession().Rollback(cooldownReservation)
		r.registry.mutex.Unlock()
		return r.rejectArenaCharacter(command, "ability release unavailable")
	}
	if isActive {
		err = peerSession.setDeployedManaPoints(remainingManaPoint)
		if err != nil {
			peerSession.abilityCooldownSession().Rollback(cooldownReservation)
			peerSession.abilityReleaseSession().Rollback(releaseReservation)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("arenaAbilityMana: %w", err)
		}
	}
	backupSquad := targetSession.squad
	if len(distribution.shares) != 0 {
		stagedSquad, stageErr := targetSession.squad.Clone()
		if stageErr != nil {
			rollbackErr := rollbackArenaAbilitySpend(
				&peerSession, isActive, previousManaPoint,
				cooldownReservation, releaseReservation,
			)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf("arenaSoulLinkStage: %w", errors.Join(stageErr, rollbackErr))
		}
		backupSquad = stagedSquad
	}
	sharePackets, sharedDamage, err := distribution.commit(&targetSession)
	if err != nil {
		if len(distribution.shares) != 0 {
			rollbackErr := targetSession.squad.CommitClone(backupSquad)
			err = errors.Join(err, rollbackErr)
		}
		rollbackErr := rollbackArenaAbilitySpend(
			&peerSession, isActive, previousManaPoint,
			cooldownReservation, releaseReservation,
		)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaSoulLinkCommit: %w", errors.Join(err, rollbackErr))
	}
	livingReserveCount := targetSession.squad.LivingCount() - 1
	isSquadLethal := hitPoint <= 0 && livingReserveCount <= 0 &&
		!targetSession.canBeastPetRevive(attackTime)
	if isSquadLethal {
		err = packet.AfterResponseCommit(func() {
			r.commitArenaVictory(
				peerSession.binding.GameID, uint32(peerSession.binding.Team),
				targetKey, targetSession.generation,
			)
		})
		if err != nil {
			if len(distribution.shares) != 0 {
				rollbackErr := targetSession.squad.CommitClone(backupSquad)
				err = errors.Join(err, rollbackErr)
			}
			rollbackErr := rollbackArenaAbilitySpend(
				&peerSession, isActive, previousManaPoint,
				cooldownReservation, releaseReservation,
			)
			r.registry.mutex.Unlock()
			return nil, fmt.Errorf(
				"arenaVictoryCommit: %w", errors.Join(err, rollbackErr),
			)
		}
	}
	manaPacket, err := manaShield.commit(&targetSession)
	if err != nil {
		if len(distribution.shares) != 0 {
			rollbackErr := targetSession.squad.CommitClone(backupSquad)
			err = errors.Join(err, rollbackErr)
		}
		rollbackErr := rollbackArenaAbilitySpend(&peerSession, isActive, previousManaPoint, cooldownReservation, releaseReservation)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf("arenaAttackManaShield: %w", errors.Join(err, rollbackErr))
	}
	deathState := targetSession.heroCriticalDeathState(r.program.HeroCriticalDeathStates, projected,
		critical.IsCritical && damage > 0 && hitPoint <= 0)
	transitionPackets, err := targetSession.applyArenaDamageHitPoints(hitPoint, packet.SourceTime, deathState)
	if err != nil {
		manaErr := manaShield.rollback(&targetSession)
		err = errors.Join(err, manaErr)
		if len(distribution.shares) != 0 {
			rollbackErr := targetSession.squad.CommitClone(backupSquad)
			err = errors.Join(err, rollbackErr)
		}
		rollbackErr := rollbackArenaAbilitySpend(
			&peerSession, isActive, previousManaPoint,
			cooldownReservation, releaseReservation,
		)
		r.registry.mutex.Unlock()
		return nil, fmt.Errorf(
			"arenaAttackDamage: %w", errors.Join(err, rollbackErr),
		)
	}
	if manaPacket != nil {
		presentationPackets = append(presentationPackets, manaPacket)
	}
	if hitPoint > 0 && damage > 0 && targetSession.deployedObjectID == targetObjectID {
		targetSession.applyPassiveDamageTaken(attackTime)
		r.queueEquipmentShockLocked(&targetSession, peerSession.deployedObjectID, projected.DescriptorMask, damage, random, packet.SourceTime)
		mantlePackets, mantleErr := targetSession.presentHardenedMantle(
			r.registry, r.modifierPool, r.effectPool, packet.SourceTime,
		)
		if mantleErr != nil {
			r.logger.Printf("RakNet Hardened Mantle presentation omitted object=%d: %v", targetObjectID, mantleErr)
		}
		transitionPackets = append(transitionPackets, mantlePackets...)
	}
	if hitPoint > 0 {
		index := targetSession.deployedCreatureIndex
		targetSession.tcShieldAmount[index] = shieldPreview.tcShieldAmount[index]
		targetSession.tcShieldReadyAt[index] = shieldPreview.tcShieldReadyAt[index]
		if targetSession.tcShieldAmount[index] <= 0 {
			previousReadyAt := targetSession.tcShieldReadyAt[index]
			if !previousReadyAt.IsZero() {
				scheduleErr := targetSession.scheduleTCShieldRecharge()
				if scheduleErr != nil && r.logger != nil {
					r.logger.Printf("Arena shield recharge schedule failed: %v", scheduleErr)
				}
			}
			stopPackets, stopErr := targetSession.stopTCShield(index, r.effectPool)
			if stopErr != nil {
				r.logger.Printf("Arena shield cleanup: %v", stopErr)
			}
			shield.Packets = append(shield.Packets, stopPackets...)
		} else {
			attachPacket, attachErr := targetSession.attachTCShield(index, r.effectPool)
			if attachErr != nil {
				r.logger.Printf("Arena shield presentation: %v", attachErr)
			}
			if attachPacket != nil {
				shield.Packets = append(shield.Packets, attachPacket)
			}
		}
	}
	if damage > 0 && peerSession.isTrapperStealthed {
		stealthPackets, stealthErr := peerSession.breakTrapperStealth()
		if stealthErr != nil && r.logger != nil {
			r.logger.Printf("Arena attacker stealth break failed: %v", stealthErr)
		}
		presentationPackets = append(presentationPackets, stealthPackets...)
	}
	privateTransitionPackets := arenaTargetPrivateTransitionPackets(transitionPackets)
	if len(privateTransitionPackets) != 0 {
		targetSession.queuePackets(privateTransitionPackets)
	}
	r.registry.sessions[sessionKey] = peerSession
	var ghostSpeedPackets [][]byte
	if len(ghostPacket) != 0 {
		ghostSpeedPackets = r.registry.stackGhostSpeedLocked(&targetSession)
	}
	r.registry.sessions[targetKey] = targetSession
	r.queueArenaThornLocked(targetKey, targetSession, peerSession.deployedObjectID,
		projected.DescriptorMask, damage, attackTime, packet.SourceTime)
	if hitPoint <= 0 {
		r.registry.retireArenaClaymoresForOwnerLocked(peerSession.binding.GameID, targetObjectID)
		r.registry.retireArenaSpritesForOwnerLocked(peerSession.binding.GameID, targetObjectID)
		r.registry.retireArenaCombatPetsForOwnerLocked(peerSession.binding.GameID, targetObjectID)
		r.registry.retireArenaChargeForOwnerLocked(peerSession.binding.GameID, targetObjectID)
		r.registry.retireArenaGravityStormForOwnerLocked(peerSession.binding.GameID, targetObjectID)
		r.registry.retireArenaSproutsForOwnerLocked(peerSession.binding.GameID, targetObjectID)
		r.registry.retireArenaInfectionsForOwnerLocked(peerSession.binding.GameID, targetObjectID)
		r.registry.retireArenaRideForOwnerLocked(peerSession.binding.GameID, targetObjectID)
		r.registry.retireArenaQuantumBlinkForOwnerLocked(peerSession.binding.GameID, targetObjectID)
		r.registry.retireArenaForcePulseVictimLocked(peerSession.binding.GameID, targetObjectID)
	}
	matchState.result.recordDamage(peerSession.binding.UserID, targetSession.binding.UserID, damage+sharedDamage, hitPoint <= 0)
	matchState.result.recordCombatExchange(peerSession.binding.UserID, targetSession.binding.UserID, damage, attackTime)
	matchState.recordRecentDamage(targetObjectID, attackTime, damage)
	var petPackets [][]byte
	if hitPoint > 0 && damage > 0 && targetSession.deployedObjectID == targetObjectID &&
		targetSession.plasmaSentinelActive != nil {
		petPackets, err = r.npc.triggerPlasmaSentinelActive(&targetSession, packet.SourceTime)
		if err != nil {
			if r.logger != nil {
				r.logger.Printf("Arena Pain Hounds trigger failed object=%d: %v", targetObjectID, err)
			}
			petPackets = nil
		} else {
			r.registry.sessions[targetKey] = targetSession
		}
	}
	r.registry.queueArenaAbilityResourcesLocked(peerSession, sharePackets)
	// Native PvP victory detection counts cached reserve health as well as
	// the deployed combatant. Send this sparse public resource update to all
	// opponents/allies; ordinary presentation filtering omits LabsPlayerUpdate.
	for memberKey, member := range r.registry.sessions {
		if memberKey == sessionKey || member.binding.GameID != peerSession.binding.GameID || member.binding.Mode != game.ModeArena {
			continue
		}
		member.queuePackets([][]byte{squadHealthPacket})
		r.registry.sessions[memberKey] = member
	}
	if hitPoint <= 0 && damage > 0 {
		r.registry.applyArenaKillPassiveLocked(peerSession, command.Common.ObjectID)
	}
	r.registry.mutex.Unlock()
	packets := [][]byte{acceptPacket, releasePacket}
	packets = append(packets, shield.Packets...)
	packets = append(packets, presentationPackets...)
	packets = append(packets, eventPacket)
	if len(impactPacket) != 0 {
		packets = append(packets, impactPacket)
	}
	if len(ghostPacket) != 0 {
		packets = append(packets, ghostPacket)
		packets = append(packets, ghostSpeedPackets...)
	}
	packets = append(packets, healthPacket, squadHealthPacket)
	packets = append(packets, sharePackets...)
	packets = append(packets, gameplayPeerPresentationPackets(transitionPackets)...)
	packets = append(packets, petPackets...)
	r.logger.Printf(
		"RakNet Arena ability accepted game=%d source=%d target=%d index=%d ability=%q damage=%g critical=%t hit_point=%g",
		peerSession.binding.GameID, peerSession.deployedObjectID,
		targetObjectID, command.Ability.Index, projected.Name, damage,
		critical.IsCritical, hitPoint,
	)
	return packets, nil
}

func arenaImpactPresentation(
	definition sim.AbilityDefinition, sourceObjectID uint32, targetObjectID uint32,
	targetPosition raknet.Vector3, facing raknet.Vector3, isCritical bool,
) ([]byte, error) {
	effectName := definition.ImpactEffectName
	if definition.Kind == sim.AbilityKindMelee || effectName == "" {
		effectName = definition.HitEffectName
	}
	if definition.Kind == sim.AbilityKindToss &&
		definition.Toss.ImpactEffectName != "" {
		effectName = definition.Toss.ImpactEffectName
	}
	if definition.Kind == sim.AbilityKindCloudLob &&
		definition.CloudLob.ImpactEffectName != "" {
		effectName = definition.CloudLob.ImpactEffectName
	}
	if effectName == "" {
		return nil, nil
	}
	var message raknet.ApplicationMessage
	switch definition.Kind {
	case sim.AbilityKindProjectile, sim.AbilityKindProjectileBurst,
		sim.AbilityKindProjectileStatus, sim.AbilityKindToss,
		sim.AbilityKindCloudLob, sim.AbilityKindCursorArea,
		sim.AbilityKindTimedArea:
		message = raknet.PositionedEffectMessage{
			Asset: util.HashID(effectName), Position: targetPosition, Facing: facing,
		}
	default:
		message = raknet.ObjectEffectMessage{
			IsCritical: isCritical, Asset: util.HashID(effectName),
			ObjectID: targetObjectID, AttackerID: sourceObjectID, Facing: facing,
		}
	}
	packet, err := raknet.MarshalApplication(message)
	if err != nil {
		return nil, fmt.Errorf("impactMarshal: %w", err)
	}
	return packet, nil
}

func rollbackArenaAbilitySpend(
	peerSession *gameplayPeerSession, isActive bool, previousManaPoint float32,
	cooldownReservation zoneability.CooldownReservation,
	releaseReservation zoneaction.ReleaseReservation,
) error {
	peerSession.abilityReleaseSession().Rollback(releaseReservation)
	peerSession.abilityCooldownSession().Rollback(cooldownReservation)
	if !isActive {
		return nil
	}
	err := peerSession.setDeployedManaPoints(previousManaPoint)
	if err != nil {
		return fmt.Errorf("manaRollback: %w", err)
	}
	return nil
}

func arenaTargetPrivateTransitionPackets(packets [][]byte) [][]byte {
	privatePackets := make([][]byte, 0, 1)
	for _, packet := range packets {
		if len(packet) == 0 ||
			raknet.PacketID(packet[0]) != raknet.LabsPlayerUpdate {
			continue
		}
		privatePackets = append(privatePackets, packet)
	}
	return privatePackets
}

func (r campaignAbilityCommandRuntime) arenaCharacterAbility(
	creature game.GameplayCreature, abilityIndex uint32, rank int32,
) (sim.AbilityDefinition, uint32, bool, bool) {
	if abilityIndex == 0 {
		definition, isFound := r.program.PlayerBasicAbility[creature.Noun]
		return definition, util.HashID(definition.Name), false,
			isFound && definition.Name != ""
	}
	slot := zonecontent.HeroAbilitySlot(0)
	switch abilityIndex {
	case 2:
		slot = zonecontent.HeroAbilitySpecialTwo
	case 3:
		slot = zonecontent.HeroAbilityRandom
	default:
		return sim.AbilityDefinition{}, 0, false, false
	}
	ability, isFound := r.program.HeroAbility(creature.Noun, slot)
	if !isFound || ability.ID == 0 || ability.Definition.Name == "" {
		return sim.AbilityDefinition{}, 0, true, false
	}
	definition := projectHeroAbilityRank(ability.Definition, rank)
	return definition, ability.ID, true, true
}

func (e *gameplaySessionRegistry) arenaDamageAfterReduction(
	target gameplayPeerSession, source gameplayPeerSession, program *Programs,
	damage float32, damageSource uint8, isHeroSource bool, now time.Time,
) float32 {
	if damage <= 0 ||
		target.deployedCreatureIndex >= uint32(len(target.binding.Creatures)) {
		return damage
	}
	creature := target.projectPassiveCreature(target.deployedCreatureIndex, now)
	if creature.PassiveAuraRadius > 0 && zonegeometry.Distance(
		game.Vec3(source.playerPosition), game.Vec3(target.playerPosition),
	) > creature.PassiveAuraRadius {
		creature.PhysicalDamageReduction = 0
		creature.EnergyDamageReduction = 0
	}
	reduction := target.passiveDamageReduction(now)
	if isHeroSource && (damageSource == physicalDamageSource || damageSource == energyDamageSource) {
		if creature.PassiveAbility == util.HashID("CrushingDread") {
			creature.PhysicalDamageReduction = 0
			creature.EnergyDamageReduction = 0
		}
		sourcePlan := source.arenaAuraPlan(program)
		auraReduction := target.crushingDreadReduction(sourcePlan, damageSource, now)
		for _, candidate := range e.sessions {
			if candidate.deployedObjectID != target.deployedObjectID && isPassiveAuraRecipient(candidate, target) {
				auraReduction = max(auraReduction, candidate.crushingDreadReduction(sourcePlan, damageSource, now))
			}
		}
		reduction += auraReduction
	}
	if target.deployedObjectID == target.roarReductionObjectID &&
		now.Before(target.roarReductionExpiresAt) {
		reduction += 0.25
	}
	switch damageSource {
	case physicalDamageSource:
		reduction += creature.PhysicalDamageReduction
		if target.hasBorrowedPassive(util.HashID("ThornBarkModifier"), now) {
			reduction += 0.20
		}
	case energyDamageSource:
		reduction += creature.EnergyDamageReduction
		if target.isOverdriveActiveAt(now) && target.hasBorrowedPassive(util.HashID("ThornBarkModifier"), now) {
			reduction += 0.20
		}
	}
	damage = combat.ApplyDamageReduction(damage, reduction)
	if damage > 0 && damageSource == physicalDamageSource {
		damage = target.applyArenaPhysicalVulnerability(damage, now)
	}
	if damageSource == energyDamageSource {
		damage *= 1 + target.arenaBasicEnergyIncrease(now) + target.arenaFireEnergyIncrease(now) + target.arenaVoodooEnergyIncrease(now) + arenaMarkIncrease(target.arenaHitStatuses)
	}
	return damage
}

func (r campaignAbilityCommandRuntime) arenaEnemyTargetLocked(
	peerSession gameplayPeerSession, targetObjectID uint32,
	cursorPosition raknet.Vector3,
) (string, gameplayPeerSession, bool) {
	selectedKey := ""
	selected := gameplayPeerSession{}
	selectedDistance := float32(0)
	selectionPosition := game.Vec3(peerSession.playerPosition)
	if isReportedZonePosition(cursorPosition) {
		selectionPosition = game.Vec3(cursorPosition)
	}
	for candidateKey, candidate := range r.registry.sessions {
		isEnemy := candidate.binding.GameID == peerSession.binding.GameID &&
			candidate.binding.Mode == game.ModeArena &&
			candidate.isArenaCombatActive &&
			candidate.binding.Team != 0 &&
			candidate.binding.Team != peerSession.binding.Team &&
			candidate.stage.IsDungeon() && candidate.deployedHitPoint() > 0 &&
			candidate.deployedCreatureIndex < uint32(len(candidate.binding.Creatures))
		if !isEnemy || candidate.isArenaStealthed() || targetObjectID != 0 && candidate.deployedObjectID != targetObjectID {
			continue
		}
		distance := zonegeometry.Distance(
			selectionPosition, game.Vec3(candidate.playerPosition),
		)
		if selectedKey != "" && distance >= selectedDistance {
			continue
		}
		selectedKey = candidateKey
		selected = candidate
		selectedDistance = distance
	}
	return selectedKey, selected, selectedKey != ""
}

func (r campaignAbilityCommandRuntime) rejectArenaCharacter(
	command raknet.ActionCommandData, reason string,
) ([][]byte, error) {
	packet, err := actionraknet.Reject(command)
	if err != nil {
		return nil, fmt.Errorf("arenaAttackReject: %w", err)
	}
	if r.logger != nil {
		targetObjectID := uint32(0)
		abilityIndex := uint32(0)
		if command.Ability != nil {
			targetObjectID = command.Ability.TargetID
			abilityIndex = command.Ability.Index
		}
		r.logger.Printf(
			"RakNet Arena action rejected source=%d target=%d index=%d reason=%s",
			command.Common.ObjectID, targetObjectID, abilityIndex, reason,
		)
	}
	return [][]byte{packet}, nil
}

// arenaFallbackSpawnPosition is retained only for incomplete content catalogs.
func arenaFallbackSpawnPosition(binding game.GameplayBinding) raknet.Vector3 {
	position := raknet.Vector3{X: -8, Y: -2}
	if binding.Team >= 2 {
		position.X = 8
	}
	if binding.Slot%2 != 0 {
		position.Y = 2
	}
	return position
}

type arenaPlacement struct {
	position    raknet.Vector3
	orientation raknet.Quaternion
}

func arenaSpawnPlacement(
	program *Programs, binding game.GameplayBinding, group uint16, variantOffset int,
) arenaPlacement {
	spawns := program.ArenaSpawnGroup(binding.Level, group)
	if len(spawns) == 0 {
		return arenaPlacement{
			position:    arenaFallbackSpawnPosition(binding),
			orientation: raknet.Quaternion{W: 1},
		}
	}
	variant := (int(binding.Slot) + variantOffset) % len(spawns)
	spawn := spawns[variant]
	radians := float64(spawn.RotationDegrees) * math.Pi / 180
	position := raknet.Vector3{
		X: spawn.Position.X, Y: spawn.Position.Y, Z: spawn.Position.Z,
	}
	if len(spawns) == 1 && binding.ParticipantCount > 2 {
		partnerOffset := float32(-1.5)
		if binding.Slot%2 != 0 {
			partnerOffset = 1.5
		}
		position.X -= float32(math.Sin(radians)) * partnerOffset
		position.Y += float32(math.Cos(radians)) * partnerOffset
	}
	orientation := raknet.Quaternion{
		Z: float32(math.Sin(radians / 2)),
		W: float32(math.Cos(radians / 2)),
	}
	return arenaPlacement{position: position, orientation: orientation}
}

func (e *gameplaySessionRegistry) scheduleArenaCountdown(
	program *Programs, pool *modifierPool, gameID uint32, timestamp uint64, mesh *navigation.Mesh,
) error {
	if e == nil || e.timer == nil {
		return errors.New("arena countdown timer unavailable")
	}
	e.mutex.Lock()
	if e.isClosed {
		e.mutex.Unlock()
		return errors.New("arena countdown registry closed")
	}
	state := e.arenaMatches[gameID]
	if state != nil && (state.isCountdownScheduled || state.isCombatActive || state.result.isCompleted) {
		e.mutex.Unlock()
		return nil
	}
	readyCount := 0
	expectedCount := 0
	var binding game.GameplayBinding
	for _, candidate := range e.sessions {
		if candidate.binding.GameID != gameID || candidate.binding.Mode != game.ModeArena {
			continue
		}
		binding = candidate.binding
		expectedCount = int(candidate.binding.ParticipantCount)
		if candidate.stage.IsDungeon() && candidate.dungeonSetup.IsCommitted() {
			readyCount++
		}
	}
	if expectedCount == 0 || readyCount != expectedCount {
		e.mutex.Unlock()
		return nil
	}
	if state == nil {
		matchID, identityErr := newArenaMatchID()
		if identityErr != nil {
			e.mutex.Unlock()
			return fmt.Errorf("arenaMatchIdentity: %w", identityErr)
		}
		state = &arenaMatchState{navigation: mesh, effectPool: e.arenaEffectPools[gameID], result: arenaResultState{matchID: matchID, isRanked: binding.IsRanked}, random: sim.NewSimulatorRandom(
			binding.GameID ^ (binding.Difficulty << 24) ^ 0xa20e,
		)}
	}
	if state.effectPool == nil {
		state.effectPool = newAttachedEffectPool()
		e.arenaEffectPools[gameID] = state.effectPool
	}
	for key, member := range e.sessions {
		if member.binding.Mode != game.ModeArena || member.binding.GameID != gameID {
			continue
		}
		member.arenaEffectPool = state.effectPool
		e.sessions[key] = member
	}
	if state.navigation == nil {
		state.navigation = mesh
	}
	state.isCountdownScheduled = true
	for teamIndex := range state.variantOffsets {
		spawns := program.ArenaSpawnGroup(binding.Level, uint16(teamIndex+3))
		if len(spawns) > 1 {
			state.variantOffsets[teamIndex] = rand.IntN(len(spawns))
		}
	}
	e.arenaMatches[gameID] = state
	round := state.result.roundIndex
	startedAt := e.now()
	e.mutex.Unlock()
	job := arenaCountdownJob{
		registry: e, program: program, modifierPool: pool, gameID: gameID, logger: e.logger,
		match: state, round: round,
		timestamp: timestamp, startedAt: startedAt,
	}
	cancel, err := e.timer.Schedule(arenaOpeningDuration, job.execute)
	if err == nil && cancel == nil {
		err = errors.New("arena countdown cancellation unavailable")
	}
	if err != nil {
		if cancel != nil {
			cancel()
		}
		e.mutex.Lock()
		if e.arenaMatches[gameID] == state {
			state.isCountdownScheduled = false
		}
		e.mutex.Unlock()
		return fmt.Errorf("arenaCountdownSchedule: %w", err)
	}
	e.mutex.Lock()
	if e.arenaMatches[gameID] == state {
		state.cancel = cancel
	} else if cancel != nil {
		cancel()
	}
	e.mutex.Unlock()
	if e.logger != nil {
		e.logger.Printf(
			"RakNet Arena opening countdown game=%d level=%q pause_seconds=%.2f countdown_seconds=%.2f players=%d",
			gameID, binding.Level, arenaPreparationPauseDuration.Seconds(), arenaOpeningCountdownDuration.Seconds(), readyCount,
		)
	}
	return nil
}

func (e arenaCountdownJob) teleport() {
	if e.registry == nil {
		return
	}
	e.registry.mutex.Lock()
	state := e.registry.arenaMatches[e.gameID]
	if e.registry.isClosed || state != e.match || state == nil ||
		state.result.roundIndex != e.round || !state.isCountdownScheduled || state.isCombatActive {
		e.registry.mutex.Unlock()
		return
	}
	if !e.areTransferMembersCurrentLocked() {
		e.releaseTransferLocked(state)
		e.registry.mutex.Unlock()
		return
	}
	expectedCount := 0
	readyCount := 0
	for _, candidate := range e.registry.sessions {
		if candidate.binding.GameID != e.gameID || candidate.binding.Mode != game.ModeArena {
			continue
		}
		expectedCount = int(candidate.binding.ParticipantCount)
		if candidate.stage.IsDungeon() && candidate.dungeonSetup.IsCommitted() &&
			candidate.deployedObjectID != 0 {
			readyCount++
		}
	}
	if expectedCount == 0 || readyCount != expectedCount {
		e.releaseTransferLocked(state)
		e.registry.mutex.Unlock()
		if e.logger != nil {
			e.logger.Printf(
				"RakNet Arena opening countdown cancelled game=%d ready=%d expected=%d",
				e.gameID, readyCount, expectedCount,
			)
		}
		return
	}
	packets := make([][]byte, 0, 8)
	positions := make(map[string]raknet.Vector3)
	for sessionKey, candidate := range e.registry.sessions {
		if candidate.binding.GameID != e.gameID || candidate.binding.Mode != game.ModeArena ||
			!candidate.stage.IsDungeon() || candidate.deployedObjectID == 0 {
			continue
		}
		teamIndex := int(candidate.binding.Team) - 1
		if teamIndex < 0 || teamIndex >= len(state.variantOffsets) {
			continue
		}
		placement := arenaSpawnPlacement(
			e.program, candidate.binding, candidate.binding.Team+2,
			state.variantOffsets[teamIndex],
		)
		teleportPacket, err := raknet.MarshalApplication(raknet.ObjectTeleportMessage{
			ObjectID: candidate.deployedObjectID,
			Position: placement.position, Orientation: placement.orientation,
		})
		if err != nil {
			e.releaseTransferLocked(state)
			e.registry.mutex.Unlock()
			if e.logger != nil {
				e.logger.Printf("RakNet Arena combat teleport game=%d omitted: %v", e.gameID, err)
			}
			return
		}
		packets = append(packets, teleportPacket)
		arrivalPacket, err := arenaTeleportAnimation(candidate.deployedObjectID, "character_teleport_in", e.animationTimestamp(e.registry.now()))
		if err != nil {
			e.releaseTransferLocked(state)
			e.registry.mutex.Unlock()
			if e.logger != nil {
				e.logger.Printf("Arena arrival animation omitted game=%d: %v", e.gameID, err)
			}
			return
		}
		packets = append(packets, arrivalPacket)
		positions[sessionKey] = placement.position
	}
	if len(positions) != expectedCount {
		e.releaseTransferLocked(state)
		e.registry.mutex.Unlock()
		if e.logger != nil {
			e.logger.Printf(
				"RakNet Arena combat teleport cancelled game=%d placements=%d expected=%d",
				e.gameID, len(positions), expectedCount,
			)
		}
		return
	}
	now := e.registry.now()
	motions := make(map[string]*zoneaction.Motion, len(positions))
	for sessionKey, position := range positions {
		motion, err := zoneaction.NewMotion(toSimPosition(position), now)
		if err != nil {
			e.releaseTransferLocked(state)
			e.registry.mutex.Unlock()
			if e.logger != nil {
				e.logger.Printf(
					"RakNet Arena combat teleport game=%d omitted: %v", e.gameID, err,
				)
			}
			return
		}
		motions[sessionKey] = motion
	}
	for sessionKey, position := range positions {
		candidate := e.registry.sessions[sessionKey]
		candidate.playerMotion = motions[sessionKey]
		candidate.playerPosition = position
		e.registry.bindArenaMotionLocked(&candidate)
		candidate.queuePackets(packets)
		e.registry.sessions[sessionKey] = candidate
	}
	e.scheduleTransferLocked(state, e.activate)
	e.registry.mutex.Unlock()
}

func (e gameplayArenaRuntime) handle(packet raknet.Packet) ([][]byte, error) {
	command, err := raknet.DecodeArenaPlayerCommand(packet.Payload)
	if err != nil {
		e.logger.Printf(
			"RakNet Arena command rejected for %s payload=%x error=%v",
			packet.Address, packet.Payload, err,
		)
		return nil, nil
	}
	e.logger.Printf(
		"RakNet Arena command received from %s type=%d accepted=%t deck_id=%d",
		packet.Address, command.Type, command.IsAccepted, command.DeckID,
	)
	if e.registry == nil {
		return nil, nil
	}
	sessionKey := packet.Address.String()
	e.registry.mutex.RLock()
	peerSession, isFound := e.registry.sessions[sessionKey]
	e.registry.mutex.RUnlock()
	if !isFound || peerSession.binding.Mode != game.ModeArena {
		return nil, nil
	}
	switch command.Type {
	case raknet.ArenaPlayerEnterLobby:
		return e.enterLobby(packet.Address.String(), peerSession.binding.GameID)
	case raknet.ArenaPlayerEnterResults:
		return e.enterResults(packet.Address.String(), peerSession.binding.GameID)
	case raknet.ArenaPlayerAcceptMission:
		return e.acceptSquad(sessionKey, peerSession, command)
	}
	return nil, nil
}

func (r gameplayPendingRuntime) completeDeveloperArenaVictory(
	packet raknet.Packet, queuedSession gameplayPeerSession,
) ([][]byte, bool, error) {
	branchPacket, err := raknet.MarshalApplication(
		raknet.ArenaGameBranchMessage{IsAlternate: true},
	)
	if err != nil {
		return nil, false, fmt.Errorf("arenaVictoryBranch: %w", err)
	}
	sessionKey := packet.Address.String()
	r.registry.mutex.Lock()
	currentSession, isFound := r.registry.sessions[sessionKey]
	isCurrent := isFound && currentSession.generation == queuedSession.generation &&
		currentSession.binding.Mode == game.ModeArena &&
		currentSession.binding.Team != 0
	if !isCurrent {
		r.registry.mutex.Unlock()
		return nil, false, errors.New("arenaVictorySession: replaced")
	}
	winnerTeam := currentSession.binding.Team
	recipientCount := 0
	for candidateKey, candidate := range r.registry.sessions {
		if candidate.binding.GameID != currentSession.binding.GameID ||
			candidate.binding.Mode != game.ModeArena {
			continue
		}
		candidate.isArenaResultReady = true
		candidate.isArenaCombatActive = false
		candidate.arenaWinningTeam = uint32(winnerTeam)
		r.registry.clearActionLeasesLocked(
			candidateKey, candidate.transportGeneration,
		)
		if candidateKey != sessionKey {
			candidate.queuePackets([][]byte{branchPacket})
			recipientCount++
		}
		r.registry.sessions[candidateKey] = candidate
	}
	r.registry.completeArenaResultLocked(currentSession.binding.GameID, uint32(winnerTeam))
	// Developer victory explicitly ends the match, even before two natural wins.
	if match := r.registry.arenaMatches[currentSession.binding.GameID]; match != nil {
		match.result.isCompleted = true
	}
	r.registry.retireArenaForcePulsesLocked(currentSession.binding.GameID)
	r.registry.retireArenaClaymoresLocked(currentSession.binding.GameID)
	r.registry.retireArenaSpritesLocked(currentSession.binding.GameID)
	r.registry.retireArenaCombatPetsLocked(currentSession.binding.GameID)
	r.registry.retireArenaChargesLocked(currentSession.binding.GameID)
	r.registry.retireArenaGravityStormsLocked(currentSession.binding.GameID)
	r.registry.retireArenaSproutsLocked(currentSession.binding.GameID)
	r.registry.retireArenaInfectionsLocked(currentSession.binding.GameID)
	r.registry.retireArenaRidesLocked(currentSession.binding.GameID)
	r.registry.retireArenaQuantumBlinksLocked(currentSession.binding.GameID)
	r.registry.mutex.Unlock()
	if r.logger != nil {
		r.logger.Printf(
			"RakNet developer Arena victory selected game=%d user=%d team=%d peers=%d",
			currentSession.binding.GameID, currentSession.binding.UserID,
			winnerTeam, recipientCount,
		)
	}
	return [][]byte{branchPacket}, true, nil
}

func (e gameplayArenaRuntime) enterResults(
	sessionKey string, gameID uint32,
) ([][]byte, error) {
	e.registry.mutex.RLock()
	requester, isFound := e.registry.sessions[sessionKey]
	isReady := isFound && requester.binding.GameID == gameID &&
		requester.binding.Mode == game.ModeArena &&
		requester.isArenaResultReady && requester.arenaWinningTeam != 0
	if !isReady {
		e.registry.mutex.RUnlock()
		return nil, nil
	}
	result := e.arenaResultBodyLocked(gameID)
	e.registry.mutex.RUnlock()
	packet, err := raknet.MarshalApplication(raknet.ArenaResultsSnapshotMessage{
		Results: result,
	})
	if err != nil {
		return nil, fmt.Errorf("arenaResultsMarshal: %w", err)
	}
	if e.logger != nil {
		e.logger.Printf(
			"RakNet Arena results sent game=%d user=%d winning_team=%d",
			gameID, requester.binding.UserID, requester.arenaWinningTeam,
		)
	}
	return [][]byte{packet}, nil
}

func (e gameplayArenaRuntime) enterLobby(
	sessionKey string, gameID uint32,
) ([][]byte, error) {
	branchPacket, err := raknet.MarshalApplication(raknet.ArenaGameBranchMessage{})
	if err != nil {
		return nil, fmt.Errorf("arenaBranchMarshal: %w", err)
	}
	recipients := 0
	e.registry.mutex.Lock()
	for candidateKey, candidate := range e.registry.sessions {
		if candidateKey == sessionKey || candidate.binding.GameID != gameID ||
			candidate.binding.Mode != game.ModeArena ||
			candidate.isArenaLobbyTransitionSent {
			continue
		}
		candidate.isArenaLobbyTransitionSent = true
		candidate.queuePackets([][]byte{branchPacket})
		e.registry.sessions[candidateKey] = candidate
		recipients++
	}
	requester := e.registry.sessions[sessionKey]
	requester.isArenaLobbyTransitionSent = true
	requester.isArenaLobbyEntered = true
	e.registry.sessions[sessionKey] = requester
	e.registry.mutex.Unlock()
	if e.logger != nil {
		e.logger.Printf(
			"RakNet Arena lobby transition game_id=%d source=%s peers=%d",
			gameID, sessionKey, recipients,
		)
	}
	playerPackets, err := e.lobbyPlayerPackets(gameID)
	if err != nil {
		return nil, fmt.Errorf("arenaLobbyPlayers: %w", err)
	}
	snapshotPackets, err := e.lobbySnapshot(sessionKey, gameID)
	if err != nil {
		return nil, fmt.Errorf("arenaLobbySnapshot: %w", err)
	}
	return append(playerPackets, snapshotPackets...), nil
}

// prepareSelectedDecks starts loading only after the complete roster accepts.
func (e gameplayArenaRuntime) prepareSelectedDecks(
	requesterKey string, gameID uint32, isRetry bool,
) ([][]byte, error) {
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	bindingsByKey := make(map[string]game.GameplayBinding)
	var expectedMask uint32
	var readyMask uint32
	for candidateKey, candidate := range e.registry.sessions {
		binding := candidate.binding
		if binding.GameID != gameID || binding.Mode != game.ModeArena || binding.Slot >= 32 {
			continue
		}
		if binding.IsServerBot {
			candidate.isArenaSquadAccepted = true
			candidate.isArenaPreparationAcknowledged = true
			e.registry.sessions[candidateKey] = candidate
		}
		bindingsByKey[candidateKey] = binding
		expectedMask |= binding.PlayerMask
		if binding.SquadID != 0 && candidate.isArenaSquadAccepted {
			readyMask |= uint32(1) << binding.Slot
		}
	}
	if expectedMask == 0 || readyMask != expectedMask {
		return nil, nil
	}
	keys := make([]string, 0, len(bindingsByKey))
	for candidateKey := range bindingsByKey {
		keys = append(keys, candidateKey)
	}
	slices.SortFunc(keys, func(left, right string) int {
		return cmp.Compare(bindingsByKey[left].Slot, bindingsByKey[right].Slot)
	})
	for _, candidateKey := range keys {
		binding := bindingsByKey[candidateKey]
		err := binding.ConfigureDefenseDamage(e.ratingConversions)
		if err != nil {
			return nil, fmt.Errorf("arenaDefense[%d]: %w", binding.Slot, err)
		}
		candidate := e.registry.sessions[candidateKey]
		candidate.binding = binding
		e.registry.sessions[candidateKey] = candidate
	}
	isInitialPreparation := false
	for _, candidateKey := range keys {
		if !e.registry.sessions[candidateKey].isArenaPreparationSent {
			isInitialPreparation = true
			break
		}
	}
	packetsByKey := make(map[string][]byte, len(keys))
	for _, candidateKey := range keys {
		candidate := e.registry.sessions[candidateKey]
		if candidate.isArenaPreparationAcknowledged {
			continue
		}
		if isRetry {
			if isInitialPreparation && candidate.isArenaPreparationSent {
				continue
			}
			if !isInitialPreparation && candidateKey != requesterKey {
				continue
			}
		} else if candidate.isArenaPreparationSent {
			continue
		}
		packet, err := marshalZoneSetup(candidate.binding)
		if err != nil {
			return nil, fmt.Errorf("arenaSetup[%d]: %w", candidate.binding.Slot, err)
		}
		packetsByKey[candidateKey] = packet
	}
	var requesterPackets [][]byte
	preparedCount := 0
	for _, candidateKey := range keys {
		packet := packetsByKey[candidateKey]
		if len(packet) == 0 {
			continue
		}
		candidate := e.registry.sessions[candidateKey]
		candidate.isArenaPreparationSent = true
		if candidateKey == requesterKey {
			requesterPackets = append(requesterPackets, packet)
		} else {
			candidate.queuePackets([][]byte{packet})
		}
		e.registry.sessions[candidateKey] = candidate
		preparedCount++
	}
	if e.logger != nil && preparedCount != 0 && isInitialPreparation {
		e.logger.Printf(
			"RakNet Arena selected decks prepared game_id=%d players=%d mask=%#x",
			gameID, preparedCount, readyMask,
		)
	}
	return requesterPackets, nil
}

// lobbyPlayerPackets repeats the complete Arena player baseline immediately
// before the lobby snapshot. A peer can enter the Arena branch while its
// asynchronously queued roster is still in flight, but build 103 will retain
// the snapshot without constructing the lobby until every player is set up.
func (e gameplayArenaRuntime) lobbyPlayerPackets(gameID uint32) ([][]byte, error) {
	bindings := make([]game.GameplayBinding, 0, 6)
	readySlots := make(map[uint16]bool)
	e.registry.mutex.RLock()
	for _, candidate := range e.registry.sessions {
		if candidate.binding.GameID != gameID || candidate.binding.Mode != game.ModeArena {
			continue
		}
		bindings = append(bindings, candidate.binding)
		readySlots[candidate.binding.Slot] = candidate.isArenaSquadAccepted
	}
	e.registry.mutex.RUnlock()
	slices.SortFunc(bindings, func(left, right game.GameplayBinding) int {
		return cmp.Compare(left.Slot, right.Slot)
	})
	packets := make([][]byte, 0, len(bindings))
	for _, binding := range bindings {
		status := raknet.PlayerStatus{}
		if readySlots[binding.Slot] {
			status.Status = arenaLobbyReadyStatus
		}
		packet, err := marshalCampaignInitialPlayer(
			binding, status, campaignInitialOverdriveEnergy(binding),
		)
		if err != nil {
			return nil, fmt.Errorf("arenaPlayer[%d]: %w", binding.Slot, err)
		}
		packets = append(packets, packet)
	}
	return packets, nil
}

func (e gameplayArenaRuntime) lobbySnapshot(sessionKey string, gameID uint32) ([][]byte, error) {
	e.registry.mutex.RLock()
	requester, isFound := e.registry.sessions[sessionKey]
	if !isFound || requester.binding.GameID != gameID || requester.binding.Mode != game.ModeArena {
		e.registry.mutex.RUnlock()
		return nil, nil
	}
	result := e.arenaResultBodyLocked(gameID)
	for _, candidate := range e.registry.sessions {
		binding := candidate.binding
		if binding.GameID != gameID || binding.Mode != game.ModeArena ||
			binding.Slot >= 6 {
			continue
		}
		player := result.Player[binding.Slot]
		player.PlayerID = binding.UserID
		player.AvatarID = binding.AvatarID
		player.Team = uint8(binding.Team)
		result.Player[binding.Slot] = player
	}
	e.registry.mutex.RUnlock()
	packet, err := raknet.MarshalApplication(raknet.ArenaLobbySnapshotMessage{
		IsSquadSwapAllowed: !requester.isArenaPreparationSent,
		AreStatsAvailable:  result.CountA != 0 || result.CountB != 0,
		Results:            result,
	})
	if err != nil {
		return nil, fmt.Errorf("arenaLobbyMarshal: %w", err)
	}
	return [][]byte{packet}, nil
}
