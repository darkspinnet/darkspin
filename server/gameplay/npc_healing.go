package gameplay

import (
	"errors"
	"fmt"
	"math"

	"github.com/darkspinnet/darkspin/server/sim"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// projectNPCHealing is for an authored HealDamage call with its ordinary
// non-player scaling enabled. Direct resource grants and resurrection use
// their existing paths. The recipient applies healing reduction after this.
func (e campaignNPCActionRuntime) projectNPCHealing(member gameplayPeerSession, sourceID uint32, profile zonenpc.ActionProfile) (float32, error) {
	minimum := float64(profile.MinimumHealing)
	maximum := float64(max(profile.MinimumHealing, profile.MaximumHealing))
	if member.zone == nil || minimum <= 0 || math.IsNaN(minimum) || math.IsNaN(maximum) || math.IsInf(maximum, 0) {
		return 0, errors.New("invalid npc healing inputs")
	}
	source, isFound := member.zone.NPCs().NPC(sourceID)
	if !isFound {
		return 0, errors.New("npc healer unavailable")
	}
	random := member.zone.NPCRandom()
	if random == nil {
		return 0, errors.New("npc healing random unavailable")
	}
	// Build 103 9E5D10 makes the float range draw even for fixed endpoints,
	// then multiplies by 9CE9B0 (party size) and 9E5A20 (difficulty).
	amount := float32(minimum + (maximum-minimum)*random.Float64())
	projected, err := sim.ProjectNonPlayerDamageForParty(amount, member.binding.Difficulty, member.binding.StarLevel,
		member.zone.NPCParticipantCount(), e.program.Difficulty)
	if err != nil {
		return 0, fmt.Errorf("npcHealingScale: %w", err)
	}
	// Build 103 0x9e5e18 rolls the initiator's critical after both scaling factors.
	critical, err := sim.ResolveNonPlayerCriticalDamage(random, projected,
		sim.CriticalProfile{Rating: source.EffectiveCriticalRating()}, e.program.Critical)
	if err != nil {
		return 0, fmt.Errorf("npcHealCritical: %w", err)
	}
	return critical.Damage, nil
}
