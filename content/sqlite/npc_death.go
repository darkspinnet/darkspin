package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// writeNPCAnimationStates imports enemy idle, aggro and death states, and the
// ordinary critical death states of playable hero nouns.
func writeNPCAnimationStates(ctx context.Context, transaction *sql.Tx, installPath string) error {
	rows, err := transaction.QueryContext(ctx, "SELECT DISTINCT noun_name FROM non_player_class ORDER BY noun_name")
	if err != nil {
		return fmt.Errorf("deathNouns: %w", err)
	}
	nouns := make(map[uint32]string)
	for rows.Next() {
		var nounName string
		err = rows.Scan(&nounName)
		if err != nil {
			closeErr := rows.Close()
			return fmt.Errorf("deathNounScan: %w", errors.Join(err, closeErr))
		}
		nouns[hashID(strings.TrimSuffix(nounName, ".Noun"))] = nounName
	}
	rowErr := rows.Err()
	closeErr := rows.Close()
	if rowErr != nil || closeErr != nil {
		return fmt.Errorf("deathNounRows: %w", errors.Join(rowErr, closeErr))
	}
	r, err := os.Open(filepath.Join(installPath, "Data", "AssetData_Binary.package"))
	if err != nil {
		return fmt.Errorf("deathPackageOpen: %w", err)
	}
	defer r.Close()
	fi, err := r.Stat()
	if err != nil {
		return fmt.Errorf("deathPackageStat: %w", err)
	}
	pkg, err := importPackageReader(ctx, r, fi.Size())
	if err != nil {
		return fmt.Errorf("deathPackageRead: %w", err)
	}
	animations := make(map[uint32]string)
	criticalAnimations := make(map[uint32][12]string)
	aggroAnimations := make(map[uint32]NPCAggroAnimation)
	idleAnimations := make(map[uint32]NPCIdleAnimation)
	for index, entry := range pkg.Entries {
		if entry.Type != characterAnimationAssetType || entry.Group != nounAssetGroup {
			continue
		}
		decoded, openErr := pkg.Open(entry)
		if openErr != nil {
			return fmt.Errorf("deathAnimationOpen[%d]: %w", index, openErr)
		}
		payload, readErr := io.ReadAll(decoded)
		if readErr != nil {
			return fmt.Errorf("deathAnimationRead[%d]: %w", index, readErr)
		}
		criticalAnimations[uint32(entry.Instance)] = decodeCriticalDeathAnimations(payload)
		aggro, isAggroFound := decodeNPCAggroAnimation(payload)
		if isAggroFound {
			aggroAnimations[uint32(entry.Instance)] = aggro
		}
		idle := decodeNPCIdleAnimation(payload)
		if idle.PreAggroState != 0 || idle.PassiveEntryState != 0 {
			idleAnimations[uint32(entry.Instance)] = idle
		}
		for _, field := range bytes.Split(payload, []byte{0}) {
			animationName := string(field)
			if !strings.Contains(animationName, "_death") ||
				strings.Contains(animationName, "_crit") ||
				strings.Contains(animationName, "knockback") {
				continue
			}
			// Only select literal state names carried by this rig's resource.
			if strings.IndexFunc(animationName, isInvalidDeathStateRune) >= 0 {
				continue
			}
			animations[uint32(entry.Instance)] = animationName
			break
		}
	}
	for index, entry := range pkg.Entries {
		nounName, isNPC := nouns[uint32(entry.Instance)]
		if entry.Type != nounAssetType || entry.Group != nounAssetGroup {
			continue
		}
		decoded, openErr := pkg.Open(entry)
		if openErr != nil {
			return fmt.Errorf("deathNounOpen[%d]: %w", index, openErr)
		}
		payload, readErr := io.ReadAll(decoded)
		if readErr != nil {
			return fmt.Errorf("deathNounRead[%d]: %w", index, readErr)
		}
		rigName, isRigFound := readStringWithSuffix(payload, nounFixedSize, 8, ".CharacterAnimation")
		if !isRigFound {
			continue
		}
		rigID := hashID(strings.TrimSuffix(rigName, ".CharacterAnimation"))
		if !isNPC {
			writeErr := writeHeroCriticalDeath(ctx, transaction, payload, uint32(entry.Instance), criticalAnimations, rigID)
			if writeErr != nil {
				return fmt.Errorf("heroCritical[%d]: %w", index, writeErr)
			}
			continue
		}
		if idle, isIdleFound := idleAnimations[rigID]; isIdleFound {
			_, insertErr := transaction.ExecContext(ctx,
				"INSERT INTO npc_idle_animation (noun_name, pre_aggro_state, passive_entry_state) VALUES (?, ?, ?)",
				nounName, idle.PreAggroState, idle.PassiveEntryState)
			if insertErr != nil {
				return fmt.Errorf("idleInsert[%d]: %w", index, insertErr)
			}
		}
		if aggro, isAggroFound := aggroAnimations[rigID]; isAggroFound {
			_, insertErr := transaction.ExecContext(ctx,
				"INSERT INTO npc_aggro_animation (noun_name, animation_name, duration_ns) VALUES (?, ?, ?)",
				nounName, aggro.Name, int64(aggro.Duration))
			if insertErr != nil {
				return fmt.Errorf("aggroInsert[%d]: %w", index, insertErr)
			}
		}
		animationName := animations[rigID]
		if animationName == "" {
			continue
		}
		criticalNames := criticalAnimations[rigID]
		encodedNames, marshalErr := json.Marshal(criticalNames)
		if marshalErr != nil {
			return fmt.Errorf("deathCriticalMarshal[%d]: %w", index, marshalErr)
		}
		result, insertErr := transaction.ExecContext(ctx,
			"INSERT INTO npc_death_animation (noun_name, animation_name, critical_animation_names) VALUES (?, ?, ?)",
			nounName, animationName, string(encodedNames))
		if insertErr != nil {
			return fmt.Errorf("deathInsert[%d]: %w", index, insertErr)
		}
		count, countErr := result.RowsAffected()
		if countErr != nil {
			return fmt.Errorf("deathInsertCount[%d]: %w", index, countErr)
		}
		if count != 1 {
			return fmt.Errorf("deathInsertCount[%d]: got %d", index, count)
		}
	}
	return nil
}

