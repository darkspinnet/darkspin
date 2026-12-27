package gameplay

import (
	"fmt"

	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

func (e gameplayPendingRuntime) pollAffixAurasLocked(member *gameplayPeerSession, timestamp uint64) ([][]byte, error) {
	member.fightRegistry = e.registry
	e.registry.pollFightHistoryLocked(member, e.now().UTC())
	playerCount := member.zone.NPCParticipantCount()
	changes := member.zone.NPCs().RefreshAffixEffects(playerCount)
	packets, err := npcraknet.AffixChanges(changes)
	if err != nil {
		return nil, fmt.Errorf("affixChanges: %w", err)
	}
	for _, objectID := range member.zone.NPCs().RenewAbsorptionShields(e.now()) {
		shieldPackets, shieldErr := npcraknet.AbsorptionShieldGenerate(objectID)
		if shieldErr != nil {
			return nil, fmt.Errorf("shieldRenew: %w", shieldErr)
		}
		packets = append(packets, shieldPackets...)
	}
	mirrorChanges := member.zone.NPCs().RefreshAttributeMirrors()
	mirrorPackets, mirrorErr := npcraknet.AttributeMirrorChanges(mirrorChanges)
	if mirrorErr != nil {
		return nil, fmt.Errorf("mirrorChanges: %w", mirrorErr)
	}
	member.zone.NPCs().ConfirmAttributeMirrorChanges(mirrorChanges)
	packets = append(packets, mirrorPackets...)
	silencePackets, silenceErr := e.pollNativeSilenceAuraLocked(member, timestamp)
	if silenceErr != nil {
		return nil, fmt.Errorf("silenceAura: %w", silenceErr)
	}
	packets = append(packets, silencePackets...)
	allySilencePackets, allySilenceErr := e.pollNativeAllySilenceLocked(member, timestamp)
	if allySilenceErr != nil {
		return nil, fmt.Errorf("allySilenceAura: %w", allySilenceErr)
	}
	packets = append(packets, allySilencePackets...)
	drifterPackets, drifterErr := e.pollDrifterAuraLocked(member, timestamp)
	packets = append(packets, drifterPackets...)
	if drifterErr != nil && e.logger != nil {
		e.logger.Printf("Drifter aura poll failed: %v", drifterErr)
	}
	effects, buffs := member.zone.NPCs().PassiveChanges(e.now())
	for _, buff := range buffs {
		packet, buffErr := npcraknet.TimedPassive(buff, timestamp)
		if buffErr != nil {
			return nil, fmt.Errorf("timedPassive: %w", buffErr)
		}
		packets = append(packets, packet)
	}
	for _, effect := range effects {
		packet, effectErr := npcraknet.StalkerResurrectionStatus(effect)
		if effectErr != nil {
			return nil, fmt.Errorf("stalkerWindow: %w", effectErr)
		}
		packets = append(packets, packet)
	}
	if len(packets) == 0 {
		return nil, nil
	}
	for sessionKey, ally := range e.registry.sessions {
		if ally.zone != member.zone || ally.binding.UserID == member.binding.UserID {
			continue
		}
		ally.queuePackets(packets)
		e.registry.sessions[sessionKey] = ally
	}
	return packets, nil
}
