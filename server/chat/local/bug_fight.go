package local

import (
	"fmt"
	"io"

	"github.com/darkspinnet/darkspin/server/chat"
)

func addBugFightText(w io.Writer, fights []chat.BugFight) error {
	if len(fights) == 0 {
		return nil
	}
	_, err := fmt.Fprintln(w, "\nRecent boss/captain encounters (oldest first; bounded HP samples, not a full replay)")
	if err != nil {
		return fmt.Errorf("fightHeading: %w", err)
	}
	for _, fight := range fights {
		_, err = fmt.Fprintf(w, "Fight: %s [%s] %s (%s), object=%d encounter=%d game=%d seed=%016x difficulty=%d party=%d replay=%t noreplay=%t godmode=%t\nHP: %.3f / %.3f; first maximum=%.3f; pre-modifier maximum=%.3f; damage=%.3f absorbed=%.3f hits=%d immune_hits=%d\nObserved: %s to %s; first_damage=%s last_damage=%s defeated=%s\nHero: %s, level=%d; NPC rank=%d type=%d affixes=%q; samples=%d\n",
			fight.Mission.Label, fight.Mission.Asset, fight.DisplayName, fight.NounName,
			fight.ObjectID, fight.EncounterID, fight.GameID, fight.RunSeed, fight.Mission.Difficulty,
			fight.PartyCount, fight.IsReplayRandomized, fight.IsNoReplay, fight.IsGodModeEnabled,
			fight.HitPoint, fight.MaximumHitPoint, fight.FirstMaximumHitPoint, fight.PreModifierMaximumHitPoint,
			fight.TotalDamage, fight.AbsorbedDamage, fight.HitCount, fight.ImmuneHitCount,
			fight.FirstObservedAt, fight.LastObservedAt, fight.FirstDamageAt, fight.LastDamageAt, fight.DefeatedAt,
			fight.HeroName, fight.HeroLevel, fight.NPCRank, fight.NPCType, fight.AffixNames, len(fight.Samples))
		if err != nil {
			return fmt.Errorf("fightSummary: %w", err)
		}
	}
	return nil
}
