package contentsqlite

import (
	"strings"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/util"
)

func campaignNativeNavigationMode(nounName string, modesByInstance map[uint32]game.NativeNavigationMode) game.NativeNavigationMode {
	// Installed DBPF noun instances hash the stem, unlike full noun-name
	// wire IDs. A missing exact noun remains Unknown, including fallbacks.
	stem := strings.TrimSuffix(strings.ToLower(nounName), ".noun")
	return modesByInstance[util.HashID(stem)]
}
