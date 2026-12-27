package gameplay

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/darkspinnet/darkspin/server/combat"
	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// These adapters are used only while holding the gameplay registry mutex.
// Snapshots are query projections; hits mutate the owning player's real squad.
type arenaAbilityTargets struct {
	runtime       campaignAbilityCommandRuntime
	source        gameplayPeerSession
	definition    sim.AbilityDefinition
	timestamp     uint64
	hits          map[uint32]arenaAbilityHit
	isEnvironment bool
}

type arenaAbilityHit struct {
	fireRavagerDamage float32
	isPeriodic        bool
	// The casting object can differ from the player's deployed hero at impact.
	sourceObjectID uint32
	flags          uint16
	packets        [][]byte
	memberKey      string
	generation     uint64
	isTeamDefeated bool
	isLethal       bool
	isGhostDodge   bool
}

func (e arenaAbilityTargets) member(objectID uint32) (string, gameplayPeerSession, bool) {
	for key, member := range e.runtime.registry.sessions {
		if member.binding.Mode != game.ModeArena || member.binding.GameID != e.source.binding.GameID ||
			(!e.isEnvironment && member.binding.Team == e.source.binding.Team) || !member.isArenaCombatActive ||
			!member.stage.IsDungeon() || member.deployedObjectID != objectID || member.deployedHitPoint() <= 0 {
			continue
		}
		return key, member, true
	}
	return "", gameplayPeerSession{}, false
}

func (e arenaAbilityTargets) isIntangible(objectID uint32, at time.Time) bool {
	if _, member, isFound := e.member(objectID); isFound {
		return member.isHeroIntangible(at)
	}
	match := e.runtime.registry.arenaMatches[e.source.binding.GameID]
	if match == nil || match.abilityWorld == nil || match.abilityWorld.companion == nil {
		return false
	}
	actor, isFound := match.abilityWorld.companion.Snapshot(objectID)
	return isFound && actor.IsIntangible
}

func (e arenaAbilityTargets) NPC(objectID uint32) (zonenpc.Snapshot, bool) {
	key, member, isFound := e.member(objectID)
	if !isFound {
		if target, isTrap := e.damageableTrapSnapshot(objectID); isTrap {
			return target, true
		}
		if target, isSprite := e.spriteSnapshot(objectID); isSprite {
			return target, true
		}
		return e.combatPetSnapshot(objectID)
	}
	err := member.advancePlayerPosition(e.runtime.now(), raknet.Vector3{})
	if err != nil {
		if e.runtime.logger != nil {
			e.runtime.logger.Printf("Arena ability target position unavailable object=%d: %v", objectID, err)
		}
		return zonenpc.Snapshot{}, false
	}
	e.runtime.registry.sessions[key] = member
	profile := game.CampaignNPCProfile{NounType: game.NounTypeCreature, FootprintRadius: member.deployedCampaignActorFootprintRadius(), IsTargetable: true}
	if member.deployedCreatureIndex < uint32(len(member.binding.Creatures)) {
		creature := member.binding.Creatures[member.deployedCreatureIndex]
		footprint, isFootprintFound := e.runtime.program.NavigationFootprintsByNoun[creature.Noun]
		if isFootprintFound {
			profile.ActorFootprint = &footprint
		}
	}
	return zonenpc.Snapshot{
		Plan: zonenpc.SpawnPlan{
			ObjectID: objectID, Position: game.Vec3(member.playerPosition),
			NPCProfile: profile,
		},
		HitPoint: member.deployedHitPoint(), ManaPoint: member.deployedManaPoint(),
		Faction: zonenpc.FactionNonPlayerAligned, IsPublished: true,
	}, true
}

// Stealth prevents acquisition but does not remove bodies from area or projectile contacts.
func (e arenaAbilityTargets) visibleSnapshots() []zonenpc.Snapshot {
	candidates := e.LiveSnapshots()
	snapshots := candidates[:0]
	for _, candidate := range candidates {
		if _, hero, isHero := e.member(candidate.Plan.ObjectID); isHero && hero.isArenaStealthed() {
			continue
		}
		snapshots = append(snapshots, candidate)
	}
	return snapshots
}

