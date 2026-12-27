package gameplay

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zoneeffect "github.com/darkspinnet/darkspin/server/zone/effect"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const (
	graspingDeadRecipient uint8 = iota
	crushingDreadRecipient
	voodooCharmRecipient
	timeRavagerHasteRecipient
	gravityTempestSpeedRecipient
	targetLockRecipient
	sidekickRecipient
	rampantGrowthRecipient
	fireRavagerCounterRecipient
	chargeFieldRecipient
	overdriveChargeFieldRecipient
)

const passiveAuraDestructibleNPCType = 3

var passiveAuraRecipientGUIDs = [zoneeffect.HeroAuraCount]uint32{
	graspingDeadRecipient:         util.HashID("GraspingDeadDebuff"),
	crushingDreadRecipient:        util.HashID("CrushingDreadDebuff"),
	voodooCharmRecipient:          util.HashID("VoodooCharm"),
	timeRavagerHasteRecipient:     util.HashID("TimeRavagerHasteModifier"),
	gravityTempestSpeedRecipient:  util.HashID("GravityTempestProjectileSpeed"),
	targetLockRecipient:           util.HashID("TargetLock"),
	sidekickRecipient:             util.HashID("SidekickModifier"),
	rampantGrowthRecipient:        util.HashID("RampantGrowthBuff"),
	fireRavagerCounterRecipient:   util.HashID("FireRavagerStunCounter"),
	chargeFieldRecipient:          util.HashID("LightningTempest_PassiveCritBuff"),
	overdriveChargeFieldRecipient: util.HashID("LightningTempest_PassiveCritBuffOverdrive"),
}

type passiveAuraRecipient struct {
	objectID uint32
	aura     uint8
}

type passiveAuraStatus struct {
	sourceObjectID uint32
	stackCount     uint32
	rank           uint32
}

