package sqlite

import (
	"bytes"
	"compress/zlib"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const bfxNavigationType = uint32(0x1999ae0b)
const levelPhysicsType = uint32(0x2699c284)

type navigationAssetKey struct {
	instanceID uint64
	groupID    uint32
}

func levelNavigationKey(payload []byte) (navigationAssetKey, bool) {
	if len(payload) < 36 || binary.LittleEndian.Uint32(payload[28:32]) != bfxNavigationType {
		return navigationAssetKey{}, false
	}
	return navigationAssetKey{
		instanceID: uint64(binary.LittleEndian.Uint32(payload[24:28])),
		groupID:    binary.LittleEndian.Uint32(payload[32:36]),
	}, true
}

// Build 103 stores the terrain key at Level +0x28, separate from BFX.
func levelPhysicsKey(payload []byte) (navigationAssetKey, bool) {
	if len(payload) < 52 || binary.LittleEndian.Uint32(payload[44:48]) != levelPhysicsType {
		return navigationAssetKey{}, false
	}
	return navigationAssetKey{
		instanceID: uint64(binary.LittleEndian.Uint32(payload[40:44])),
		groupID:    binary.LittleEndian.Uint32(payload[48:52]),
	}, true
}

type LevelGeometry struct {
	Terrain []byte
	Scenery []byte
}

func (e *Store) LevelPhysics(ctx context.Context, levelName string) (LevelGeometry, error) {
	var payload, sceneryPayload []byte
	err := e.database.QueryRowContext(ctx, `
		SELECT physics_payload, scenery_payload FROM level_navigation
		JOIN level_alias USING (level_id)
		WHERE level_alias.alias=? COLLATE NOCASE`, levelName).Scan(&payload, &sceneryPayload)
	if errors.Is(err, sql.ErrNoRows) || err == nil && payload == nil {
		return LevelGeometry{}, nil
	}
	if err != nil {
		return LevelGeometry{}, fmt.Errorf("physicsRead: %w", err)
	}
	data, err := decompressContent(payload)
	if err != nil {
		return LevelGeometry{}, fmt.Errorf("physicsDecode: %w", err)
	}
	geometry := LevelGeometry{Terrain: data}
	if len(sceneryPayload) != 0 {
		geometry.Scenery, err = decompressContent(sceneryPayload)
		if err != nil {
			return LevelGeometry{}, fmt.Errorf("sceneryDecode: %w", err)
		}
	}
	return geometry, nil
}

func (s *Store) LevelNavigation(ctx context.Context, levelName string) ([]byte, error) {
	if s == nil || s.database == nil || levelName == "" {
		return nil, errors.New("level navigation invalid")
	}
	var decodedSize int
	var compression string
	var compressed []byte
	err := s.database.QueryRowContext(ctx, `
		SELECT level_navigation.decoded_size, level_navigation.decoded_compression,
		       level_navigation.decoded_payload
		FROM level
		JOIN level_navigation ON level_navigation.level_id=level.id
		JOIN level_alias ON level_alias.level_id=level.id
		WHERE level_alias.alias=? COLLATE NOCASE
		LIMIT 1`,
		levelName,
	).Scan(&decodedSize, &compression, &compressed)
	if errors.Is(err, sql.ErrNoRows) {
		// A legacy cache may have indexed this image under another level, even
		// though the requested level already retains the correct resource key.
		var levelPayload []byte
		levelErr := s.database.QueryRowContext(ctx, `
			SELECT level.source_payload FROM level
			JOIN level_alias ON level_alias.level_id=level.id
			WHERE level_alias.alias=? COLLATE NOCASE`, levelName).Scan(&levelPayload)
		if levelErr != nil {
			return nil, fmt.Errorf("navigationLevel: %w", levelErr)
		}
		payload, decodeErr := decompressContent(levelPayload)
		if decodeErr != nil {
			return nil, fmt.Errorf("navigationLevelDecode: %w", decodeErr)
		}
		key, isFound := levelNavigationKey(payload)
		if !isFound {
			return nil, fmt.Errorf("navigationKey: %w", sql.ErrNoRows)
		}
		err = s.database.QueryRowContext(ctx, `
			SELECT decoded_size, decoded_compression, decoded_payload FROM level_navigation
			WHERE type_id=? AND group_id=? AND instance_id=? ORDER BY level_id LIMIT 1`,
			bfxNavigationType, key.groupID, key.instanceID).Scan(&decodedSize, &compression, &compressed)
	}
	if err != nil {
		return nil, fmt.Errorf("navigationRead: %w", err)
	}
	if compression != "zlib" || decodedSize <= 0 {
		return nil, errors.New("level navigation encoding invalid")
	}
	r, err := zlib.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, fmt.Errorf("navigationZlib: %w", err)
	}
	decoded, err := io.ReadAll(r)
	if err != nil {
		_ = r.Close()
		return nil, fmt.Errorf("navigationDecode: %w", err)
	}
	err = r.Close()
	if err != nil {
		return nil, fmt.Errorf("navigationClose: %w", err)
	}
	if len(decoded) != decodedSize {
		return nil, fmt.Errorf("navigationSize: got %d, want %d", len(decoded), decodedSize)
	}
	return decoded, nil
}

func (s *Store) LevelNavigationNames(ctx context.Context) ([]string, error) {
	if s == nil || s.database == nil {
		return nil, errors.New("level navigation store invalid")
	}
	rows, err := s.database.QueryContext(ctx, `
		SELECT level.name
		FROM level
		JOIN level_navigation ON level_navigation.level_id=level.id
		ORDER BY level.name COLLATE NOCASE`)
	if err != nil {
		return nil, fmt.Errorf("navigationNamesQuery: %w", err)
	}
	names := make([]string, 0)
	for rows.Next() {
		var name string
		err = rows.Scan(&name)
		if err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("navigationNamesScan: %w", err)
		}
		names = append(names, name)
	}
	err = rows.Err()
	closeErr := rows.Close()
	if err != nil {
		return nil, fmt.Errorf("navigationNamesRows: %w", err)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("navigationNamesClose: %w", closeErr)
	}
	return names, nil
}

func (s *Store) ResolveLevelNavigationName(
	ctx context.Context, levelAlias string,
) (string, error) {
	if s == nil || s.database == nil || levelAlias == "" {
		return "", errors.New("level navigation alias invalid")
	}
	var name string
	err := s.database.QueryRowContext(ctx, `
		SELECT level.name
		FROM level
		JOIN level_navigation ON level_navigation.level_id=level.id
		JOIN level_alias ON level_alias.level_id=level.id
		WHERE level_alias.alias=? COLLATE NOCASE
		LIMIT 1`, levelAlias).Scan(&name)
	if err != nil {
		return "", fmt.Errorf("navigationNameResolve: %w", err)
	}
	return name, nil
}
