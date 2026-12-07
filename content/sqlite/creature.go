package sqlite

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	nounFixedSize        = 480
	playerClassFixedSize = 256
	playerClassAssetType = 0xe51118c3
	playerClassStatSize  = 88
	playerClassStatType  = 0x474940a5
	descriptionLocaleKey = "0x0acaf252"
)

var creatureAbilitySlots = []string{"basic", "special_1", "special_2", "random", "passive"}

type creatureTemplate struct {
	ID                  uint32
	NameLocaleKey       string
	Name                string
	ElementType         string
	ClassType           string
	UnlockLevel         uint32
	WeaponMinDamage     float64
	WeaponMaxDamage     float64
	StatTemplate        string
	StatCaps            [8]float32
	SharedAbilityOffset [3]float32
	IsHandPresent       bool
	IsFootPresent       bool
	BasicAbilityID      uint32
	Ability             map[string]string
}

type nounIdentity struct {
	BaseName        string
	PlayerClassName string
}

type playerClassIdentity struct {
	AttributeAsset      string
	NameLocaleKey       string
	ElementType         string
	ClassType           string
	UnlockLevel         uint32
	WeaponMinDamage     float64
	WeaponMaxDamage     float64
	SharedAbilityOffset [3]float32
	IsHandPresent       bool
	IsFootPresent       bool
	BasicAbility        string
	BasicAbilityID      uint32
	SpecialAbility1     string
	SpecialAbility2     string
	RandomAbility       string
	PassiveAbility      string
}

