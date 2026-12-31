package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/darkspinnet/darkspin/content/dbpf"
)

// LevelCatalogResource selects just the catalog records backed by one private package.
func LevelCatalogResource(ctx context.Context, pkg *dbpf.Reader, level string, refs map[dbpf.ResourceID]bool) (dbpf.Resource, []byte, error) {
	for _, entry := range pkg.Entries {
		if entry.Type != assetCatalogType || entry.Group != 0 || entry.Instance != assetCatalogInstance {
			continue
		}
		payload, err := readDecodedResource(ctx, pkg, entry)
		if err != nil {
			return dbpf.Resource{}, nil, fmt.Errorf("sourceCatalog: %w", err)
		}
		var ends []int
		records, err := decodeCatalogRecords(payload, &ends)
		if err != nil {
			return dbpf.Resource{}, nil, fmt.Errorf("sourceRecords: %w", err)
		}
		// Build 103 reads all 40-byte records before consuming their shared string and tag tail.
		header := bytes.Clone(payload[:8])
		var tail []byte
		start := 8 + 40*len(records)
		for index, record := range records {
			end := ends[index]
			if record.AssetName != nil && isLevelResource(*record.AssetName, refs) {
				base := 8 + 40*index
				header = append(header, payload[base:base+40]...)
				tail = append(tail, payload[start:end]...)
			}
			start = end
		}
		if len(header) == 8 {
			return dbpf.Resource{}, nil, errors.New("no level catalog records")
		}
		binary.LittleEndian.PutUint32(header[4:], uint32((len(header)-8)/40))
		data := append(header, tail...)
		entry.Instance = uint64(hashID(level + "_127"))
		entry.Compression = 0
		entry.Size = uint32(len(data))
		entry.StoredSize = entry.Size
		return dbpf.Resource{Entry: entry}, data, nil
	}
	return dbpf.Resource{}, nil, errors.New("source catalog missing")
}

func isLevelResource(name string, refs map[dbpf.ResourceID]bool) bool {
	suffix := filepath.Ext(name)
	kind := catalogResourceTypes[strings.TrimPrefix(strings.ToLower(suffix), ".")]
	if strings.EqualFold(suffix, ".Noun") {
		kind = 0x76a8f7d8
	}
	return refs[dbpf.ResourceID{Type: kind, Instance: uint64(hashID(strings.TrimSuffix(name, suffix)))}]
}

// BuildLevelAddon projects selected maps into a fresh private copy of the retail cache.
func BuildLevelAddon(ctx context.Context, basePath, destination, root string, levels []string) (result error) {
	base, err := New(ctx, basePath)
	if err != nil {
		return fmt.Errorf("baseOpen: %w", err)
	}
	_, err = base.database.ExecContext(ctx, "VACUUM INTO ?", destination)
	closeErr := base.Close()
	if closeErr != nil {
		err = errors.Join(err, fmt.Errorf("baseClose: %w", closeErr))
	}
	if err != nil {
		return fmt.Errorf("baseCopy: %w", err)
	}
	store, err := New(ctx, destination)
	if err != nil {
		return fmt.Errorf("copyOpen: %w", err)
	}
	defer func() {
		closeErr := store.Close()
		if closeErr != nil {
			result = errors.Join(result, fmt.Errorf("copyClose: %w", closeErr))
		}
	}()
	tx, err := store.database.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("addonBegin: %w", err)
	}
	defer func() {
		rollbackErr := tx.Rollback()
		if rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			result = errors.Join(result, fmt.Errorf("addonRollback: %w", rollbackErr))
		}
	}()
	var radius float32
	err = tx.QueryRowContext(ctx, `SELECT spatial_radius / scale FROM marker
 WHERE noun_name='SpawnPoint_DirectorSpike.Noun' COLLATE NOCASE AND scale>0 AND spatial_radius>0 LIMIT 1`).Scan(&radius)
	if err != nil {
		return fmt.Errorf("spikeRadius: %w", err)
	}
	for _, name := range levels {
		err = appendLevelAddon(ctx, tx, root, name, radius)
		if err != nil {
			return fmt.Errorf("addonLevel[%s]: %w", name, err)
		}
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM level_script")
	if err != nil {
		return fmt.Errorf("scriptClear: %w", err)
	}
	err = writeLevelScripts(ctx, tx)
	if err != nil {
		return fmt.Errorf("scriptBind: %w", err)
	}
	err = tx.Commit()
	if err != nil {
		return fmt.Errorf("addonCommit: %w", err)
	}
	return nil
}

