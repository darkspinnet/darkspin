package blaze

import (
	"strings"
	"unicode"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/pvp"
)

func applyMatchmakingSetup(info *game.Info, session pvp.MatchmakingSession, publicCapacity uint16) {
	presentation := session.Presentation
	name := strings.TrimSpace(presentation.GameName)
	if name != "" && len(name) <= 127 && strings.IndexFunc(name, unicode.IsControl) < 0 &&
		!strings.ContainsRune(name, '<') {
		info.Name = name
	}
	info.Version = "5.3.0.103"
	info.Settings = presentation.Settings&0xffffffe4 | 0x104
	info.NetworkTopology = 1 // CLIENT_SERVER_DEDICATED
	info.Capacity = []uint32{uint32(publicCapacity), 0}
}
