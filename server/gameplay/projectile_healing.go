package gameplay

import (
	"fmt"
	"slices"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/zone"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

func (e campaignProjectileSchedule) applyDamageHealingLocked(
	sourceZone *zone.Zone, center game.Vec3, damage float32,
) ([][]byte, error) {
	if sourceZone == nil && e.binding.Mode != game.ModeArena || e.definition.Name != "SupportHealerBasic" ||
		e.definition.DamageHealingFraction <= 0 ||
		e.definition.HealingRadius <= 0 || damage <= 0 {
		return nil, nil
	}
	// The impact caller already validates flight ownership. Keep the accepted
	// source team/game even if its hero changed while the projectile travelled.
	sourceSession := gameplayPeerSession{binding: e.binding}
	sourceSession.zone = sourceZone
	random, err := e.runtime.registry.abilityRandomLocked(sourceSession)
	if err != nil {
		return nil, fmt.Errorf("supportBasicRandom: %w", err)
	}
	base := damage * e.definition.DamageHealingFraction
	roll := heroHealingRoll{random: random, creature: e.creature, definition: e.definition,
		tuning: e.runtime.program.Critical, difficulty: e.binding.Difficulty, minimum: base, maximum: base}
	packets := make([][]byte, 0)
	sessionKeys := make([]string, 0, len(e.runtime.registry.sessions))
	for sessionKey := range e.runtime.registry.sessions {
		sessionKeys = append(sessionKeys, sessionKey)
	}
	slices.Sort(sessionKeys)
	for _, sessionKey := range sessionKeys {
		targetSession := e.runtime.registry.sessions[sessionKey]
		if !isActivePartyRecipient(targetSession, sourceSession) || targetSession.deployedObjectID == 0 ||
			targetSession.deployedCreatureIndex >=
				uint32(len(targetSession.binding.Creatures)) ||
			targetSession.deployedHitPoint() <= 0 ||
			zonegeometry.Distance(
				center, game.Vec3(targetSession.playerPosition),
			) > e.definition.HealingRadius {
			continue
		}
		critical, rollErr := roll.resolve()
		if rollErr != nil {
			return nil, fmt.Errorf("supportBasicRoll: %w", rollErr)
		}
		healing, reductionErr := game.ApplyTargetHealingReduction(
			critical.Damage,
			targetSession.healingTargetProfile(targetSession.deployedCreatureIndex),
		)
		if reductionErr != nil {
			return nil, fmt.Errorf("supportBasicReduction: %w", reductionErr)
		}
		maximumHitPoint := targetSession.characterHitPointMaximum(
			targetSession.deployedCreatureIndex,
		)
		previousHitPoint := targetSession.deployedHitPoint()
		hitPoint := min(maximumHitPoint, previousHitPoint+healing)
		healedAmount := hitPoint - previousHitPoint
		if healing <= 0 {
			continue
		}
		overflowPackets, commitErr := targetSession.commitHeroHealing(targetSession.deployedCreatureIndex, previousHitPoint, hitPoint, healing)
		if commitErr != nil {
			return nil, fmt.Errorf("supportBasicCommit: %w", commitErr)
		}
		if sessionKey != e.sessionKey && targetSession.zone != nil {
			targetSession.zone.PublishHeroResourceTo(
				targetSession.binding.UserID, targetSession.generation,
			)
		}
		if sessionKey != e.sessionKey && e.binding.Mode != game.ModeArena {
			targetSession.queueCampaignPackets(overflowPackets)
		}
		healingPackets, marshalErr := supportHealerHealingPackets(
			e.sourceObjectID, targetSession.deployedObjectID, previousHitPoint,
			hitPoint, healing, critical.IsCritical,
		)
		if marshalErr != nil {
			return nil, fmt.Errorf("supportBasicMarshal: %w", marshalErr)
		}
		resourcePacket, resourceErr := targetSession.marshalCampaignCharacterResource(
			targetSession.deployedCreatureIndex,
		)
		if resourceErr != nil {
			return nil, fmt.Errorf("supportBasicResource: %w", resourceErr)
		}
		packets = append(packets, healingPackets...)
		packets = append(packets, resourcePacket)
		packets = append(packets, overflowPackets...)
		e.runtime.registry.sessions[sessionKey] = targetSession
		if e.binding.Mode == game.ModeArena {
			match := e.runtime.registry.arenaMatches[e.binding.GameID]
			if match != nil && match.isCombatActive {
				match.result.recordHealing(e.binding.UserID, targetSession.binding.UserID, healedAmount)
			}
		}
	}
	if e.binding.Mode == game.ModeArena {
		e.runtime.registry.queueArenaAbilityResourcesLocked(sourceSession, packets)
		healings, healErr := e.runtime.registry.healArenaCompanionsLocked(e.runtime, sourceSession, center, e.definition.HealingRadius, roll)
		if healErr != nil && e.runtime.logger != nil {
			e.runtime.logger.Printf("Arena Healing Shot companions failed: %v", healErr)
		}
		companionPackets, packetErr := arenaCompanionHealingPackets(e.sourceObjectID, healings)
		if packetErr != nil && e.runtime.logger != nil {
			e.runtime.logger.Printf("Arena Healing Shot companion presentation failed: %v", packetErr)
		}
		packets = append(packets, companionPackets...)
		return packets, nil
	}
	for _, companion := range sourceZone.Companion().Snapshots() {
		if !e.runtime.registry.isActivePartyCompanionLocked(companion, sourceSession) ||
			!companion.IsTargetable || companion.HitPoint <= 0 ||
			zonegeometry.Distance(center, companion.Position) >
				e.definition.HealingRadius {
			continue
		}
		critical, rollErr := roll.resolve()
		if rollErr != nil {
			return nil, fmt.Errorf("supportBasicCompanionRoll: %w", rollErr)
		}
		hitPoint := min(companion.MaximumHitPoint, companion.HitPoint+critical.Damage)
		healedAmount := hitPoint - companion.HitPoint
		if healedAmount <= 0 {
			continue
		}
		_, _, commitErr := sourceZone.Companion().SetHitPoint(
			companion.ObjectID, hitPoint,
		)
		if commitErr != nil {
			return nil, fmt.Errorf("supportBasicCompanionCommit: %w", commitErr)
		}
		healingPackets, marshalErr := supportHealerHealingPackets(
			e.sourceObjectID, companion.ObjectID, companion.HitPoint,
			hitPoint, critical.Damage, critical.IsCritical,
		)
		if marshalErr != nil {
			return nil, fmt.Errorf("supportBasicCompanionMarshal: %w", marshalErr)
		}
		resourcePacket, resourceErr := raknet.MarshalApplication(
			raknet.CombatantDataDeltaMessage{
				ObjectID: companion.ObjectID, HitPoints: hitPoint,
				IsHitPointChanged: true,
			},
		)
		if resourceErr != nil {
			return nil, fmt.Errorf("supportBasicCompanionResource: %w", resourceErr)
		}
		if companion.UserID != e.binding.UserID ||
			companion.PeerGeneration != e.generation {
			sourceZone.PublishCompanionResourceTo(
				companion.UserID, companion.PeerGeneration, companion.ObjectID,
			)
		}
		packets = append(packets, healingPackets...)
		packets = append(packets, resourcePacket)
	}
	return packets, nil
}

func isSupportHealerBasicImpactTarget(target zonenpc.Snapshot) bool {
	return target.Plan.IsFixture ||
		target.Faction == zonenpc.FactionNonPlayerAligned
}
