package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image/png"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/darkspinnet/darkspin/content/dbpf"
	"github.com/darkspinnet/darkspin/server/util"
)

// Launcher patches supply the suggestion when no patch manifest overrides it.
const releaseSuggestedSkin = "holiday"

func isLauncherSkin(skin string) bool {
	theme, artwork, isNumbered := strings.Cut(skin, "-")
	switch theme {
	case "default", "game", "mission", "holiday", "holographic", "invasion", "squad":
		return !isNumbered
	}
	count := len(launcherArtIDs(theme))
	if !isNumbered {
		return count > 0
	}
	return len(artwork) == 1 && artwork[0] >= '1' && int(artwork[0]-'0') <= count
}

// Keep the build-103 artwork order stable for saved selections.
func launcherArtIDs(theme string) []uint32 {
	switch theme {
	case "classic":
		ids := make([]uint32, 9)
		for i := range ids {
			ids[i] = util.HashID("moodimage" + strconv.Itoa(i))
		}
		return ids
	case "planetary":
		return []uint32{0xc19af429, 0x5a6d8083, 0xabf2a013, 0x5cf50ddb, 0x42a2f43d, 0x32296b04, 0xb15e4098}
	case "armory":
		return []uint32{0x60dd87aa, 0x1a7f1e64, 0x4a8bd239, 0xf8245e21, 0xdaf2d7e8}
	case "nemesis":
		return []uint32{0x4d34a59f, 0x6ef3f890, 0x4820aefc, 0x3f8cd061, 0xffa2995c}
	case "nebula":
		return []uint32{0x06f61e07, 0x3112299c, 0x721e26c5}
	}
	return nil
}

// SetLauncherSkin saves the launcher appearance independently of game settings.
func (e *App) SetLauncherSkin(skin string) error {
	if skin != "suggested" && !isLauncherSkin(skin) {
		return fmt.Errorf("skinSave: unknown skin")
	}
	paths, err := e.spinnerPaths()
	if err != nil {
		return fmt.Errorf("skinPath: %w", err)
	}
	err = writeLauncherConfigLine(paths.configPath, "skin", "skin = "+strconv.Quote(skin))
	if err != nil {
		return fmt.Errorf("skinSave: %w", err)
	}
	return nil
}

// GetGameSkinAssets reads only the selected build-103 UI textures from the installation.
func (e *App) GetGameSkinAssets(skin string) (map[string]string, error) {
	paths, err := e.spinnerPaths()
	if err != nil {
		return nil, fmt.Errorf("skinPath: %w", err)
	}
	names := make(map[uint32]string)
	for i, id := range launcherArtIDs(skin) {
		names[id] = skin + strconv.Itoa(i+1)
	}
	pkg := "UI.package"
	group := uint32(0x011c0c59)
	switch skin {
	case "game", "mission":
		names[0x0d95074b] = "starfield"
		names[0x4aac71ff] = "button"
		names[0xab822f5a] = "highlight"
		names[0x993f3254] = "play"
		names[0x7f80f1e5] = "helix"
		names[0x01e49b85] = "stat"
		if skin == "game" {
			names[0x40b49194] = "heroSlot"
		} else {
			names[0x29689485] = "mapFrame"
			names[0x3d0e9c02] = "stage"
			names[0x721e26c5] = "orbit"
		}
	case "planetary":
		names[0x721e26c5] = "orbit"
	case "holographic", "squad":
		names[0x5397d920] = "radar"
		names[0xc3a22f67] = "globe"
	case "armory":
		names[0xe2b3ff5c] = "platform"
	case "nemesis":
		names[0x56edc72e] = "honeycomb"
	case "invasion":
		names[0xbe99bb75] = "battle"
	case "nebula":
		names[0x9f8343a7] = "scanlines"
	case "classic", "holiday":
		pkg, group = "Web.package", 0
		names[util.HashID("PatcherPlayButtonActive")] = "ready"
		names[util.HashID("PatcherPlayButtonOn")] = "hover"
		names[util.HashID("PatcherPlayButtonOnClick")] = "pressed"
		names[util.HashID("PatcherPlayButtonDisable")] = "disabled"
		names[util.HashID("PatcherValidateButtonActive")] = "validate"
		names[util.HashID("PatcherValidateButtonOn")] = "light"
		names[util.HashID("PatcherValidateButtonOnClick")] = "down"
		names[util.HashID("PatcherValidateButtonDisabled")] = "inactive"
		names[util.HashID("ProgressBarEmpty")] = "empty"
		names[util.HashID("ProgressBarFull")] = "full"
		names[util.HashID("Launcheradframe")] = "panel"
		if skin == "holiday" {
			names[0xea716213] = "holiday"
		} else {
			names[util.HashID("PatcherBackgroundImage")] = "frame"
		}
	default:
		return nil, fmt.Errorf("skinLoad: unknown skin")
	}
	assets, err := readSkinTextures(filepath.Join(paths.gamePath, "Data", pkg), group, names)
	if err != nil {
		return nil, fmt.Errorf("skinTextures: %w", err)
	}
	return assets, nil
}

func readSkinTextures(path string, group uint32, names map[uint32]string) (map[string]string, error) {
	r, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("skinOpen: %w", err)
	}
	defer func() {
		err := r.Close()
		if err != nil {
			log.Printf("skinClose: %v", err)
		}
	}()
	fi, err := r.Stat()
	if err != nil {
		return nil, fmt.Errorf("skinStat: %w", err)
	}
	pkg, err := dbpf.NewReader(r, fi.Size())
	if err != nil {
		return nil, fmt.Errorf("skinIndex: %w", err)
	}
	assets := make(map[string]string, len(names))
	for _, entry := range pkg.Entries {
		name, isSelected := names[uint32(entry.Instance)]
		if !isSelected || entry.Instance>>32 != 0 || entry.Type != 0x2f7d0004 || entry.Group != group {
			continue
		}
		if entry.Size > 4<<20 || entry.StoredSize > 4<<20 {
			return nil, fmt.Errorf("skinSize[%s]: oversized texture", name)
		}
		src, err := pkg.Open(entry)
		if err != nil {
			return nil, fmt.Errorf("skinResource[%s]: %w", name, err)
		}
		payload, err := io.ReadAll(src)
		if err != nil {
			return nil, fmt.Errorf("skinRead[%s]: %w", name, err)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(payload))
		if err != nil {
			return nil, fmt.Errorf("skinPNG[%s]: %w", name, err)
		}
		if cfg.Width > 1920 || cfg.Height > 1080 {
			return nil, fmt.Errorf("skinDimensions[%s]: oversized texture", name)
		}
		assets[name] = base64.StdEncoding.EncodeToString(payload)
		if len(assets) == len(names) {
			return assets, nil
		}
	}
	return nil, fmt.Errorf("skinAssets: missing UI texture")
}
