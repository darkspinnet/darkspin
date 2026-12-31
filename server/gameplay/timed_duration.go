package gameplay

import (
	"errors"
	"fmt"
	"time"

	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

// Chilled810 and SlowNova92 inherit SpeedTemplate453's native duration and
// IsDebuff descriptor. CryosBossShock, StalkerShock (chunk 422), the Strontium
// Fist taunt, and SleepModifier (chunk 300) own that same general descriptor.
// Homing Stun's snare (chunk 294) inherits IsDebuff from SpeedTemplate,
// while its stun (chunk 72) declares it directly.
// Entangle (chunk 211) and Rootmob (chunk 212) inherit IsDebuff from
// RootTemplate (chunk 281). VerdanthMeleeSlow (chunk 665) declares IsDebuff
// directly and resets the active duration on stack. The two modifiers of the
// Exploder Scarab, its daze and its stun, declare IsDebuff directly as well.
// The separate IsSlow debuff descriptor is not a general modifier descriptor
// and must not be substituted into duration projection.
func projectCampaignTimedModifierDuration(
	profile zonenpc.ActionProfile, member gameplayPeerSession, targetObjectID uint32,
) (time.Duration, error) {
	switch profile.ModifierName {
	case "Chilled", "SlowNovaModifier", "CryosBossShock", "StalkerShock",
		"CitadelSpecificTwo_TauntModifier", "SleepModifier",
		"CitadelSpecialTwo_Snare", "CitadelSpecialTwo_StunModifier",
		"EntangleModifier", "VerdanthBasicRootmobModifier", "VerdanthMeleeSlow",
		"CitadelMinionSuicide_Daze", "CitadelMinionSuicideStun":
	default:
		return profile.ModifierDuration, nil
	}
	if targetObjectID != member.deployedObjectID {
		return profile.ModifierDuration, nil
	}
	if member.deployedCreatureIndex >= uint32(len(member.binding.Creatures)) {
		return 0, errors.New("timed modifier recipient unavailable")
	}
	duration, err := projectRecipientModifierDuration(profile.ModifierDuration, 1<<5,
		member.binding.Creatures[member.deployedCreatureIndex], 0)
	if err != nil {
		return 0, fmt.Errorf("timedDuration: %w", err)
	}
	return duration, nil
}