// Build-103 aura children are indefinite named modifiers. Tracking visible
// memberships per observer keeps their creates and removes ordered through
// normal delivery and supplies the current children after rejoin. The
// installed modifier supplies its own foot effect and status icon.
func (e gameplayPendingRuntime) pollPassiveAuraRecipientsLocked(member *gameplayPeerSession, timestamp uint64) error {
	if member.binding.IsServerBot {
		return nil
	}
	for _, batch := range member.pendingPacketBatches {
		if batch.isPassiveAuraPresentation {
			return nil
		}
	}
	recipients := make(map[passiveAuraRecipient]passiveAuraStatus)
	now := e.now()
	hasteKey := passiveAuraRecipient{objectID: member.deployedObjectID, aura: timeRavagerHasteRecipient}
	graspedKey := passiveAuraRecipient{objectID: member.deployedObjectID, aura: graspingDeadRecipient}
	previousHaste := timeRavagerMovementBonus(member.passiveAuraRecipients[hasteKey])
	previousGrasp := arenaGraspedMovementBuff(member.passiveAuraRecipients[graspedKey])
	var companionSpeedPackets map[uint32][]byte
	var companionSpeedErr error
	if member.binding.Mode == game.ModeArena {
		match := e.registry.arenaMatches[member.binding.GameID]
		if match != nil && match.result.roundIndex != member.passiveAuraArenaRound {
			member.passiveAuraRecipients = nil
			member.passiveAuraArenaRound = match.result.roundIndex
		}
		if match != nil && match.isCombatActive && member.isArenaCombatActive {
			e.arenaPassiveAuraRecipientsLocked(*member, now, recipients)
			companionSpeedPackets, companionSpeedErr = e.friendlyAuraRecipientsLocked(*member, now, recipients)
		}
	} else if member.zone != nil && member.stage.IsDungeon() && member.dungeonSetup.IsCommitted() && !member.isZoneTerminal() {
		e.campaignPassiveAuraRecipientsLocked(*member, now, recipients)
		companionSpeedPackets, companionSpeedErr = e.friendlyAuraRecipientsLocked(*member, now, recipients)
		for _, candidate := range e.registry.sessions {
			if candidate.zone == member.zone && candidate.isSidekickActive() && isActivePartyRecipient(candidate, *member) {
				recipients[passiveAuraRecipient{objectID: candidate.deployedObjectID, aura: sidekickRecipient}] = passiveAuraStatus{sourceObjectID: candidate.deployedObjectID}
			}
		}
	}
	if companionSpeedErr != nil {
		return fmt.Errorf("passiveAuraCompanionSpeed: %w", companionSpeedErr)
	}
	e.collectHeroPassiveCountersLocked(*member, now, recipients)
	if member.heroCharge != nil || member.heroQuantumBlink != nil || member.isHeroSelectionPending || member.isKnockbackActive(now) {
		previous := member.passiveAuraRecipients[hasteKey]
		if previous.sourceObjectID == 0 {
			delete(recipients, hasteKey)
		} else {
			recipients[hasteKey] = previous
		}
	}
	var packets [][]byte
	published := maps.Clone(member.passiveAuraRecipients)
	if published == nil {
		published = make(map[passiveAuraRecipient]passiveAuraStatus)
	}
	packetLimit := pendingPeerPacketLimit
	if previousHaste != timeRavagerMovementBonus(recipients[hasteKey]) {
		packetLimit--
	}
	if member.binding.Mode == game.ModeArena && previousGrasp != arenaGraspedMovementBuff(recipients[graspedKey]) {
		packetLimit--
	}
	for _, recipient := range sortedPassiveAuraRecipients(member.passiveAuraRecipients) {
		if len(packets) >= packetLimit {
			break
		}
		if recipients[recipient].sourceObjectID != 0 {
			continue
		}
		speedPacket := passiveAuraCompanionSpeedPacket(recipient, companionSpeedPackets)
		if speedPacket != nil && len(packets)+2 > packetLimit {
			break
		}
		instanceID, err := zoneeffect.HeroAuraModifierInstanceID(recipient.objectID, recipient.aura)
		if err != nil {
			return fmt.Errorf("passiveAuraRemoveID: %w", err)
		}
		packet, err := effectraknet.ModifierDelete(recipient.objectID, instanceID)
		if err != nil {
			return fmt.Errorf("passiveAuraRemove: %w", err)
		}
		packets = append(packets, packet)
		if speedPacket != nil {
			packets = append(packets, speedPacket)
		}
		delete(published, recipient)
	}
	for _, recipient := range sortedPassiveAuraRecipients(recipients) {
		if len(packets) >= packetLimit {
			break
		}
		previous := member.passiveAuraRecipients[recipient]
		status := recipients[recipient]
		if previous.sourceObjectID != 0 && previous.stackCount == status.stackCount && previous.rank == status.rank {
			continue
		}
		isRankChanged := previous.sourceObjectID != 0 && previous.rank != status.rank
		packetCount := 1
		if isRankChanged {
			packetCount++
		}
		speedPacket := passiveAuraCompanionSpeedPacket(recipient, companionSpeedPackets)
		if speedPacket != nil {
			packetCount++
		}
		if len(packets)+packetCount > packetLimit {
			break
		}
		instanceID, err := zoneeffect.HeroAuraModifierInstanceID(recipient.objectID, recipient.aura)
		if err != nil {
			return fmt.Errorf("passiveAuraCreateID: %w", err)
		}
		var packet []byte
		if previous.sourceObjectID == 0 || isRankChanged {
			packet, err = effectraknet.ModifierCreate(effectraknet.ModifierCreateRequest{
				SourceObjectID: status.sourceObjectID, TargetObjectID: recipient.objectID,
				ModifierID: passiveAuraRecipientGUIDs[recipient.aura], InstanceID: instanceID,
				Timestamp: timestamp, StackCount: status.stackCount, Rank: status.rank, IsIndefinite: true,
			})
		} else {
			packet, err = raknet.MarshalApplication(raknet.ModifierUpdatedMessage{
				TargetID: recipient.objectID, InstanceID: instanceID, StartMilliseconds: -1, StackCount: status.stackCount,
			})
		}
		if err != nil {
			return fmt.Errorf("passiveAuraUpsert: %w", err)
		}
		if isRankChanged {
			deleted, deleteErr := effectraknet.ModifierDelete(recipient.objectID, instanceID)
			if deleteErr != nil {
				return fmt.Errorf("passiveAuraRankRemove: %w", deleteErr)
			}
			packets = append(packets, deleted)
		}
		packets = append(packets, packet)
		if speedPacket != nil {
			packets = append(packets, speedPacket)
		}
		published[recipient] = status
	}
	isHasteChanged := previousHaste != timeRavagerMovementBonus(published[hasteKey])
	isGraspChanged := member.binding.Mode == game.ModeArena && previousGrasp != arenaGraspedMovementBuff(published[graspedKey])
	next := *member
	next.passiveAuraRecipients = published
	if isHasteChanged {
		nonCombatSpeed, combatSpeed := next.heroMovementSpeeds()
		packet, err := marshalHeroMovementSpeeds(next.deployedObjectID, nonCombatSpeed, combatSpeed)
		if err != nil {
			return fmt.Errorf("passiveHastePacket: %w", err)
		}
		packets = append(packets, packet)
	}
	if isGraspChanged {
		packet, err := next.marshalHeroSlowAttributes(next.deployedObjectID, next.enemyAttackSpeed(), next.enemyMovementSpeedBuff())
		if err != nil {
			return fmt.Errorf("passiveGraspPacket: %w", err)
		}
		packets = append(packets, packet)
	}
	if isHasteChanged || isGraspChanged {
		err := next.retimePassiveAuraMovement(now)
		if err != nil {
			return fmt.Errorf("passiveAuraMotion: %w", err)
		}
	}
	if len(packets) != 0 {
		// Keep this diff until its normal reliable delivery commits. If
		// movement packets overflow the observer's queue, it can still
		// remove every child previously published.
		member.nextPendingPacketID++
		member.pendingPacketBatches = append(member.pendingPacketBatches, pendingPeerPacketBatch{
			id: member.nextPendingPacketID, packets: packets, isPassiveAuraPresentation: true,
		})
		member.passiveAuraRecipients = published
	}
	return nil
}