func (e arenaAbilityTargets) LiveSnapshots() []zonenpc.Snapshot {
	targets := make([]zonenpc.Snapshot, 0)
	for _, member := range e.runtime.registry.sessions {
		if member.binding.Mode != game.ModeArena || member.binding.GameID != e.source.binding.GameID {
			continue
		}
		target, isFound := e.NPC(member.deployedObjectID)
		if isFound {
			targets = append(targets, target)
		}
	}
	match := e.runtime.registry.arenaMatches[e.source.binding.GameID]
	if match != nil && match.abilityWorld != nil {
		for objectID := range match.abilityWorld.claymores {
			target, isFound := e.damageableTrapSnapshot(objectID)
			if isFound {
				targets = append(targets, target)
			}
		}
		for objectID := range match.abilityWorld.sprites {
			target, isFound := e.spriteSnapshot(objectID)
			if isFound {
				targets = append(targets, target)
			}
		}
		for objectID := range match.abilityWorld.combatPets {
			target, isFound := e.combatPetSnapshot(objectID)
			if isFound {
				targets = append(targets, target)
			}
		}
	}
	slices.SortFunc(targets, func(first, second zonenpc.Snapshot) int {
		return cmp.Compare(first.Plan.ObjectID, second.Plan.ObjectID)
	})
	return targets
}

func (e arenaAbilityTargets) HasCurseOrFear(objectID uint32, at time.Time) bool {
	key, member, isFound := e.member(objectID)
	if !isFound || key == "" {
		return false
	}
	return member.isEnemyFearActive(at) || member.isArenaHitCurseActive(at)
}

func (e *arenaAbilityTargets) Hit(req zonenpc.HitRequest) (zonenpc.DamageResult, error) {
	result, err := e.hitLocked(req)
	if err != nil {
		return result, fmt.Errorf("arenaHit: %w", err)
	}
	if result.Damage <= 0 || e.isEnvironment || req.SourceObjectID != e.source.deployedObjectID {
		return result, nil
	}
	for key, source := range e.runtime.registry.sessions {
		if !source.isTrapperStealthed || source.binding.Mode != game.ModeArena ||
			source.binding.GameID != e.source.binding.GameID || source.deployedObjectID != req.SourceObjectID {
			continue
		}
		packets, breakErr := source.breakTrapperStealth()
		if breakErr != nil && e.runtime.logger != nil {
			e.runtime.logger.Printf("Arena attacker stealth break failed: %v", breakErr)
		}
		e.runtime.registry.sessions[key] = source
		e.runtime.registry.queueArenaForcePulsePacketsLocked(source.binding.GameID, packets)
		break
	}
	return result, nil
}

