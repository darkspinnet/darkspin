package game

import "strings"

const (
	PalaceLevel       = "tnx173_3"
	BattlegroundLevel = "scaldron_1_BG_arena"
)

// LevelAddons describes the maps available to one local server and its clients.
type LevelAddons struct {
	IsPalaceEnabled       bool
	IsBattlegroundEnabled bool
	IsTutorialEnabled     bool
}

// ResolveWarp keeps suffixes at the selection boundary. The client and director
// use the authored resource name after the server selects its catalog.
func (e LevelAddons) ResolveWarp(requested string) (string, bool) {
	name := strings.ToLower(requested)
	base := strings.TrimSuffix(name, "_127")
	switch {
	case strings.EqualFold(base, PalaceLevel):
		return PalaceLevel, e.IsPalaceEnabled
	case strings.EqualFold(base, BattlegroundLevel):
		return BattlegroundLevel, e.IsBattlegroundEnabled
	case strings.EqualFold(base, TutorialLevel):
		return TutorialLevel, e.IsTutorialEnabled
	case strings.EqualFold(base, TutorialDirectorLevel):
		if e.IsTutorialEnabled {
			return TutorialLevel, true
		}
		return TutorialDirectorLevel, base == name
	default:
		return requested, base == name
	}
}

func (e LevelAddons) allowsLevel(level string, mode Mode) bool {
	if mode == ModeTutorial && IsTutorialLevel(level) {
		return true
	}
	canonical, isAvailable := e.ResolveWarp(level)
	return isAvailable && strings.EqualFold(level, canonical)
}
