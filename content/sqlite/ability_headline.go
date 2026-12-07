package sqlite

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/darkspinnet/darkspin/content/lua51"
)

func (e *Store) enrichCreatureAbilityHeadlines(ctx context.Context, templates map[uint32]*CreatureTemplate) error {
	for _, table := range []string{"lua_chunk", "lua_string_constant", "server_data"} {
		isStored, err := hasTable(ctx, e.database, table)
		if err != nil {
			return fmt.Errorf("headlineTable[%s]: %w", table, err)
		}
		if !isStored {
			return nil
		}
	}
	rows, err := e.database.QueryContext(ctx, `
		SELECT DISTINCT ability.creature_template_id, ability.slot, ability.asset_name, identity.lua_chunk_id
		FROM creature_template_ability AS ability
		JOIN lua_string_constant AS identity ON identity.string_constant = ability.asset_name COLLATE NOCASE
		JOIN lua_string_constant AS selector ON selector.lua_chunk_id = identity.lua_chunk_id
		  AND selector.string_constant = 'primaryAttributeStat'
		ORDER BY ability.creature_template_id, ability.slot, identity.lua_chunk_id`)
	if err != nil {
		return fmt.Errorf("headlineQuery: %w", err)
	}
	type candidate struct {
		creatureID uint32
		slot       string
		asset      string
		chunkID    int64
	}
	candidates := make([]candidate, 0)
	for rows.Next() {
		var record candidate
		err = rows.Scan(&record.creatureID, &record.slot, &record.asset, &record.chunkID)
		if err != nil {
			return fmt.Errorf("headlineScan: %w", errors.Join(err, rows.Close()))
		}
		candidates = append(candidates, record)
	}
	err = errors.Join(rows.Err(), rows.Close())
	if err != nil {
		return fmt.Errorf("headlineRows: %w", err)
	}
	headlinesByChunk := make(map[int64]map[string]lua51.AbilityHeadline)
	for _, record := range candidates {
		template := templates[record.creatureID]
		if template == nil {
			continue
		}
		headlines, isLoaded := headlinesByChunk[record.chunkID]
		if !isLoaded {
			chunk, loadErr := e.LuaChunk(ctx, record.chunkID)
			if loadErr != nil {
				return fmt.Errorf("headlineChunk[%d]: %w", record.chunkID, loadErr)
			}
			inspection, inspectErr := lua51.Inspect(chunk.Bytecode)
			if inspectErr != nil {
				return fmt.Errorf("headlineInspect[%d]: %w", record.chunkID, inspectErr)
			}
			headlines = lua51.AbilityHeadlines(inspection)
			headlinesByChunk[record.chunkID] = headlines
		}
		for ability, headline := range headlines {
			if !strings.EqualFold(ability, record.asset) {
				continue
			}
			if template.AbilityHeadlines == nil {
				template.AbilityHeadlines = make(map[string]lua51.AbilityHeadline)
			}
			if previous, isFound := template.AbilityHeadlines[record.slot]; isFound && previous != headline {
				// Ambiguous registrations carry no proven display selector.
				template.AbilityHeadlines[record.slot] = lua51.AbilityHeadline{}
				continue
			}
			template.AbilityHeadlines[record.slot] = headline
		}
	}
	return nil
}