// Build 103 A018D0 selects these exact CharacterAnimation fields for physical,
// technology, spacetime, life, elements and supernatural critical deaths.
// Resolve each stored state hash only against its own installed rig's names.
func decodeCriticalDeathAnimations(payload []byte) [12]string {
	var names [12]string
	if len(payload) < 0x218 {
		return names
	}
	namesByID := make(map[uint32]string)
	for _, field := range bytes.Split(payload, []byte{0}) {
		name := string(field)
		if name == "" || strings.IndexFunc(name, isInvalidDeathStateRune) >= 0 {
			continue
		}
		namesByID[hashID(name)] = name
	}
	for index, offset := range [...]int{0x164, 0x184, 0x204, 0x1c4, 0x1a4, 0x1e4, 0x174, 0x194, 0x214, 0x1d4, 0x1b4, 0x1f4} {
		stateID := binary.LittleEndian.Uint32(payload[offset : offset+4])
		if stateID != 0 {
			names[index] = namesByID[stateID]
		}
	}
	return names
}

func (e *Store) NPCCriticalDeathAnimations(ctx context.Context) (map[string][12]string, error) {
	if e == nil || e.database == nil || ctx == nil {
		return nil, errors.New("critical death catalog unavailable")
	}
	rows, err := e.database.QueryContext(ctx,
		"SELECT noun_name, critical_animation_names FROM npc_death_animation ORDER BY noun_name")
	if err != nil {
		return nil, fmt.Errorf("criticalQuery: %w", err)
	}
	animations := make(map[string][12]string)
	for rows.Next() {
		var nounName, encodedNames string
		err = rows.Scan(&nounName, &encodedNames)
		if err != nil {
			closeErr := rows.Close()
			return nil, fmt.Errorf("criticalScan: %w", errors.Join(err, closeErr))
		}
		var names [12]string
		err = json.Unmarshal([]byte(encodedNames), &names)
		if err != nil {
			closeErr := rows.Close()
			return nil, fmt.Errorf("criticalDecode: %w", errors.Join(err, closeErr))
		}
		animations[strings.ToLower(nounName)] = names
	}
	rowErr := rows.Err()
	closeErr := rows.Close()
	if rowErr != nil || closeErr != nil {
		return nil, fmt.Errorf("criticalRows: %w", errors.Join(rowErr, closeErr))
	}
	return animations, nil
}

func isInvalidDeathStateRune(character rune) bool {
	return character != '_' && (character < 'a' || character > 'z') &&
		(character < 'A' || character > 'Z') && (character < '0' || character > '9')
}

func (e *Store) NPCDeathAnimations(ctx context.Context) (map[string]string, error) {
	if e == nil || e.database == nil || ctx == nil {
		return nil, errors.New("death catalog unavailable")
	}
	rows, err := e.database.QueryContext(ctx,
		"SELECT noun_name, animation_name FROM npc_death_animation ORDER BY noun_name")
	if err != nil {
		return nil, fmt.Errorf("deathQuery: %w", err)
	}
	defer rows.Close()
	animations := make(map[string]string)
	for rows.Next() {
		var nounName, animationName string
		err = rows.Scan(&nounName, &animationName)
		if err != nil {
			return nil, fmt.Errorf("deathScan: %w", err)
		}
		animations[strings.ToLower(nounName)] = animationName
	}
	err = rows.Err()
	if err != nil {
		return nil, fmt.Errorf("deathRows: %w", err)
	}
	return animations, nil
}
