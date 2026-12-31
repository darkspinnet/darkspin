package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/darkspinnet/darkspin/server/modprofile"
	"github.com/darkspinnet/darkspin/server/sporenet"
	"github.com/darkspinnet/darkspin/server/sporenet/sqlite"
)

func (e *App) importSporeProfiles(ctx context.Context, paths *spinnerPathSet, destination *sqlite.Repository) (result error) {
	path := modDatabasePath(paths)
	_, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("legacyStat: %w", err)
	}
	source, err := e.openProfileRepositoryAt(ctx, path)
	if err != nil {
		return fmt.Errorf("legacyOpen: %w", err)
	}
	defer func() {
		closeErr := source.Close()
		if closeErr != nil {
			result = errors.Join(result, fmt.Errorf("legacyClose: %w", closeErr))
		}
	}()
	identities, err := source.ListIdentities(ctx)
	if err != nil {
		return fmt.Errorf("legacyList: %w", err)
	}
	for _, identity := range identities {
		isImported, err := destination.IsSporeProfileImported(ctx, identity.ID)
		if err != nil {
			return fmt.Errorf("importLookup: %w", err)
		}
		if isImported {
			continue
		}
		record, err := source.LoadByLoginName(ctx, identity.LoginName)
		if err != nil {
			return fmt.Errorf("legacyLoad: %w", err)
		}
		err = migrateSporeImages(paths, &record)
		if err != nil {
			return fmt.Errorf("legacyImages: %w", err)
		}
		err = modprofile.Suspend(&record)
		if err != nil {
			return fmt.Errorf("legacyAppearance: %w", err)
		}
		for attempt := 1; ; attempt++ {
			id, createErr := destination.ImportSporeProfile(ctx, record)
			if createErr == nil {
				e.log(fmt.Sprintf("Spore profile %d imported as local profile %d (%s)", identity.ID, id, record.LoginName))
				break
			}
			if !errors.Is(createErr, sporenet.ErrUserExists) || attempt >= 1000 {
				return fmt.Errorf("legacyCopy: %w", createErr)
			}
			suffix := "Spore"
			if attempt > 1 {
				suffix += strconv.Itoa(attempt)
			}
			record.LoginName = identity.LoginName[:min(len(identity.LoginName), maximumProfileIdentityLength-len(suffix))] + suffix
			record.DisplayName = record.LoginName
		}
	}
	return nil
}

func (e *App) suspendSporeProfiles(ctx context.Context, paths *spinnerPathSet) error {
	repository, err := e.openProfileRepositoryAt(ctx, paths.userPath)
	if err != nil {
		return fmt.Errorf("profileOpen: %w", err)
	}
	defer e.closeModRepository(repository)
	identities, err := repository.ListIdentities(ctx)
	if err != nil {
		return fmt.Errorf("profileList: %w", err)
	}
	for _, identity := range identities {
		record, err := repository.LoadByLoginName(ctx, identity.LoginName)
		if err != nil {
			return fmt.Errorf("profileRead: %w", err)
		}
		before := len(record.Settings)
		err = modprofile.Suspend(&record)
		if err != nil {
			return fmt.Errorf("profileSuspend: %w", err)
		}
		if len(record.Settings) == before {
			continue
		}
		err = repository.Save(ctx, record)
		if err != nil {
			return fmt.Errorf("profileSave: %w", err)
		}
	}
	return nil
}

func migrateSporeImages(paths *spinnerPathSet, record *sporenet.UserRecord) error {
	for _, creature := range record.Creatures {
		if creature == nil || creature.Version <= 1 {
			continue
		}
		thumb, err := url.Parse(creature.ThumbImageURL)
		if err != nil {
			return fmt.Errorf("thumbURL: %w", err)
		}
		if !strings.HasPrefix(thumb.Path, "/creature_png/") {
			continue
		}
		var images [2][]byte
		kinds := []string{"thumb", "large"}
		for i, kind := range kinds {
			name := fmt.Sprintf("%d_%d_%s.png", creature.ID, creature.Version, kind)
			images[i], err = os.ReadFile(filepath.Join(modRuntimePath(paths), "creature_png", name))
			if errors.Is(err, os.ErrNotExist) {
				break
			}
			if err != nil {
				return fmt.Errorf("legacyRead: %w", err)
			}
		}
		if len(images[0]) == 0 || len(images[1]) == 0 {
			continue
		}
		// Separate databases can use the same creature and revision numbers.
		revision := modAppearanceRevision(images[1], record.LoginName)
		for i, kind := range kinds {
			name := fmt.Sprintf("%d_%d_%s.png", creature.ID, revision, kind)
			path := filepath.Join(paths.runtimePath, "creature_png", name)
			err = os.MkdirAll(filepath.Dir(path), 0755)
			if err != nil {
				return fmt.Errorf("imageDir: %w", err)
			}
			existing, readErr := os.ReadFile(path)
			if errors.Is(readErr, os.ErrNotExist) {
				err = replaceLauncherConfig(path, images[i])
				if err != nil {
					return fmt.Errorf("imageCopy: %w", err)
				}
			} else if readErr != nil {
				return fmt.Errorf("imageCheck: %w", readErr)
			} else if !bytes.Equal(existing, images[i]) {
				return fmt.Errorf("image conflict %s", name)
			}
			thumb.Path = "/creature_png/" + name
			if i == 0 {
				creature.ThumbImageURL = thumb.String()
			} else {
				creature.LargeImageURL = thumb.String()
			}
		}
		creature.Version = revision
	}
	return nil
}