func (e *arenaAbilityTargets) hitLocked(req zonenpc.HitRequest) (zonenpc.DamageResult, error) {
	if run, isFound := e.damageableTrap(req.TargetObjectID); isFound {
		return e.hitTrapLocked(run, req)
	}
	if run, actor, isFound := e.sprite(req.TargetObjectID); isFound {
		return e.hitSpriteLocked(run, actor, req)
	}
	if run, actor, isFound := e.combatPet(req.TargetObjectID); isFound {
		return e.hitCombatPetLocked(run, actor, req)
	}
	key, target, isFound := e.member(req.TargetObjectID)
	match := e.runtime.registry.arenaMatches[e.source.binding.GameID]
	if !isFound || match == nil || !match.isCombatActive {
		return zonenpc.DamageResult{}, errors.New("arena hit target unavailable")
	}
	now := e.runtime.now()
	defenseReq := combat.DefenseRequest{
		Damage: req.Damage, DamageSource: uint8(req.Metadata.DamageSource), DamageType: uint8(req.Metadata.DamageType),
		IsSourceKnown: e.definition.IsDamageSourceFound, IsTypeKnown: e.definition.IsDamageTypeFound,
		IsArea: req.IsArea, IsPeriodic: req.IsPeriodic,
		IsDirectAttack:      req.SourceObjectID != 0 && req.SourcePosition != nil && req.Metadata.DescriptorMask&(4|8|1<<18) == 0,
		IsProjectileContact: !req.IsArea && req.Metadata.DescriptorMask&4 == 0 && isGhostFormProjectile(e.definition),
	}
	flags, err := target.rollDefense(match.random, defenseReq, e.runtime.program.Critical)
	if err != nil {
		return zonenpc.DamageResult{}, fmt.Errorf("arenaHitDefense: %w", err)
	}
	if target.isHeroDamageImmune(now) {
		flags = 0x40
	}
	damage := e.runtime.registry.arenaDamageAfterReduction(target, e.source, &e.runtime.program, req.Damage,
		uint8(req.Metadata.DamageSource), req.SourceObjectID == e.source.deployedObjectID, now)
	damage = combat.ReduceIncomingDamage(damage, target.equipmentDefense(), defenseReq)
	if flags != 0 {
		damage = 0
	}
	if damage <= 0 && flags == 0 {
		flags = 0x40
	}
	shield, err := target.absorbTCShield(damage, now, e.runtime.effectPool)
	if err != nil {
		return zonenpc.DamageResult{}, fmt.Errorf("arenaHitShield: %w", err)
	}
	manaShield := target.prepareEquipmentManaShield(shield.Damage, match.random)
	shield.Damage, shield.Absorbed = manaShield.damage, shield.Absorbed+manaShield.absorbed
	previousHealth := target.deployedHitPoint()
	distribution, err := target.prepareSoulLinkDamage(shield.Damage)
	if err != nil {
		return zonenpc.DamageResult{}, fmt.Errorf("arenaHitSoulLink: %w", err)
	}
	damage = max(float32(0), min(distribution.activeDamage, previousHealth))
	health := previousHealth - damage
	creatureIndex := target.deployedCreatureIndex
	creature := target.binding.Creatures[creatureIndex]
	resourcePacket, err := raknet.MarshalApplication(raknet.LabsPlayerCharacterResourceMessage{
		PlayerSlot: uint8(target.binding.Slot), CreatureIndex: creatureIndex,
		Resource: raknet.LabsCharacterResource{Health: health, MaxHealth: target.characterHitPointMaximum(creatureIndex),
			Mana: manaShield.manaPoint, MaxMana: creature.PowerPoint},
	})
	if err != nil {
		return zonenpc.DamageResult{}, fmt.Errorf("arenaHitResource: %w", err)
	}
	healthPacket, err := raknet.MarshalApplication(raknet.CombatantDataDeltaMessage{
		ObjectID: req.TargetObjectID, HitPoints: health, IsHitPointChanged: true,
	})
	if err != nil {
		return zonenpc.DamageResult{}, fmt.Errorf("arenaHitHealth: %w", err)
	}
	var ghostPacket []byte
	isGhostDodge := flags == 0x20 && defenseReq.IsProjectileContact && !defenseReq.IsPeriodic && target.isGhostFormActive()
	if isGhostDodge {
		ghostPacket, err = ghostFormPassthroughPacket(req.TargetObjectID)
		if err != nil {
			return zonenpc.DamageResult{}, fmt.Errorf("arenaGhostEffect: %w", err)
		}
	}
	backupSquad := target.squad
	if len(distribution.shares) != 0 {
		stagedSquad, stageErr := target.squad.Clone()
		if stageErr != nil {
			return zonenpc.DamageResult{}, fmt.Errorf("arenaHitSquadStage: %w", stageErr)
		}
		backupSquad = stagedSquad
	}
	sharePackets, sharedDamage, err := distribution.commit(&target)
	if err != nil {
		if len(distribution.shares) != 0 {
			rollbackErr := target.squad.CommitClone(backupSquad)
			err = errors.Join(err, rollbackErr)
		}
		return zonenpc.DamageResult{}, fmt.Errorf("arenaHitSoulShare: %w", err)
	}
	manaPacket, err := manaShield.commit(&target)
	if err != nil {
		if len(distribution.shares) != 0 {
			rollbackErr := target.squad.CommitClone(backupSquad)
			err = errors.Join(err, rollbackErr)
		}
		return zonenpc.DamageResult{}, fmt.Errorf("arenaHitManaShield: %w", err)
	}
	attack := e.definition
	attack.DamageSource, attack.DamageType = req.Metadata.DamageSource, req.Metadata.DamageType
	attack.IsDamageTypeFound = req.Metadata.IsDamageTypeKnown
	deathState := target.heroCriticalDeathState(e.runtime.program.HeroCriticalDeathStates, attack,
		req.IsCritical && damage > 0 && health <= 0)
	transitions, err := target.applyArenaDamageHitPoints(health, e.timestamp, deathState)
	if err != nil {
		manaErr := manaShield.rollback(&target)
		err = errors.Join(err, manaErr)
		if len(distribution.shares) != 0 {
			rollbackErr := target.squad.CommitClone(backupSquad)
			err = errors.Join(err, rollbackErr)
		}
		return zonenpc.DamageResult{}, fmt.Errorf("arenaHitCommit: %w", err)
	}
	if health > 0 && damage > 0 {
		target.applyPassiveDamageTaken(now)
		e.runtime.queueEquipmentShockLocked(&target, req.SourceObjectID, req.Metadata.DescriptorMask, damage, match.random, e.timestamp)
		mantlePackets, mantleErr := target.presentHardenedMantle(e.runtime.registry, e.runtime.modifierPool, e.runtime.effectPool, e.timestamp)
		if mantleErr != nil {
			if e.runtime.logger != nil {
				e.runtime.logger.Printf("Arena Hardened Mantle presentation failed object=%d: %v", req.TargetObjectID, mantleErr)
			}
		}
		transitions = append(transitions, mantlePackets...)
	}
	privatePackets := arenaTargetPrivateTransitionPackets(transitions)
	target.queuePackets(privatePackets)
	var ghostSpeedPackets [][]byte
	if isGhostDodge {
		ghostSpeedPackets = e.runtime.registry.stackGhostSpeedLocked(&target)
	}
	e.runtime.registry.sessions[key] = target
	if !e.isEnvironment && health > 0 && damage > 0 {
		quantumErr := e.reserveArenaQuantumStateLocked(key, &target, req.SourceObjectID)
		if quantumErr != nil && e.runtime.logger != nil {
			e.runtime.logger.Printf("Arena Quantum State reaction reservation failed target=%d: %v", req.TargetObjectID, quantumErr)
		}
		sourceQuery := arenaAbilityTargets{runtime: e.runtime, source: target}
		sourceKey, source, isSourceFound := sourceQuery.member(req.SourceObjectID)
		if isSourceFound {
			quantumErr = e.reserveArenaQuantumStateLocked(sourceKey, &source, req.TargetObjectID)
			if quantumErr != nil && e.runtime.logger != nil {
				e.runtime.logger.Printf("Arena Quantum State reaction reservation failed source=%d: %v", req.SourceObjectID, quantumErr)
			}
		}
	}
	if req.Metadata.DescriptorMask&4 == 0 {
		e.runtime.registry.breakArenaSleepingCloudLocked(target.binding.GameID, req.TargetObjectID)
	}
	if health <= 0 {
		e.runtime.registry.retireArenaClaymoresForOwnerLocked(e.source.binding.GameID, req.TargetObjectID)
		e.runtime.registry.retireArenaSpritesForOwnerLocked(e.source.binding.GameID, req.TargetObjectID)
		e.runtime.registry.retireArenaCombatPetsForOwnerLocked(e.source.binding.GameID, req.TargetObjectID)
		e.runtime.registry.retireArenaChargeForOwnerLocked(e.source.binding.GameID, req.TargetObjectID)
		e.runtime.registry.retireArenaRideForOwnerLocked(e.source.binding.GameID, req.TargetObjectID)
		e.runtime.registry.retireArenaQuantumBlinkForOwnerLocked(e.source.binding.GameID, req.TargetObjectID)
		// Save the committed victim first: marker removal queues presentation
		// against the current session rather than an earlier local copy.
		e.runtime.registry.retireArenaForcePulseVictimLocked(e.source.binding.GameID, req.TargetObjectID)
	}
	match.recordRecentDamage(req.TargetObjectID, now, damage)
	resourcePackets := append(sharePackets, resourcePacket)
	if !e.isEnvironment {
		match.result.recordDamage(e.source.binding.UserID, target.binding.UserID, damage+sharedDamage, health <= 0)
		match.result.recordCombatExchange(e.source.binding.UserID, target.binding.UserID, damage, now)
		e.runtime.registry.queueArenaAbilityResourcesLocked(e.source, resourcePackets)
	} else if health <= 0 && damage > 0 {
		match.result.recordEnvironmentDeath(target.binding.UserID)
	}
	packets := append(shield.Packets, healthPacket)
	if manaPacket != nil {
		packets = append(packets, manaPacket)
	}
	packets = append(packets, resourcePackets...)
	if len(ghostPacket) != 0 {
		packets = append(packets, ghostPacket)
		packets = append(packets, ghostSpeedPackets...)
	}
	packets = append(packets, gameplayPeerPresentationPackets(transitions)...)
	if health <= 0 && damage > 0 {
		refreshes := e.runtime.registry.refreshArenaArborealMightLocked(target.binding.GameID,
			target.binding.Team, game.Vec3(target.playerPosition), now, e.timestamp)
		packets = append(packets, refreshes...)
	}
	if health > 0 && damage > 0 && target.deployedObjectID == req.TargetObjectID &&
		target.plasmaSentinelActive != nil {
		petPackets, petErr := e.runtime.npc.triggerPlasmaSentinelActive(&target, e.timestamp)
		if petErr != nil {
			if e.runtime.logger != nil {
				e.runtime.logger.Printf("Arena Pain Hounds trigger failed object=%d: %v", req.TargetObjectID, petErr)
			}
		} else {
			packets = append(packets, petPackets...)
			e.runtime.registry.sessions[key] = target
		}
	}
	var fireRavagerDamage float32
	if !e.isEnvironment && e.runtime.fireRavagerPacket != nil && req.SourceObjectID == e.source.deployedObjectID && health > 0 {
		fireRavagerDamage = shield.Damage
	}
	e.hits[req.TargetObjectID] = arenaAbilityHit{
		fireRavagerDamage: fireRavagerDamage,
		isPeriodic:        req.IsPeriodic || req.Metadata.DescriptorMask&4 != 0,
		sourceObjectID:    req.SourceObjectID,
		flags:             flags, packets: packets, memberKey: key, generation: target.generation,
		isTeamDefeated: target.isZoneGameOver(),
		isLethal:       health <= 0 && damage > 0,
		isGhostDodge:   isGhostDodge,
	}
	if !e.isEnvironment {
		e.runtime.queueArenaThornLocked(key, target, req.SourceObjectID, req.Metadata.DescriptorMask, damage, now, e.timestamp)
		if health > 0 && damage > 0 && !req.IsPeriodic && req.Metadata.DescriptorMask&4 == 0 {
			sourceQuery := arenaAbilityTargets{runtime: e.runtime, source: target}
			_, source, isSourceFound := sourceQuery.member(req.SourceObjectID)
			if isSourceFound {
				poisonErr := e.applyArenaRavagerPoisonLocked(source, req.TargetObjectID, now, nil)
				if poisonErr != nil && e.runtime.logger != nil {
					e.runtime.logger.Printf("Arena Viper passive failed source=%d target=%d: %v", req.SourceObjectID, req.TargetObjectID, poisonErr)
				}
			}
		}
	}
	return zonenpc.DamageResult{
		ObjectID: req.TargetObjectID, PreviousHealth: previousHealth, HitPoint: health,
		Damage: damage, ResolvedDamage: shield.Damage, AbsorbedDamage: shield.Absorbed,
		IsDefeated: health <= 0, IsDamageImmune: flags != 0,
	}, nil
}

