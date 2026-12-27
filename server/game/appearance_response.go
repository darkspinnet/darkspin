package game

import (
	"context"
	"fmt"
	"net/http"
	"strconv"

	"github.com/darkspinnet/darkspin/server/game/appearancefs"
	"github.com/darkspinnet/darkspin/server/sporenet"
)

func (e *API) writeCreatureAppearanceReset(ctx context.Context, writer http.ResponseWriter, user *sporenet.User, creatureID string) {
	appearanceID, err := strconv.ParseUint(creatureID, 10, 64)
	id := uint32(appearanceID)
	revision := uint32(appearanceID >> 32)
	if err != nil || id == 0 || user == nil {
		writeXML(writer, http.StatusOK, xmlResponse(false))
		return
	}
	for _, creature := range user.View().Creatures {
		if creature == nil || creature.ID != id {
			continue
		}
		if revision != 0 {
			presentation, err := e.appearanceCreature(ctx, creature)
			if err != nil {
				if e.logger != nil {
					e.logger.Printf("Creature appearance lookup failed id=%d: %v", id, err)
				}
				break
			}
			// A cached mission appearance can refer to an older saved image.
			if revision != presentation.Version {
				writeXML(writer, http.StatusOK, xmlResponse(true,
					xmlNode("creature", xmlText("version", "1")),
				))
				return
			}
		}
		err := e.userManager.ResetCreatureAppearance(ctx, user, id, creature.Version)
		if err != nil {
			if e.logger != nil {
				e.logger.Printf("Creature appearance reset failed id=%d: %v", id, err)
			}
			break
		}
		writeXML(writer, http.StatusOK, xmlResponse(true,
			xmlNode("creature", xmlText("version", "1")),
		))
		return
	}
	writeXML(writer, http.StatusOK, xmlResponse(false))
}

// Native Arsenal loaders construct image filenames from the advertised
// revision. Older saves can have a newer stat revision than their saved PNG.
// Project the available appearance without rewriting the saved loadout.
func (e *API) appearanceCreature(ctx context.Context, creature *sporenet.Creature) (*sporenet.Creature, error) {
	if creature == nil {
		return nil, nil
	}
	store := appearancefs.Store{Root: e.storage}
	version, err := store.Version(ctx, creature.ID, creature.ThumbImageURL)
	if err != nil {
		return nil, fmt.Errorf("arsenalAppearance: %w", err)
	}
	presentation := *creature
	presentation.Version = version
	if version == 1 {
		// Use the existing noun-specific fallback URLs as well as its native
		// template revision, rather than retaining broken saved-image URLs.
		presentation.ThumbImageURL = ""
		presentation.LargeImageURL = ""
	}
	return &presentation, nil
}