func passiveAuraCompanionSpeedPacket(recipient passiveAuraRecipient, packets map[uint32][]byte) []byte {
	if recipient.aura != timeRavagerHasteRecipient {
		return nil
	}
	return packets[recipient.objectID]
}

func sortedPassiveAuraRecipients(recipients map[passiveAuraRecipient]passiveAuraStatus) []passiveAuraRecipient {
	keys := make([]passiveAuraRecipient, 0, len(recipients))
	for key := range recipients {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(first, second passiveAuraRecipient) int {
		if order := cmp.Compare(first.objectID, second.objectID); order != 0 {
			return order
		}
		return cmp.Compare(first.aura, second.aura)
	})
	return keys
}

// Build 103 chunk 448 attaches one Unique slow regardless of aggro owner.
// Prefer the strongest overlapping aura, as in the Arena recipient selection.
func (e *gameplaySessionRegistry) movementScaleLocked(member gameplayPeerSession, enemy zonenpc.Snapshot, at time.Time) float32 {
	if member.zone == nil || !zoneability.IsHostileTarget(enemy) || enemy.IsIntangibleAt(at) {
		return enemy.SlowScalesAt(at, 0).Movement
	}
	profile := enemy.Plan.NPCProfile
	if profile.NPCType == passiveAuraDestructibleNPCType ||
		!profile.IsClassKnown && profile.NounType == game.NounTypeDestructibleOrnament {
		return enemy.SlowScalesAt(at, 0).Movement
	}
	var rank uint32
	for _, source := range e.sessions {
		if source.zone != member.zone || source.isRejoinPending || !source.stage.IsDungeon() ||
			!source.dungeonSetup.IsCommitted() || source.deployedObjectID == 0 || source.isZoneTerminal() {
			continue
		}
		rank = max(rank, source.graspingDeadRank(&enemy.Plan, at))
	}
	if rank >= 3 {
		return enemy.SlowScalesAt(at, 0.4).Movement
	}
	if rank != 0 {
		return enemy.SlowScalesAt(at, graspingDeadSlow).Movement
	}
	return enemy.SlowScalesAt(at, 0).Movement
}