func writeCreatureTemplates(ctx context.Context, transaction *sql.Tx, installPath string) error {
	packagePath := filepath.Join(installPath, "Data", "AssetData_Binary.package")
	r, err := os.Open(packagePath)
	if err != nil {
		return fmt.Errorf("packageOpen: %w", err)
	}
	defer r.Close()
	fi, err := r.Stat()
	if err != nil {
		return fmt.Errorf("packageStat: %w", err)
	}
	pkg, err := importPackageReader(ctx, r, fi.Size())
	if err != nil {
		return fmt.Errorf("packageRead: %w", err)
	}
	nouns := make([]nounIdentity, 0, 100)
	classesByID := make(map[uint64]playerClassIdentity, 100)
	statTemplates := make(map[uint32]string, 100)
	statCapsByIDs := make(map[uint32][8]float32, 100)
	for ordinal, entry := range pkg.Entries {
		select {
		case <-ctx.Done():
			return fmt.Errorf("scanContext: %w", ctx.Err())
		default:
		}
		if entry.Group != 0 || (entry.Type != nounAssetType && entry.Type != playerClassAssetType && entry.Type != playerClassStatType) {
			continue
		}
		decoded, openErr := pkg.Open(entry)
		if openErr != nil {
			return fmt.Errorf("payloadOpen[%d]: %w", ordinal, openErr)
		}
		payload, readErr := io.ReadAll(decoded)
		if readErr != nil {
			return fmt.Errorf("payloadRead[%d]: %w", ordinal, readErr)
		}
		switch entry.Type {
		case nounAssetType:
			noun, isNoun := decodePlayerNoun(payload)
			if isNoun {
				// All playable build-103 nouns have the same stem as their
				// PlayerClass. Verify it against the noun's own package key.
				if entry.Instance != uint64(hashID(noun.BaseName)) {
					return fmt.Errorf("nounInstance[%d]: %s does not match %#x", ordinal, noun.BaseName, entry.Instance)
				}
				nouns = append(nouns, noun)
			}
		case playerClassAssetType:
			class, isClass := decodePlayerClass(payload)
			if isClass {
				classesByID[entry.Instance] = class
			}
		case playerClassStatType:
			statTemplate, isStatTemplate := decodePlayerClassStats(payload)
			if isStatTemplate {
				statTemplates[uint32(entry.Instance)] = statTemplate
				statCaps, capErr := decodePlayerClassStatCaps(payload)
				if capErr != nil {
					return fmt.Errorf("classCap[%d]: %w", ordinal, capErr)
				}
				statCapsByIDs[uint32(entry.Instance)] = statCaps
			}
		}
	}
	if len(pkg.Entries) == 0 {
		return nil
	}
	if len(nouns) != 100 {
		return fmt.Errorf("nounCount: got %d, want 100", len(nouns))
	}
	templates := make([]creatureTemplate, 0, len(nouns))
	for _, noun := range nouns {
		classID := hashID(strings.TrimSuffix(noun.PlayerClassName, ".PlayerClass"))
		class, isFound := classesByID[uint64(classID)]
		if !isFound {
			return fmt.Errorf("classMissing[%s]: %s", noun.BaseName, noun.PlayerClassName)
		}
		statID := hashID(strings.TrimSuffix(class.AttributeAsset, ".ClassAttributes"))
		statTemplate, isFound := statTemplates[statID]
		if !isFound {
			return fmt.Errorf("statMissing[%s]: %s", noun.BaseName, class.AttributeAsset)
		}
		baseName := strings.SplitN(class.NameLocaleKey, "!", 2)[0]
		templates = append(templates, creatureTemplate{
			ID:                  hashID(noun.BaseName + ".Noun"),
			NameLocaleKey:       localeKey(class.NameLocaleKey),
			Name:                creatureAuthoredVariant(baseName+" "+creatureVariant(noun.BaseName), localeKey(class.NameLocaleKey)),
			ElementType:         class.ElementType,
			ClassType:           class.ClassType,
			UnlockLevel:         class.UnlockLevel,
			WeaponMinDamage:     class.WeaponMinDamage,
			WeaponMaxDamage:     class.WeaponMaxDamage,
			StatTemplate:        statTemplate,
			StatCaps:            statCapsByIDs[statID],
			SharedAbilityOffset: class.SharedAbilityOffset,
			IsHandPresent:       class.IsHandPresent,
			IsFootPresent:       class.IsFootPresent,
			BasicAbilityID:      class.BasicAbilityID,
			Ability: map[string]string{
				"basic":     class.BasicAbility,
				"special_1": class.SpecialAbility1,
				"special_2": class.SpecialAbility2,
				"random":    class.RandomAbility,
				"passive":   class.PassiveAbility,
			},
		})
	}
	sort.Slice(templates, func(left, right int) bool { return templates[left].ID < templates[right].ID })
	return insertCreatureTemplates(ctx, transaction, templates)
}

func decodePlayerNoun(payload []byte) (nounIdentity, bool) {
	if len(payload) <= nounFixedSize || payload[330] != 1 || payload[331] != 1 {
		return nounIdentity{}, false
	}
	playerClassName, isFound := readStringWithSuffix(payload, nounFixedSize, 5, ".PlayerClass")
	if !isFound {
		return nounIdentity{}, false
	}
	baseName := strings.TrimSuffix(playerClassName, ".PlayerClass")
	if !strings.HasPrefix(strings.ToLower(baseName), "pc_") {
		return nounIdentity{}, false
	}
	return nounIdentity{BaseName: baseName, PlayerClassName: playerClassName}, true
}

func readStringWithSuffix(payload []byte, offset, count int, suffix string) (string, bool) {
	for index := 0; index < count; index++ {
		if offset >= len(payload) {
			return "", false
		}
		end := offset
		for end < len(payload) && payload[end] != 0 {
			if payload[end] < 0x20 || payload[end] > 0x7e {
				return "", false
			}
			end++
		}
		if end == len(payload) {
			return "", false
		}
		field := string(payload[offset:end])
		if strings.HasSuffix(field, suffix) {
			return field, true
		}
		offset = end + 1
	}
	return "", false
}

