package sqlite

import (
	"context"
	"errors"
	"fmt"
)

// NounOrbitDefinition is the installed build-103 OrbitDef at noun member300.
type NounOrbitDefinition struct {
	Height float32
	Radius float32
	Speed  float32
}

type NounOrbitEntry struct {
	InstanceID uint32
	NounOrbitDefinition
}

func (e *Store) NounOrbitDefinitions(ctx context.Context) ([]NounOrbitEntry, error) {
	if e == nil || e.database == nil || ctx == nil {
		return nil, errors.New("noun orbit store or context unavailable")
	}
	rows, err := e.database.QueryContext(ctx, `
		SELECT resource.instance_id, orbit.height, orbit.radius, orbit.speed
		FROM noun_orbit_definition AS orbit
		JOIN content_source_resource AS resource ON resource.id=orbit.content_source_resource_id
		ORDER BY orbit.content_source_resource_id`)
	if err != nil {
		return nil, fmt.Errorf("orbitQuery: %w", err)
	}
	entries := make([]NounOrbitEntry, 0)
	for rows.Next() {
		var entry NounOrbitEntry
		err = rows.Scan(&entry.InstanceID, &entry.Height, &entry.Radius, &entry.Speed)
		if err != nil {
			closeErr := rows.Close()
			return nil, fmt.Errorf("orbitScan: %w", errors.Join(err, closeErr))
		}
		entries = append(entries, entry)
	}
	err = rows.Err()
	closeErr := rows.Close()
	if err != nil {
		return nil, fmt.Errorf("orbitRows: %w", errors.Join(err, closeErr))
	}
	if closeErr != nil {
		return nil, fmt.Errorf("orbitClose: %w", closeErr)
	}
	return entries, nil
}
