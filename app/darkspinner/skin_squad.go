package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image/png"
	"log"
	"net/url"
	"os"
	"path/filepath"

	contentsqlite "github.com/darkspinnet/darkspin/content/sqlite"
	"github.com/darkspinnet/darkspin/server/modprofile"
	"github.com/darkspinnet/darkspin/server/sporenet"
)

// GetSquadPortraits returns up to three portraits from the active campaign squad.
func (e *App) GetSquadPortraits(login string, isMod bool) ([]string, error) {
	paths, err := e.spinnerPaths()
	if err != nil {
		return nil, fmt.Errorf("portraitPaths: %w", err)
	}
	userPath, runtimePath := paths.userPath, paths.runtimePath
	if isMod {
		userPath, runtimePath = modDatabasePath(paths), modRuntimePath(paths)
	}
	ctx := e.modContext()
	repository, err := e.openProfileRepositoryAt(ctx, userPath)
	if err != nil {
		return nil, fmt.Errorf("portraitOpen: %w", err)
	}
	defer e.closeModRepository(repository)
	record, err := repository.LoadByLoginName(ctx, login)
	if err != nil {
		return nil, fmt.Errorf("portraitProfile: %w", err)
	}
	var members []*sporenet.Creature
	for _, squad := range record.Squads {
		if squad.ID != record.Account.DefaultDeckPVEID || squad.IsLockedFor(record.Account) ||
			(squad.Category != "pve" && squad.Category != "") {
			continue
		}
		for _, id := range squad.CreatureIDs {
			creature := recordCreature(record.Creatures, id)
			if creature != nil {
				members = append(members, creature)
			}
			if len(members) == 3 {
				break
			}
		}
		break
	}
	if len(members) == 0 {
		return nil, nil
	}
	store, err := contentsqlite.New(ctx, paths.contentPath)
	if err != nil {
		return nil, fmt.Errorf("portraitContent: %w", err)
	}
	defer e.closeModContent(store)
	templates, err := store.CreatureTemplates(ctx)
	if err != nil {
		return nil, fmt.Errorf("portraitTemplates: %w", err)
	}
	nouns := make(map[string]uint32, len(templates))
	for _, template := range templates {
		nouns[template.Name] = template.ID
	}
	creations := make(map[uint32]string)
	if isMod {
		bindings, err := modprofile.Bindings(record)
		if err != nil {
			return nil, fmt.Errorf("portraitBindings: %w", err)
		}
		for _, binding := range bindings {
			creations[binding.HeroNoun] = binding.CreationID
		}
	}
	portraits := make([]string, 0, len(members))
	for _, member := range members {
		noun := nouns[member.TemplateName]
		portrait := savedSquadPortrait(runtimePath, member)
		if creation := creations[noun]; portrait == "" && creation != "" {
			portrait, err = e.GetModPortrait(creation)
			if err != nil {
				log.Printf("squadCreation: %v", err)
			}
		}
		if portrait == "" && noun != 0 {
			for _, size := range []string{"large", "thumb"} {
				name := fmt.Sprintf("%d_%s.png", noun, size)
				portrait = readSquadPortrait(filepath.Join(paths.staticPath, "template_png", name))
				if portrait != "" {
					break
				}
			}
		}
		if portrait != "" {
			portraits = append(portraits, portrait)
		}
	}
	return portraits, nil
}

func savedSquadPortrait(runtimePath string, member *sporenet.Creature) string {
	for _, size := range []string{"large", "thumb"} {
		source := member.LargeImageURL
		if size == "thumb" {
			source = member.ThumbImageURL
		}
		name := fmt.Sprintf("%d_%d_%s.png", member.ID, member.Version, size)
		uri, err := url.Parse(source)
		if err != nil || uri.Path != "/creature_png/"+name {
			continue
		}
		portrait := readSquadPortrait(filepath.Join(runtimePath, "creature_png", name))
		if portrait != "" {
			return portrait
		}
	}
	return ""
}

func readSquadPortrait(path string) string {
	fi, err := os.Lstat(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("portraitStat: %v", err)
		}
		return ""
	}
	if !fi.Mode().IsRegular() || fi.Size() > 2<<20 {
		return ""
	}
	payload, err := os.ReadFile(path)
	if err != nil {
		log.Printf("portraitRead: %v", err)
		return ""
	}
	config, err := png.DecodeConfig(bytes.NewReader(payload))
	if err != nil || config.Width > 1024 || config.Height > 1024 {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(payload)
}