func decodePlayerClass(payload []byte) (playerClassIdentity, bool) {
	if len(payload) <= playerClassFixedSize {
		return playerClassIdentity{}, false
	}
	element := int(binary.LittleEndian.Uint32(payload[4:8]))
	class := int(binary.LittleEndian.Uint32(payload[72:76]))
	if element < 0 || element > 4 || class < 0 || class > 2 {
		return playerClassIdentity{}, false
	}
	fields, err := readStrings(payload, playerClassFixedSize, 10)
	if err != nil || !strings.Contains(fields[1], "!0x") || !strings.HasSuffix(fields[9], ".ClassAttributes") {
		return playerClassIdentity{}, false
	}
	baseName := strings.TrimSuffix(fields[9], ".ClassAttributes")
	if !strings.HasPrefix(strings.ToLower(baseName), "pc_") {
		return playerClassIdentity{}, false
	}
	minimumDamage := math.Float32frombits(binary.LittleEndian.Uint32(payload[232:236]))
	maximumDamage := math.Float32frombits(binary.LittleEndian.Uint32(payload[236:240]))
	// Build 103 GetSharedAbilityOffset reads these three PlayerClass floats.
	offset := [3]float32{
		math.Float32frombits(binary.LittleEndian.Uint32(payload[0xac:0xb0])),
		math.Float32frombits(binary.LittleEndian.Uint32(payload[0xb0:0xb4])),
		math.Float32frombits(binary.LittleEndian.Uint32(payload[0xb4:0xb8])),
	}
	for _, component := range offset {
		if math.IsNaN(float64(component)) || math.IsInf(float64(component), 0) {
			return playerClassIdentity{}, false
		}
	}
	return playerClassIdentity{
		AttributeAsset: fields[9], NameLocaleKey: fields[1], ElementType: creatureElement(element), ClassType: creatureClass(class),
		SharedAbilityOffset: offset,
		// Build-103 PlayerClass.unlockLevel is the uint32 at fixed offset 80.
		UnlockLevel:     binary.LittleEndian.Uint32(payload[80:84]),
		WeaponMinDamage: float64(minimumDamage), WeaponMaxDamage: float64(maximumDamage),
		// Build-103 PlayerClass stores noHands and noFeet after the editable part count.
		IsHandPresent: payload[248] == 0, IsFootPresent: payload[249] == 0,
		BasicAbility: fields[4], BasicAbilityID: binary.LittleEndian.Uint32(payload[84:88]),
		SpecialAbility1: fields[7], SpecialAbility2: fields[5], RandomAbility: fields[6], PassiveAbility: fields[8],
	}, true
}

func decodePlayerClassStats(payload []byte) (string, bool) {
	if len(payload) != playerClassStatSize {
		return "", false
	}
	field := func(index int) float64 {
		offset := index * 4
		bits := binary.LittleEndian.Uint32(payload[offset : offset+4])
		return float64(math.Float32frombits(bits))
	}
	baseHealth := field(0)
	basePower := field(1)
	strength := field(2)
	dexterity := field(3)
	mind := field(4)
	baseDodge := field(5)
	baseResist := field(7)
	baseCritical := field(8)
	stats := []float64{baseHealth, basePower, strength, dexterity, mind, baseDodge, baseResist, baseCritical}
	for _, stat := range stats {
		if math.IsNaN(stat) || math.IsInf(stat, 0) || stat < 0 || stat > 100000 {
			return "", false
		}
	}
	// Build 103 adds the full Strength contribution to base health.
	health := baseHealth + strength*5
	power := basePower + mind
	dodge := baseDodge + dexterity*6
	resist := baseResist + mind*6
	critical := baseCritical + dexterity*4
	return fmt.Sprintf(
		"STR,%.0f,0;DEX,%.0f,0;MIND,%.0f,0;HLTH,%.0f,0;MANA,%.0f,0;PDEF,%.0f,0;EDEF,%.0f,0;CRTR,%.0f,0;",
		math.Round(strength), math.Round(dexterity), math.Round(mind), math.Round(health),
		math.Round(power), math.Round(dodge), math.Round(resist), math.Round(critical),
	), true
}

