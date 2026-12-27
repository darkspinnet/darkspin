package gameplay

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/raknet"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// These authored casts select their own range/target admission. Do not make
// their availability depend on the ordinary attack's pursuit stop distance.
func (e campaignNPCActionRuntime) producePriorityNPCAbility(
	packet raknet.Packet, sessionKey string, generation uint64,
	source zonenpc.Snapshot, timestamp uint64,
) ([][]byte, bool, error) {
	if len(zonenpc.SupportSpells(source.Plan)) != 0 {
		return e.produceNPCSupport(packet, sessionKey, generation, source.Plan.ObjectID, timestamp)
	}
	if source.IsScenarioAIEnabled() && zonenpc.IsScaldronBasicBlinkNoun(source.Plan.NounName) {
		packets, err := e.produceScaldronBasicBlink(packet, sessionKey, generation, source.Plan.ObjectID, timestamp)
		if err != nil {
			return packets, true, fmt.Errorf("priorityScaldronBlink: %w", err)
		}
		return packets, true, nil
	}
	if source.NashiraFiendOwnerObjectID != 0 && source.IsScenarioAIEnabled() {
		return e.produceNashiraFiendPosition(packet, sessionKey, generation, source, timestamp)
	}
	_, isCitadelSpecialFour := zonenpc.CitadelSpecialFourRoboRepairProfile(source.Plan.NounName)
	if isCitadelSpecialFour && source.IsScenarioAIEnabled() {
		return e.produceCitadelSpecialFour(packet, sessionKey, generation, source.Plan.ObjectID, timestamp)
	}
	profile, isProfileFound := zonenpc.ActionProfileForPlan(source.Plan)
	if isProfileFound && profile.AbilityName == "VerdanthBasicPicky" && source.IsScenarioAIEnabled() {
		packets, err := e.produceEnemyCharge(packet, sessionKey, generation, source.Plan.ObjectID, timestamp)
		if err != nil {
			return packets, true, fmt.Errorf("priorityPicky: %w", err)
		}
		return packets, true, nil
	}
	if isProfileFound && profile.AbilityName == "NomadSpacetimeAgent_Cage" && source.IsScenarioAIEnabled() {
		return e.produceSpacetimeBlinkIfReady(packet, sessionKey, generation, source.Plan.ObjectID, timestamp)
	}
	_, isMendingTanglid := zonenpc.VerdanthSpecialTwoDirectHealProfile(source.Plan.NounName)
	if isMendingTanglid && source.IsScenarioAIEnabled() {
		packets, err := e.produceEnemyMelee(packet, sessionKey, generation, source.Plan.ObjectID, timestamp)
		if err != nil {
			return packets, true, fmt.Errorf("priorityMendingTanglid: %w", err)
		}
		return packets, true, nil
	}
	if isProfileFound && profile.AbilityName == "OozeMelee" && source.IsScenarioAIEnabled() {
		return e.produceVerdanthBasicOozeGrowth(packet, sessionKey, generation, source, timestamp)
	}
	if zonenpc.IsNashiraNoun(source.Plan.NounName) {
		packets, isHandled, err := e.produceNashiraSplit(sessionKey, generation, source, timestamp)
		if err != nil {
			return packets, true, fmt.Errorf("prioritySplit: %w", err)
		}
		if isHandled {
			return packets, true, nil
		}
		packets, isHandled, err = e.produceNashiraPanic(packet, sessionKey, generation, source.Plan.ObjectID, timestamp)
		if err != nil {
			return nil, false, fmt.Errorf("priorityPanic: %w", err)
		}
		if isHandled {
			return packets, true, nil
		}
		packets, isHandled, err = e.produceNashiraCurse(packet, sessionKey, generation, source.Plan.ObjectID, timestamp)
		if err != nil {
			return nil, false, fmt.Errorf("priorityCurse: %w", err)
		}
		if isHandled {
			return packets, true, nil
		}
		if source.IsScenarioAIEnabled() {
			step := campaignNPCFirstActionStep{runtime: e, packet: packet, sessionKey: sessionKey,
				generation: generation, objectID: source.Plan.ObjectID, actionGeneration: source.ActionGeneration, timestamp: timestamp}
			packets, err = step.produceNashiraPriority()
			if err != nil {
				return packets, true, fmt.Errorf("priorityNashira: %w", err)
			}
			return packets, true, nil
		}
		return nil, false, nil
	}
	if !isMerakPrioritySource(source) {
		return nil, false, nil
	}
	packets, err := e.produceMerakPriority(packet, sessionKey, generation, source, timestamp)
	if err != nil {
		return nil, true, fmt.Errorf("priorityMerak: %w", err)
	}
	return packets, true, nil
}