// finish runs after releasing the registry mutex. Round completion follows all
// hit publications and checks the whole opposing team, including reserve slots.
func (e arenaAbilityTargets) finish() {
	for objectID, hit := range e.hits {
		if hit.fireRavagerDamage > 0 {
			result := zoneability.AreaResult{Definition: e.definition, ActivationID: e.runtime.damage.activationID,
				Damage: zonenpc.DamageResult{ObjectID: objectID, ResolvedDamage: hit.fireRavagerDamage}}
			hit.fireRavagerDamage = 0
			e.hits[objectID] = hit
			packet := *e.runtime.fireRavagerPacket
			packets, err := e.runtime.damage.applyFireRavagerStun(packet, packet.Address.String(), e.source.generation, hit.sourceObjectID, e.timestamp, result)
			if err != nil && e.runtime.logger != nil {
				e.runtime.logger.Printf("Arena Krel stun failed target=%d: %v", objectID, err)
			}
			if len(packets) > 0 {
				e.runtime.registry.mutex.Lock()
				e.runtime.registry.queueArenaForcePulsePacketsLocked(e.source.binding.GameID, packets)
				e.runtime.registry.mutex.Unlock()
			}
		}
		if hit.isLethal {
			hit.isLethal = false
			e.hits[objectID] = hit
			e.runtime.registry.mutex.Lock()
			e.runtime.registry.applyArenaKillPassiveLocked(e.source, hit.sourceObjectID)
			e.runtime.registry.mutex.Unlock()
		}
		if hit.isTeamDefeated {
			e.runtime.commitArenaVictory(e.source.binding.GameID, uint32(e.source.binding.Team), hit.memberKey, hit.generation)
		}
	}
}

