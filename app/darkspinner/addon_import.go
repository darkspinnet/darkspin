package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/darkspinnet/darkspin/content/dbpf"
	contentsqlite "github.com/darkspinnet/darkspin/content/sqlite"
	"github.com/darkspinnet/darkspin/server/util"
)

const (
	addonAssetDigest = "f3a198bd729e04ebb7369414aa6203e92e8a995f69ffa1cd5da05b406a4ca3c0"
	addonLevelDigest = "106a5e513785aec2520d1a1fc79ba0bb05af1e64cc7e1b0bf3fcdc5b6881440a"
)

type addonArchive struct {
	catalog dbpf.Resource
	payload []byte
	r       *os.File
	pkg     *dbpf.Reader
}

func openAddonArchive(path, digest string) (*addonArchive, error) {
	r, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("archiveOpen: %w", err)
	}
	pkg, err := readAddonArchive(r, digest)
	if err != nil {
		closeErr := r.Close()
		if closeErr != nil {
			return nil, fmt.Errorf("archiveCleanup: %w", errors.Join(err, closeErr))
		}
		return nil, fmt.Errorf("archiveRead: %w", err)
	}
	return &addonArchive{r: r, pkg: pkg}, nil
}

func readAddonArchive(r *os.File, digest string) (*dbpf.Reader, error) {
	fi, err := r.Stat()
	if err != nil {
		return nil, fmt.Errorf("archiveStat: %w", err)
	}
	if digest != "" {
		h := sha256.New()
		n, err := io.Copy(h, r)
		if err != nil {
			return nil, fmt.Errorf("archiveHash: %w", err)
		}
		if n != fi.Size() || fmt.Sprintf("%x", h.Sum(nil)) != digest {
			return nil, fmt.Errorf("unexpected build 127 package %s", filepath.Base(r.Name()))
		}
	}
	pkg, err := dbpf.NewReader(r, fi.Size())
	if err != nil {
		return nil, fmt.Errorf("archiveIndex: %w", err)
	}
	return pkg, nil
}

func (e *addonArchive) close(result *error) {
	err := e.r.Close()
	if err != nil {
		*result = errors.Join(*result, fmt.Errorf("archiveClose: %w", err))
	}
}

func importAddon(ctx context.Context, paths *spinnerPathSet, dir, root string, levels []string) (result error) {
	assets, err := openAddonArchive(filepath.Join(dir, "AssetData_Binary.package"), addonAssetDigest)
	if err != nil {
		return fmt.Errorf("addonAssets: %w", err)
	}
	defer assets.close(&result)
	terrain, err := openAddonArchive(filepath.Join(dir, "Levels.package"), addonLevelDigest)
	if err != nil {
		return fmt.Errorf("addonTerrain: %w", err)
	}
	defer terrain.close(&result)
	scenery, err := openAddonArchive(filepath.Join(dir, "BMDL_environments.package"), "3bbc3082b2191a37027b24b044ecfa8a2d0351dae01548a7b9cd080a104bcfa5")
	if err != nil {
		return fmt.Errorf("addonScenery: %w", err)
	}
	defer scenery.close(&result)
	base, err := openAddonArchive(filepath.Join(paths.gamePath, "Data", "AssetData_Binary.package"), "")
	if err != nil {
		return fmt.Errorf("addonBase: %w", err)
	}
	defer base.close(&result)
	baseNouns := map[uint64]bool{}
	for _, entry := range base.pkg.Entries {
		if entry.Type == 0x76a8f7d8 && entry.Group == 0 {
			baseNouns[entry.Instance] = true
		}
	}
	for _, level := range levels {
		id := util.HashID(level)
		destination := filepath.Join(root, level)
		err = os.MkdirAll(destination, 0700)
		if err != nil {
			return fmt.Errorf("addonDirectory: %w", err)
		}
		refs, err := assets.references(id, baseNouns)
		if err != nil {
			return fmt.Errorf("addonReferences: %w", err)
		}
		assets.catalog, assets.payload, err = contentsqlite.LevelCatalogResource(ctx, assets.pkg, level, refs)
		if err != nil {
			return fmt.Errorf("levelCatalog: %w", err)
		}
		err = replaceLauncherConfig(filepath.Join(destination, "catalog.bin"), assets.payload)
		if err != nil {
			return fmt.Errorf("catalogWrite: %w", err)
		}
		err = assets.save(ctx, filepath.Join(destination, "AssetData_Binary.package"), id, refs)
		if err != nil {
			return fmt.Errorf("assetCache: %w", err)
		}
		err = terrain.save(ctx, filepath.Join(destination, "Levels.package"), id, nil)
		if err != nil {
			return fmt.Errorf("terrainCache: %w", err)
		}
		err = scenery.savePalace(ctx, destination)
		if err != nil {
			return fmt.Errorf("sceneryCache: %w", err)
		}
	}
	return nil
}