func readStrings(payload []byte, offset, count int) ([]string, error) {
	result := make([]string, 0, count)
	for len(result) < count {
		if offset >= len(payload) {
			return nil, errors.New("stringOffset: exceeds payload")
		}
		end := offset
		for end < len(payload) && payload[end] != 0 {
			if payload[end] < 0x20 || payload[end] > 0x7e {
				return nil, fmt.Errorf("stringByte: 0x%02x at %d", payload[end], end)
			}
			end++
		}
		if end == len(payload) {
			return nil, errors.New("stringEnd: missing terminator")
		}
		result = append(result, string(payload[offset:end]))
		offset = end + 1
	}
	return result, nil
}

func insertCreatureTemplates(ctx context.Context, transaction *sql.Tx, templates []creatureTemplate) error {
	templateStatement, err := transaction.PrepareContext(ctx, `
		INSERT INTO creature_template
		(id, name_locale_key, description_locale_key, name, element_type, class_type, unlock_level,
		 weapon_min_damage, weapon_max_damage, gear_score, stat_template, stat_cap,
		 ability_passive, ability_basic, ability_random, ability_special_1, ability_special_2,
		 is_hand_present, is_foot_present)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("templatePrepare: %w", err)
	}
	defer templateStatement.Close()
	offsetStatement, err := transaction.PrepareContext(ctx, `
		INSERT INTO creature_shared_ability_offset (creature_template_id, offset_x, offset_y, offset_z)
		VALUES (?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("abilityOffsetPrepare: %w", err)
	}
	defer offsetStatement.Close()
	abilityStatement, err := transaction.PrepareContext(ctx, `
		INSERT INTO creature_template_ability (creature_template_id, slot, asset_name)
		VALUES (?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("abilityPrepare: %w", err)
	}
	defer abilityStatement.Close()
	for _, template := range templates {
		abilityPassive, abilityErr := creatureAbilityID(template.Ability["passive"])
		if abilityErr != nil {
			return fmt.Errorf("abilityPassive[%d]: %w", template.ID, abilityErr)
		}
		abilityBasic := template.BasicAbilityID
		if abilityBasic == 0 {
			abilityBasic, abilityErr = creatureAbilityID(template.Ability["basic"])
			if abilityErr != nil {
				return fmt.Errorf("abilityBasic[%d]: %w", template.ID, abilityErr)
			}
		}
		abilityRandom, abilityErr := creatureAbilityID(template.Ability["random"])
		if abilityErr != nil {
			return fmt.Errorf("abilityRandom[%d]: %w", template.ID, abilityErr)
		}
		abilitySpecial1, abilityErr := creatureAbilityID(template.Ability["special_1"])
		if abilityErr != nil {
			return fmt.Errorf("abilitySpecial1[%d]: %w", template.ID, abilityErr)
		}
		abilitySpecial2, abilityErr := creatureAbilityID(template.Ability["special_2"])
		if abilityErr != nil {
			return fmt.Errorf("abilitySpecial2[%d]: %w", template.ID, abilityErr)
		}
		result, insertErr := templateStatement.ExecContext(ctx, template.ID, template.NameLocaleKey, descriptionLocaleKey, template.Name,
			template.ElementType, template.ClassType, template.UnlockLevel, template.WeaponMinDamage, template.WeaponMaxDamage,
			template.StatTemplate, encodeStatCaps(template.StatCaps),
			abilityPassive, abilityBasic, abilityRandom, abilitySpecial1, abilitySpecial2,
			template.IsHandPresent, template.IsFootPresent)
		if insertErr != nil {
			return fmt.Errorf("templateRow[%d]: %w", template.ID, insertErr)
		}
		count, countErr := result.RowsAffected()
		if countErr != nil {
			return fmt.Errorf("templateRows[%d]: %w", template.ID, countErr)
		}
		if count != 1 {
			return fmt.Errorf("templateCount[%d]: got %d, want 1", template.ID, count)
		}
		offset := template.SharedAbilityOffset
		offsetResult, offsetErr := offsetStatement.ExecContext(ctx, template.ID, offset[0], offset[1], offset[2])
		if offsetErr != nil {
			return fmt.Errorf("abilityOffsetInsert[%d]: %w", template.ID, offsetErr)
		}
		offsetCount, offsetErr := offsetResult.RowsAffected()
		if offsetErr != nil {
			return fmt.Errorf("abilityOffsetRows[%d]: %w", template.ID, offsetErr)
		}
		if offsetCount != 1 {
			return fmt.Errorf("abilityOffsetCount[%d]: got %d, want 1", template.ID, offsetCount)
		}
		for _, slot := range creatureAbilitySlots {
			abilityName := template.Ability[slot]
			if abilityName == "" || abilityName == "0" {
				continue
			}
			_, err = abilityStatement.ExecContext(ctx, template.ID, slot, abilityName)
			if err != nil {
				return fmt.Errorf("abilityRow[%d:%s]: %w", template.ID, slot, err)
			}
		}
	}
	return nil
}

func creatureAbilityID(assetName string) (uint32, error) {
	if assetName == "" || assetName == "0" {
		return 0, nil
	}
	parsedID, err := strconv.ParseUint(assetName, 10, 32)
	if err == nil {
		return uint32(parsedID), nil
	}
	var numberErr *strconv.NumError
	if errors.As(err, &numberErr) && errors.Is(numberErr.Err, strconv.ErrRange) {
		return 0, fmt.Errorf("abilityParse: %w", err)
	}
	return hashID(assetName), nil
}

func localeKey(authored string) string {
	parts := strings.SplitN(authored, "!", 2)
	if len(parts) != 2 {
		return ""
	}
	return strings.ToLower(parts[1])
}

// writeCreatureTemplates stores the authored localization table name followed
// by a variant suffix, not translated display text. Recover that table for
// existing content databases: beta/gamma/delta keys are shared by every hero.
func creatureLocalizationTableID(name string) (uint32, error) {
	separator := strings.LastIndexByte(name, ' ')
	if separator <= 0 {
		return 0, fmt.Errorf("creature localization name %q has no variant", name)
	}
	switch name[separator+1:] {
	case "Alpha", "Beta", "Gamma", "Delta":
		return hashID(name[:separator]), nil
	default:
		return 0, fmt.Errorf("creature localization name %q has an unknown variant", name)
	}
}

func creatureVariant(baseName string) string {
	switch {
	case strings.HasSuffix(strings.ToLower(baseName), "_v1"):
		return "Beta"
	case strings.HasSuffix(strings.ToLower(baseName), "_v2"):
		return "Gamma"
	case strings.HasSuffix(strings.ToLower(baseName), "_v3"):
		return "Delta"
	default:
		return "Alpha"
	}
}

// The PlayerClass localization key identifies the displayed variant directly.
func creatureAuthoredVariant(name, nameLocaleKey string) string {
	variant := ""
	switch strings.ToLower(nameLocaleKey) {
	case "0x0b6527ab":
		variant = "Beta"
	case "0x0b6527ac":
		variant = "Gamma"
	case "0x0b6527ad":
		variant = "Delta"
	default:
		return name
	}
	separator := strings.LastIndexByte(name, ' ')
	if separator <= 0 {
		return name
	}
	return name[:separator+1] + variant
}

func creatureElement(element int) string {
	return map[int]string{0: "CYBER", 1: "CHRONO", 2: "BIO", 3: "PLASMA", 4: "NECRO"}[element]
}

func creatureClass(class int) string {
	return map[int]string{0: "SENTINEL", 1: "RAVAGER", 2: "TEMPEST"}[class]
}

func hashID(name string) uint32 {
	hash := uint32(0x811c9dc5)
	for index := 0; index < len(name); index++ {
		hash *= 0x01000193
		character := name[index]
		if character >= 'A' && character <= 'Z' {
			character += 'a' - 'A'
		}
		hash ^= uint32(character)
	}
	return hash
}