func (e arenaAbilityTargets) packets(results []zoneability.AreaResult) ([][]byte, error) {
	packets := make([][]byte, 0)
	for _, result := range results {
		hit := e.hits[result.Damage.ObjectID]
		flags := uint16(1)
		if result.Damage.IsDefeated {
			flags |= 4
		}
		if result.IsCritical {
			flags |= 8
		}
		if hit.isPeriodic {
			flags |= 0x200
		}
		if hit.flags != 0 {
			flags = hit.flags
		}
		packet, err := raknet.MarshalApplication(raknet.DamageCombatEventMessage{
			Flags: flags, DeltaHealth: result.Damage.Damage, TargetID: result.Damage.ObjectID,
			SourceID: hit.sourceObjectID, IntegerHPChange: -int32(result.Damage.Damage),
		})
		if err != nil {
			return nil, fmt.Errorf("arenaAreaEvent: %w", err)
		}
		if result.Damage.AbsorbedDamage > 0 {
			packet, err = shieldCombatEvent(hit.sourceObjectID, result.Damage.ObjectID,
				result.Damage.Damage, result.Damage.AbsorbedDamage, result.Damage.HitPoint, result.IsCritical && hit.flags == 0)
			if err != nil {
				return nil, fmt.Errorf("arenaAreaAbsorb: %w", err)
			}
		}
		packets = append(packets, packet)
		packets = append(packets, hit.packets...)
	}
	return packets, nil
}