// These Palace models and textures are absent from build 103. Keep shared
// environment resources on the original client versions.
func (e *addonArchive) savePalace(ctx context.Context, destination string) error {
	models := []string{
		"tnx_lvl3_terrain_a", "tnx_lvl3_terrain_c", "tnx_lvl3_terrain_boss",
		"tnx_lvl3_terrain_obelisk", "tnx_lvl3_platform_b", "tnx_obj_frame_arch_broken2",
		"tnx_obj_bridge_long", "tnx_obj_bridge_short", "tnx_tree_1", "tnx_scrolling_clouds01",
		"tnx_volumefog_cloud01", "tnx_volumefog_cloud02", "tnx_blue_greeblepit_shallow",
		"tnx_blue_greeblepit", "tnx_obj_junk_small_01", "tnx_obj_junk_small_02",
		"tnx_obj_junk_small_04", "tnx_obj_junk_med_04", "tnx_obj_junk_large_02",
		"tnx_machinery_med1_part2", "tnx_machinery_med1_part3",
		"tnx_object_petcage_open", "tnx_object_tripmine_inactive",
	}
	textures := []string{"tnx_scrolling_clouds01_D", "TNX_ground_rock_D", "TNX_ground_rock_N",
		"tnx_object_lightningball_dam_D", "tnx_object_lightningball_dam_N"}
	refs := make(map[dbpf.ResourceID]bool)
	for _, name := range models {
		refs[dbpf.ResourceID{Type: 0x72047de2, Group: util.HashID("TNX_lvl1"), Instance: uint64(util.HashID(name))}] = true
	}
	for _, name := range textures {
		refs[dbpf.ResourceID{Type: 0x17952e6c, Instance: uint64(util.HashID(name))}] = true
	}
	err := e.save(ctx, filepath.Join(destination, "BMDL_environments.package"), 0, refs)
	if err != nil {
		return fmt.Errorf("palaceWrite: %w", err)
	}
	return nil
}

var addonNames = regexp.MustCompile("(?i)[a-z0-9_-]+[.](markerset|noun)\\x00")

// Build 127 stores marker sets and shared noun definitions outside the level group.
func (e *addonArchive) references(id uint32, baseNouns map[uint64]bool) (map[dbpf.ResourceID]bool, error) {
	refs := map[dbpf.ResourceID]bool{{Type: 0xb9193960, Instance: uint64(id)}: true}
	for _, kind := range []uint32{0xb9193960, 0xa11d3144} {
		for _, entry := range e.pkg.Entries {
			if entry.Type != kind || entry.Group != 0 || !refs[dbpf.ResourceID{Type: kind, Instance: entry.Instance}] {
				continue
			}
			src, err := e.pkg.Open(entry)
			if err != nil {
				return nil, fmt.Errorf("referenceOpen: %w", err)
			}
			payload, err := io.ReadAll(src)
			if err != nil {
				return nil, fmt.Errorf("referenceRead: %w", err)
			}
			for _, name := range addonNames.FindAllString(string(payload), -1) {
				stem, suffix, isFound := strings.Cut(name, ".")
				if !isFound {
					continue
				}
				instance := uint64(util.HashID(stem))
				if strings.EqualFold(suffix, "markerset\x00") {
					refs[dbpf.ResourceID{Type: 0xa11d3144, Instance: instance}] = true
				} else if !baseNouns[instance] {
					refs[dbpf.ResourceID{Type: 0x76a8f7d8, Instance: instance}] = true
				}
			}
		}
	}
	return refs, nil
}

func (e *addonArchive) save(ctx context.Context, path string, id uint32, refs map[dbpf.ResourceID]bool) error {
	manifest := e.pkg.ArchiveManifest()
	resources := manifest.Resources[:0]
	for _, resource := range manifest.Resources {
		a := resource.Entry
		if (id != 0 && a.Group == id) || refs[dbpf.ResourceID{Type: a.Type, Group: a.Group, Instance: a.Instance}] {
			resources = append(resources, resource)
		}
	}
	if id == 0 && len(resources) != len(refs) {
		return fmt.Errorf("missing environment resources: found %d of %d", len(resources), len(refs))
	}
	if len(resources) == 0 {
		return errors.New("empty addon selection")
	}
	if len(e.payload) > 0 {
		resources = append(resources, e.catalog)
	}
	manifest.Resources = resources
	w, err := os.CreateTemp(filepath.Dir(path), ".import-*")
	if err != nil {
		return fmt.Errorf("cacheCreate: %w", err)
	}
	err = dbpf.WriteReaders(ctx, w, manifest, e.openResource)
	closeErr := w.Close()
	if closeErr != nil {
		err = errors.Join(err, fmt.Errorf("cacheClose: %w", closeErr))
	}
	if err == nil {
		err = os.Rename(w.Name(), path)
	}
	if err != nil {
		removeErr := os.Remove(w.Name())
		if removeErr != nil {
			return fmt.Errorf("cacheCleanup: %w", errors.Join(err, removeErr))
		}
		return fmt.Errorf("cachePublish: %w", err)
	}
	return nil
}

func (e *addonArchive) openResource(ordinal int, resource dbpf.Resource) (io.ReadCloser, dbpf.Resource, error) {
	if len(e.payload) > 0 && resource.Entry == e.catalog.Entry {
		return io.NopCloser(bytes.NewReader(e.payload)), resource, nil
	}
	src, err := e.pkg.OpenRaw(resource.Entry)
	if err != nil {
		return nil, resource, fmt.Errorf("resourceOpen[%d]: %w", ordinal, err)
	}
	return io.NopCloser(src), resource, nil
}
