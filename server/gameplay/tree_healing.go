package gameplay

import (
	"fmt"
	"slices"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/sporenet"
)

// Called with the registry locked. Resolve each resource through its owning
// session: global object IDs are not local squad indexes in multiplayer.
func (e treeOfLifeSchedule) healPartyLocked(
	caster *gameplayPeerSession, pulse sim.AreaPulseIntent,
) ([]zoneSquadHealing, [][]byte, error) {
	random, err := e.runtime.registry.abilityRandomLocked(*caster)
	if err != nil {
		return nil, nil, fmt.Errorf("treeRandom: %w", err)
	}
	roll := heroHealingRoll{random: random, creature: e.creature, definition: e.definition,
		tuning: e.runtime.program.Critical, difficulty: caster.binding.Difficulty,
		minimum: pulse.HealingMinimum, maximum: pulse.HealingMaximum}
	// Chunk 460 passes IsHoT only for the periodic HealDamage calls.
	if pulse.IsFinalHealing {
		roll.definition.DescriptorMask = 0
	}
	healings := make([]zoneSquadHealing, 0)
	packets := make([][]byte, 0)
	sessionKeys := make([]string, 0, len(e.runtime.registry.sessions))
	for sessionKey := range e.runtime.registry.sessions {
		sessionKeys = append(sessionKeys, sessionKey)
	}
	slices.Sort(sessionKeys)
	for _, sessionKey := range sessionKeys {
		candidate := e.runtime.registry.sessions[sessionKey]
		if sessionKey == e.sessionKey {
			candidate = *caster
		}
		if !isActivePartyRecipient(candidate, *caster) {
			continue
		}
		memberHealings := make([]zoneSquadHealing, 0)
		isCampaign := candidate.binding.Mode == game.ModeChain
		isInRange := isInsideZoneTrigger(candidate.playerPosition, raknet.Vector3(pulse.Position), pulse.Radius)
		if isCampaign {
			isInRange = game.Vec3(candidate.playerPosition).Sub(game.Vec3(pulse.Position)).Length() < pulse.Radius+candidate.deployedSpatialRadius()
		}
		if isInRange {
			var err error
			memberHealings, err = candidate.healLivingZoneSquadScaled(0, &roll, true)
			if err != nil {
				return nil, nil, fmt.Errorf("treeSquad: %w", err)
			}
		}
		companionHealings := make([]zoneSquadHealing, 0)
		if candidate.zone != nil {
			var healErr error
			companionHealings, healErr = candidate.healLivingZoneCompanions(roll, raknet.Vector3(pulse.Position), pulse.Radius, e.runtime.now())
			if healErr != nil {
				return nil, nil, fmt.Errorf("treeCompanions: %w", healErr)
			}
		}
		memberHealings = append(memberHealings, companionHealings...)
		received := sporenet.PlayerStatDelta{}
		for _, healed := range memberHealings {
			var packet []byte
			var err error
			if healed.isCompanion {
				packet, err = raknet.MarshalApplication(raknet.CombatantDataDeltaMessage{
					ObjectID: healed.objectID, HitPoints: healed.hitPoint, IsHitPointChanged: true,
				})
			} else {
				packet, err = candidate.marshalCampaignCharacterResource(healed.creatureIndex)
			}
			if err != nil {
				return nil, nil, fmt.Errorf("treeResource: %w", err)
			}
			packets = append(packets, packet)
			received.PVEHealingReceived += float64(healed.amount)
		}
		if candidate.binding.Mode == game.ModeArena {
			match := e.runtime.registry.arenaMatches[candidate.binding.GameID]
			if match != nil && match.isCombatActive {
				for _, healed := range memberHealings {
					match.result.recordHealing(caster.binding.UserID, candidate.binding.UserID, healed.amount)
				}
			}
		} else {
			candidate.queueStatDelta(received)
		}
		if sessionKey == e.sessionKey {
			*caster = candidate
		} else {
			e.runtime.registry.sessions[sessionKey] = candidate
			if len(memberHealings) != 0 && candidate.zone != nil {
				candidate.zone.PublishHeroResourceTo(candidate.binding.UserID, candidate.generation)
				for _, healed := range companionHealings {
					candidate.zone.PublishCompanionResourceTo(candidate.binding.UserID, candidate.generation, healed.objectID)
				}
			}
		}
		healings = append(healings, memberHealings...)
	}
	if caster.binding.Mode == game.ModeArena {
		companionHealings, healErr := e.runtime.registry.healArenaCompanionsLocked(e.runtime, *caster, game.Vec3(pulse.Position), pulse.Radius, roll)
		if healErr != nil && e.runtime.logger != nil {
			e.runtime.logger.Printf("Arena Tree of Life companions failed: %v", healErr)
		}
		for _, healed := range companionHealings {
			healings = append(healings, healed.zoneSquadHealing)
			packet, packetErr := arenaCompanionHealthPacket(healed.zoneSquadHealing)
			if packetErr != nil {
				return healings, packets, fmt.Errorf("arenaTreeCompanionResource: %w", packetErr)
			}
			packets = append(packets, packet)
		}
	}
	return healings, packets, nil
}