func (e arenaAbilityTargets) packetsWithEffects(results []zoneability.AreaResult,
	effect func(zoneability.AreaResult) ([]byte, error), isEffectAfterDamage bool,
) ([][]byte, error) {
	packets := make([][]byte, 0)
	for _, result := range results {
		var effectPacket []byte
		var err error
		if effect != nil && !e.hits[result.Damage.ObjectID].isGhostDodge {
			effectPacket, err = effect(result)
			if err != nil {
				return nil, fmt.Errorf("arenaImpact: %w", err)
			}
		}
		if len(effectPacket) != 0 && !isEffectAfterDamage {
			packets = append(packets, effectPacket)
		}
		hitPackets, hitErr := e.packets([]zoneability.AreaResult{result})
		if hitErr != nil {
			return nil, fmt.Errorf("arenaHit: %w", hitErr)
		}
		packets = append(packets, hitPackets...)
		if len(effectPacket) != 0 && isEffectAfterDamage {
			packets = append(packets, effectPacket)
		}
	}
	return packets, nil
}

func (e *gameplaySessionRegistry) abilityTargetsLocked(runtime campaignAbilityCommandRuntime, member gameplayPeerSession,
	definition sim.AbilityDefinition, timestamp uint64,
) zoneability.DamageTargets {
	if member.binding.Mode == game.ModeArena {
		return &arenaAbilityTargets{runtime: runtime, source: member, definition: definition,
			timestamp: timestamp, hits: make(map[uint32]arenaAbilityHit)}
	}
	return zoneability.CampaignTargets{Session: member.zone.NPCs()}
}

func (e arenaAbilityTargets) RecentDamage(objectID uint32, now time.Time) float32 {
	match := e.runtime.registry.arenaMatches[e.source.binding.GameID]
	if match == nil {
		return 0
	}
	total := float32(0)
	for _, hit := range match.recentDamages[objectID] {
		if hit.at.After(now.Add(-10*time.Second)) && !hit.at.After(now) {
			total += hit.amount
		}
	}
	return total
}

type arenaRecentDamage struct {
	at     time.Time
	amount float32
}

func (e *arenaMatchState) recordRecentDamage(objectID uint32, now time.Time, amount float32) {
	if amount <= 0 {
		return
	}
	if e.recentDamages == nil {
		e.recentDamages = make(map[uint32][]arenaRecentDamage)
	}
	hits := e.recentDamages[objectID]
	first := 0
	for first < len(hits) && !hits[first].at.After(now.Add(-10*time.Second)) {
		first++
	}
	e.recentDamages[objectID] = append(hits[first:], arenaRecentDamage{at: now, amount: amount})
}
