package sqlite

import (
	"context"
	"errors"
	"fmt"
)

// ArenaSpawnMarker retains one authored Arena staging or combat placement.
type ArenaSpawnMarker struct {
	LevelName       string
	NounName        string
	PositionX       float32
	PositionY       float32
	PositionZ       float32
	RotationDegrees float32
}

type ArenaHazardMarker struct {
	SetOrdinal         uint32
	SetWeight          uint32
	MarkerID           uint32
	NounName           string
	Position           [3]float32
	Rotation           [3]float32
	Scale              float32
	IsVisible          bool
	IsCollisionEnabled bool
}

// ArenaFireVentMarkers reads the server-owned fire vents of the installed
// Infinity Arena layout. Other scenery stays under its existing owner.
func (e *Store) ArenaFireVentMarkers(ctx context.Context) ([]ArenaHazardMarker, error) {
	return e.arenaFixedMarkers(ctx, "infinity_1_PVP", "DEST_citadel_factoryvent_boss.Noun", "infinity_1_PVP_design.Markerset", "")
}

// ArenaVerdanthTreeMarkers reads the two always-loaded, server-owned tree groups.
func (e *Store) ArenaVerdanthTreeMarkers(ctx context.Context) ([]ArenaHazardMarker, error) {
	return e.arenaFixedMarkers(ctx, "verdanth_3_PVP", "PHYS_tota_tree_large_b.Noun",
		"verdanth_3_PVP_treesA.Markerset", "verdanth_3_PVP_treesB.Markerset")
}

func (e *Store) arenaFixedMarkers(ctx context.Context, levelName, nounName, firstSet, secondSet string) ([]ArenaHazardMarker, error) {
	if e == nil || e.database == nil || ctx == nil {
		return nil, errors.New("arena marker store unavailable")
	}
	rows, err := e.database.QueryContext(ctx, `
		SELECT marker.marker_id, marker.noun_name,
		       marker.position_x, marker.position_y, marker.position_z,
		       marker.rotation_x, marker.rotation_y, marker.rotation_z,
		       marker.scale, marker.is_visible, marker.is_collision_enabled
		FROM marker
		JOIN level_marker_set ON level_marker_set.id=marker.level_marker_set_id
		JOIN level ON level.id=level_marker_set.level_id
		WHERE level.name=? AND marker.noun_name=? AND level_marker_set.asset_name IN (?, ?)
		ORDER BY level_marker_set.ordinal, marker.ordinal`, levelName, nounName, firstSet, secondSet)
	if err != nil {
		return nil, fmt.Errorf("arenaMarkerQuery: %w", err)
	}
	defer rows.Close()
	markers := make([]ArenaHazardMarker, 0)
	for rows.Next() {
		marker := ArenaHazardMarker{}
		err = rows.Scan(&marker.MarkerID, &marker.NounName,
			&marker.Position[0], &marker.Position[1], &marker.Position[2],
			&marker.Rotation[0], &marker.Rotation[1], &marker.Rotation[2],
			&marker.Scale, &marker.IsVisible, &marker.IsCollisionEnabled)
		if err != nil {
			return nil, fmt.Errorf("arenaMarkerScan[%d]: %w", len(markers), err)
		}
		markers = append(markers, marker)
	}
	err = rows.Err()
	if err != nil {
		return nil, fmt.Errorf("arenaMarkerRows: %w", err)
	}
	return markers, nil
}

func (e *Store) ArenaCryosGeyserMarkers(ctx context.Context) ([]ArenaHazardMarker, error) {
	if e == nil || e.database == nil || ctx == nil {
		return nil, errors.New("arena geyser store unavailable")
	}
	rows, err := e.database.QueryContext(ctx, `
		SELECT level_marker_set.ordinal, level_marker_set.weight, marker.marker_id, marker.noun_name,
		       marker.position_x, marker.position_y, marker.position_z,
		       marker.rotation_x, marker.rotation_y, marker.rotation_z,
		       marker.scale, marker.is_visible, marker.is_collision_enabled
		FROM marker
		JOIN level_marker_set ON level_marker_set.id=marker.level_marker_set_id
		JOIN level ON level.id=level_marker_set.level_id
		WHERE level.name='cryos_2_PVP' AND level_marker_set.group_name='objects'
		  AND marker.noun_name='DEST_prefab_cryos2_ice_crack1.Noun'
		ORDER BY level_marker_set.ordinal, marker.ordinal`)
	if err != nil {
		return nil, fmt.Errorf("arenaGeyserQuery: %w", err)
	}
	defer rows.Close()
	var markers []ArenaHazardMarker
	for rows.Next() {
		var marker ArenaHazardMarker
		err = rows.Scan(&marker.SetOrdinal, &marker.SetWeight, &marker.MarkerID, &marker.NounName,
			&marker.Position[0], &marker.Position[1], &marker.Position[2],
			&marker.Rotation[0], &marker.Rotation[1], &marker.Rotation[2],
			&marker.Scale, &marker.IsVisible, &marker.IsCollisionEnabled)
		if err != nil {
			return nil, fmt.Errorf("arenaGeyserScan[%d]: %w", len(markers), err)
		}
		markers = append(markers, marker)
	}
	err = rows.Err()
	if err != nil {
		return nil, fmt.Errorf("arenaGeyserRows: %w", err)
	}
	return markers, nil
}

// ArenaSpawnMarkers returns every numbered team placement from shipped PVP levels.
func (s *Store) ArenaSpawnMarkers(ctx context.Context) ([]ArenaSpawnMarker, error) {
	if s == nil || s.database == nil {
		return nil, errors.New("nil store")
	}
	if ctx == nil {
		return nil, errors.New("nil context")
	}
	rows, err := s.database.QueryContext(ctx, `
		SELECT level.name, marker.noun_name,
		       marker.position_x, marker.position_y, marker.position_z, marker.rotation_z
		FROM marker
		JOIN level_marker_set ON level_marker_set.id=marker.level_marker_set_id
		JOIN level ON level.id=level_marker_set.level_id
		WHERE substr(level.name, -4) = '_PVP'
		  AND marker.noun_name IN (
		      'SpawnPoint_Team1.Noun', 'SpawnPoint_Team2.Noun',
		      'SpawnPoint_Team3.Noun', 'SpawnPoint_Team4.Noun')
		ORDER BY level.name COLLATE NOCASE, marker.noun_name COLLATE NOCASE, marker.ordinal`)
	if err != nil {
		return nil, fmt.Errorf("arenaSpawnQuery: %w", err)
	}
	defer rows.Close()
	markers := make([]ArenaSpawnMarker, 0, 96)
	for rows.Next() {
		var marker ArenaSpawnMarker
		err = rows.Scan(
			&marker.LevelName, &marker.NounName,
			&marker.PositionX, &marker.PositionY, &marker.PositionZ,
			&marker.RotationDegrees,
		)
		if err != nil {
			return nil, fmt.Errorf("arenaSpawnScan[%d]: %w", len(markers), err)
		}
		markers = append(markers, marker)
	}
	err = rows.Err()
	if err != nil {
		return nil, fmt.Errorf("arenaSpawnRows: %w", err)
	}
	return markers, nil
}
