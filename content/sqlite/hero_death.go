package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

func writeHeroCriticalDeath(ctx context.Context, transaction *sql.Tx, payload []byte, nounInstance uint32, rigAnimations map[uint32][12]string, rigID uint32) error {
	noun, isPlayable := decodePlayerNoun(payload)
	if !isPlayable {
		return nil
	}
	if nounInstance != hashID(noun.BaseName) {
		return fmt.Errorf("heroCriticalNoun: %s does not match %#x", noun.BaseName, nounInstance)
	}
	rig := rigAnimations[rigID]
	animations := [6]string(rig[:6])
	if animations == ([6]string{}) {
		return nil
	}
	encoded, err := json.Marshal(animations)
	if err != nil {
		return fmt.Errorf("heroCriticalMarshal: %w", err)
	}
	_, err = transaction.ExecContext(ctx, `INSERT INTO hero_critical_death_animation (noun_id, animations) VALUES (?, ?)`,
		hashID(noun.BaseName+".Noun"), string(encoded))
	if err != nil {
		return fmt.Errorf("heroCriticalInsert: %w", err)
	}
	return nil
}

func (e *Store) HeroCriticalDeathStates(ctx context.Context) (map[uint32][6]uint32, error) {
	if e == nil || e.database == nil || ctx == nil {
		return nil, errors.New("hero critical death catalog unavailable")
	}
	isPresent, err := hasTable(ctx, e.database, "hero_critical_death_animation")
	if err != nil {
		return nil, fmt.Errorf("heroCriticalTable: %w", err)
	}
	if !isPresent {
		return nil, nil
	}
	rows, err := e.database.QueryContext(ctx, `SELECT noun_id, animations FROM hero_critical_death_animation`)
	if err != nil {
		return nil, fmt.Errorf("heroCriticalQuery: %w", err)
	}
	defer rows.Close()
	statesByNoun := make(map[uint32][6]uint32)
	for rows.Next() {
		var nounID uint32
		var encoded string
		err = rows.Scan(&nounID, &encoded)
		if err != nil {
			return nil, fmt.Errorf("heroCriticalScan: %w", err)
		}
		var animations [6]string
		err = json.Unmarshal([]byte(encoded), &animations)
		if err != nil {
			return nil, fmt.Errorf("heroCriticalDecode[%d]: %w", nounID, err)
		}
		var states [6]uint32
		for index, animation := range animations {
			if animation != "" {
				states[index] = hashID(animation)
			}
		}
		statesByNoun[nounID] = states
	}
	err = rows.Err()
	if err != nil {
		return nil, fmt.Errorf("heroCriticalRows: %w", err)
	}
	return statesByNoun, nil
}
