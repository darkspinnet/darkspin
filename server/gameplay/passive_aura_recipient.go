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
)

const passiveAuraDestructibleNPCType = 3

var passiveAuraRecipientGUIDs = [...]uint32{
	util.HashID("GraspingDeadDebuff"),
	util.HashID("CrushingDreadDebuff"),
	util.HashID("VoodooCharm"),
	util.HashID("TimeRavagerHasteModifier"),
	util.HashID("GravityTempestProjectileSpeed"),
	util.HashID("TargetLock"),
	util.HashID("SidekickModifier"),
	util.HashID("RampantGrowthBuff"),
	util.HashID("FireRavagerStunCounter"),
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
	if member.binding.Mode == game.ModeArena {
		match := e.registry.arenaMatches[member.binding.GameID]
		if match != nil && match.result.roundIndex != member.passiveAuraArenaRound {
			member.passiveAuraRecipients = nil
			member.passiveAuraArenaRound = match.result.roundIndex
		}
		if match != nil && match.isCombatActive && member.isArenaCombatActive {
			e.arenaPassiveAuraRecipientsLocked(*member, now, recipients)
			e.friendlyAuraRecipientsLocked(*member, now, recipients)
		}
	} else if member.zone != nil && member.stage.IsDungeon() && member.dungeonSetup.IsCommitted() && !member.isZoneTerminal() {
		e.campaignPassiveAuraRecipientsLocked(*member, now, recipients)
		e.friendlyAuraRecipientsLocked(*member, now, recipients)
		for _, candidate := range e.registry.sessions {
			if candidate.zone == member.zone && candidate.isSidekickActive() && isActivePartyRecipient(candidate, *member) {
				recipients[passiveAuraRecipient{objectID: candidate.deployedObjectID, aura: sidekickRecipient}] = passiveAuraStatus{sourceObjectID: candidate.deployedObjectID}
			}
		}
	}
	e.collectHeroPassiveCountersLocked(*member, now, recipients)
	var packets [][]byte
	published := maps.Clone(member.passiveAuraRecipients)
	if published == nil {
		published = make(map[passiveAuraRecipient]passiveAuraStatus)
	}
	for _, recipient := range sortedPassiveAuraRecipients(member.passiveAuraRecipients) {
		if len(packets) >= pendingPeerPacketLimit {
			break
		}
		if recipients[recipient].sourceObjectID != 0 {
			continue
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
		delete(published, recipient)
	}
	for _, recipient := range sortedPassiveAuraRecipients(recipients) {
		if len(packets) >= pendingPeerPacketLimit {
			break
		}
		previous := member.passiveAuraRecipients[recipient]
		status := recipients[recipient]
		if previous.sourceObjectID != 0 && previous.stackCount == status.stackCount && previous.rank == status.rank {
			continue
		}
		isRankChanged := previous.sourceObjectID != 0 && previous.rank != status.rank
		if isRankChanged && len(packets)+2 > pendingPeerPacketLimit {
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
		published[recipient] = status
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
		isGraspingDead := passiveID == util.HashID("GraspingDead") || source.hasSoulLinkPassive(util.HashID("GraspingDead"), now)
		isCrushingDread := passiveID == util.HashID("CrushingDread") || source.hasSoulLinkPassive(util.HashID("CrushingDread"), now)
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
			if isGraspingDead && graspingDeadMovementSpeed(source, enemy.Plan.Position, 1) < 1 {
				recipients[passiveAuraRecipient{objectID: enemy.Plan.ObjectID, aura: graspingDeadRecipient}] = passiveAuraStatus{sourceObjectID: source.deployedObjectID}
			}
			if isCrushingDread && source.crushingDreadReduction(enemy.Plan.Position, physicalDamageSource, now) > 0 {
				recipients[passiveAuraRecipient{objectID: enemy.Plan.ObjectID, aura: crushingDreadRecipient}] = passiveAuraStatus{sourceObjectID: source.deployedObjectID}
			}
		}
	}
}

func (e gameplayPendingRuntime) arenaPassiveAuraRecipientsLocked(member gameplayPeerSession, now time.Time, recipients map[passiveAuraRecipient]passiveAuraStatus) {
	for _, source := range e.registry.sessions {
		if source.binding.Mode != game.ModeArena || source.binding.GameID != member.binding.GameID ||
			!source.isArenaCombatActive || source.isRejoinPending || source.deployedObjectID == 0 ||
			source.deployedHitPoint() <= 0 {
			continue
		}
		for _, target := range e.registry.sessions {
			if target.binding.Mode != game.ModeArena || target.binding.GameID != member.binding.GameID ||
				target.binding.Team == source.binding.Team || !target.isArenaCombatActive || target.isRejoinPending ||
				target.deployedObjectID == 0 || target.deployedHitPoint() <= 0 || target.isHeroIntangible(now) {
				continue
			}
			if source.crushingDreadReduction(game.Vec3(target.playerPosition), physicalDamageSource, now) > 0 {
				recipients[passiveAuraRecipient{objectID: target.deployedObjectID, aura: crushingDreadRecipient}] = passiveAuraStatus{sourceObjectID: source.deployedObjectID}
			}
		}
	}
}