func (e gameplayPendingRuntime) campaignPassiveAuraRecipientsLocked(member gameplayPeerSession, now time.Time, recipients map[passiveAuraRecipient]passiveAuraStatus) {
	for target, source := range e.registry.voodooCharms.owners {
		if target.zone == member.zone && target.objectID != 0 && source.objectID != 0 {
			recipients[passiveAuraRecipient{objectID: target.objectID, aura: voodooCharmRecipient}] = passiveAuraStatus{sourceObjectID: source.objectID}
		}
	}
	var enemies []zonenpc.Snapshot
	for _, source := range e.registry.sessions {
		if source.zone != member.zone || source.isRejoinPending || !source.stage.IsDungeon() ||
			!source.dungeonSetup.IsCommitted() || source.isZoneTerminal() ||
			source.deployedObjectID == 0 || source.deployedHitPoint() <= 0 ||
			source.deployedCreatureIndex >= uint32(len(source.binding.Creatures)) {
			continue
		}
		passiveID := source.binding.Creatures[source.deployedCreatureIndex].PassiveAbility
		isGraspingDead := passiveID == util.HashID("GraspingDead") || source.hasBorrowedPassive(util.HashID("GraspingDead"), now)
		isCrushingDread := passiveID == util.HashID("CrushingDread") || source.hasBorrowedPassive(util.HashID("CrushingDread"), now)
		if !isGraspingDead && !isCrushingDread {
			continue
		}
		if enemies == nil {
			enemies = member.zone.NPCs().LiveSnapshots()
		}
		for _, enemy := range enemies {
			profile := enemy.Plan.NPCProfile
			isDestructible := profile.NPCType == passiveAuraDestructibleNPCType ||
				!profile.IsClassKnown && profile.NounType == game.NounTypeDestructibleOrnament
			if !zoneability.IsHostileTarget(enemy) || isDestructible || enemy.IsIntangibleAt(now) {
				continue
			}
			if isGraspingDead {
				key := passiveAuraRecipient{objectID: enemy.Plan.ObjectID, aura: graspingDeadRecipient}
				rank := source.graspingDeadRank(&enemy.Plan, now)
				previous := recipients[key]
				if rank > previous.rank || rank != 0 && rank == previous.rank && source.deployedObjectID < previous.sourceObjectID {
					recipients[key] = passiveAuraStatus{sourceObjectID: source.deployedObjectID, rank: rank}
				}
			}
			if isCrushingDread && source.crushingDreadAtDistance(enemy.Plan.AuraDistance(game.Vec3(source.playerPosition)), physicalDamageSource, now) > 0 {
				recipients[passiveAuraRecipient{objectID: enemy.Plan.ObjectID, aura: crushingDreadRecipient}] = passiveAuraStatus{sourceObjectID: source.deployedObjectID}
			}
		}
	}
}

func (e gameplayPendingRuntime) arenaPassiveAuraRecipientsLocked(member gameplayPeerSession, now time.Time, recipients map[passiveAuraRecipient]passiveAuraStatus) {
	graspingDeadID := util.HashID("GraspingDead")
	for _, source := range e.registry.sessions {
		if source.binding.Mode != game.ModeArena || source.binding.GameID != member.binding.GameID ||
			!source.isArenaCombatActive || source.isRejoinPending || source.deployedObjectID == 0 ||
			source.deployedHitPoint() <= 0 || source.deployedCreatureIndex >= uint32(len(source.binding.Creatures)) {
			continue
		}
		graspRank := uint32(0)
		if source.binding.Creatures[source.deployedCreatureIndex].PassiveAbility == graspingDeadID ||
			source.hasBorrowedPassive(graspingDeadID, now) {
			graspRank = 1
			if source.isOverdriveActiveAt(now) {
				graspRank = 3
			}
		}
		for _, target := range e.registry.sessions {
			if target.binding.Mode != game.ModeArena || target.binding.GameID != member.binding.GameID ||
				target.binding.Team == source.binding.Team || !target.isArenaCombatActive || target.isRejoinPending ||
				target.deployedObjectID == 0 || target.deployedHitPoint() <= 0 || target.isHeroIntangible(now) {
				continue
			}
			if source.crushingDreadReduction(target.arenaAuraPlan(&e.damage.npc.program), physicalDamageSource, now) > 0 {
				recipients[passiveAuraRecipient{objectID: target.deployedObjectID, aura: crushingDreadRecipient}] = passiveAuraStatus{sourceObjectID: source.deployedObjectID}
			}
			if graspRank > 0 {
				e.addArenaGraspedRecipient(source, target, graspRank, recipients)
			}
		}
	}
}

func (e gameplayPendingRuntime) addArenaGraspedRecipient(source, target gameplayPeerSession,
	rank uint32, recipients map[passiveAuraRecipient]passiveAuraStatus,
) {
	key := passiveAuraRecipient{objectID: target.deployedObjectID, aura: graspingDeadRecipient}
	previous := recipients[key]
	if previous.rank > rank || previous.rank == rank && previous.sourceObjectID < source.deployedObjectID {
		return
	}
	radius := float32(graspingDeadRadius)
	if rank >= 3 {
		radius = 12
	}
	plan := target.arenaAuraPlan(&e.damage.npc.program)
	if plan.AuraDistance(game.Vec3(source.playerPosition)) <= radius {
		recipients[key] = passiveAuraStatus{sourceObjectID: source.deployedObjectID, rank: rank}
	}
}

func arenaGraspedMovementBuff(status passiveAuraStatus) float32 {
	if status.sourceObjectID == 0 {
		return 0
	}
	if status.rank >= 3 {
		return -0.40
	}
	return -graspingDeadSlow
}