func appendLevelAddon(ctx context.Context, tx *sql.Tx, root, name string, radius float32) error {
	switch name {
	case "tnx173_3":
		// Only the private copy loses the old map. Both versions share the client resource key.
		_, err := tx.ExecContext(ctx, "DELETE FROM level WHERE name=?", name)
		if err != nil {
			return fmt.Errorf("palaceReplace: %w", err)
		}
	case tutorialLevelAlias:
		_, err := tx.ExecContext(ctx, "DELETE FROM level_alias WHERE alias IN (?, ?)", name, name+".Level")
		if err != nil {
			return fmt.Errorf("tutorialReplace: %w", err)
		}
	case "scaldron_1_BG_arena":
	default:
		return fmt.Errorf("unknown addon map %q", name)
	}
	var offsets levelOffsets
	err := tx.QueryRowContext(ctx, `SELECT
 (SELECT MAX(id) FROM content_source_resource), (SELECT MAX(id) FROM level),
 (SELECT MAX(id) FROM level_alias), (SELECT MAX(id) FROM level_marker_set),
 (SELECT MAX(id) FROM marker), (SELECT MAX(id) FROM level_event),
 (SELECT MAX(id) FROM level_director_entry)`).Scan(&offsets.resource, &offsets.level, &offsets.alias, &offsets.set, &offsets.marker, &offsets.event, &offsets.director)
	if err != nil {
		return fmt.Errorf("addonOffsets: %w", err)
	}
	dir := filepath.Join(root, name)
	specs := []packageSpec{{name: name + "_127.package", relativePath: "AssetData_Binary.package", isResourceStored: true}}
	packages, err := inspectPackageSet(ctx, dir, specs)
	if err != nil {
		return fmt.Errorf("addonInspect: %w", err)
	}
	asset := packages[0]
	h := asset.pkg.Header
	_, err = tx.ExecContext(ctx, `INSERT INTO content_source_package
 (package_name,source_file,sha256,file_size,dbpf_major_version,dbpf_minor_version,
 index_version,resource_count,index_size,index_offset,is_resource_stored)
 VALUES (?,?,?,?,?,?,?,?,?,?,1)`, asset.spec.name, filepath.ToSlash(filepath.Join(name, asset.spec.relativePath)), asset.sha256, asset.fileSize, h.MajorVersion, h.MinorVersion, h.IndexVersion, h.ResourceCount, h.IndexSize, h.IndexOffset)
	if err != nil {
		return fmt.Errorf("packageInsert: %w", err)
	}
	err = insertResources(ctx, tx, dir, packages, offsets.resource+1)
	if err != nil {
		return fmt.Errorf("resourceInsert: %w", err)
	}
	payload, err := os.ReadFile(filepath.Join(dir, asset.spec.relativePath))
	if err != nil {
		return fmt.Errorf("addonRead: %w", err)
	}
	pkg, err := dbpf.NewReader(bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		return fmt.Errorf("addonIndex: %w", err)
	}
	var nextOrdinal uint32
	err = tx.QueryRowContext(ctx, "SELECT MAX(ordinal)+1 FROM asset_catalog").Scan(&nextOrdinal)
	if err != nil {
		return fmt.Errorf("catalogOffset: %w", err)
	}
	err = insertAssetCatalog(ctx, tx, pkg, asset.spec.name, uint64(hashID(name+"_127")), nextOrdinal)
	if err != nil {
		return fmt.Errorf("catalogInsert: %w", err)
	}
	err = writeLevelPackage(ctx, tx, pkg, dir, radius, offsets)
	if err != nil {
		return fmt.Errorf("addonProject: %w", err)
	}
	err = bindLevelObjectives(ctx, tx, pkg)
	if err != nil {
		return fmt.Errorf("addonObjectives: %w", err)
	}
	var levelID int64
	err = tx.QueryRowContext(ctx, `SELECT level.id FROM level JOIN level_navigation ON level.id=level_navigation.level_id
 WHERE level.id=? AND level.name=? AND length(physics_payload)>0`, offsets.level+1, name).Scan(&levelID)
	if err != nil {
		return fmt.Errorf("addonNavigation: %w", err)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO level_alias(level_id,alias,alias_kind) VALUES (?,?,'addon127'),(?,?,'addon127')`, levelID, name+"_127", levelID, name+"_127.Level")
	if err != nil {
		return fmt.Errorf("addonAlias: %w", err)
	}
	return nil
}
