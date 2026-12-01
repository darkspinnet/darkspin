package sqlite

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/darkspinnet/darkspin/content/render/prop"
)

const statCapScalePropertyID = uint32(0xf11b9979)

// Build 103 9E2020 reads these ClassAttributes float slots in the same
// STR, DEX, MIND, HLTH, MANA, PDEF, EDEF, CRTR order as StatTemplate.
func decodePlayerClassStatCaps(payload []byte) ([8]float32, error) {
	if len(payload) != playerClassStatSize {
		return [8]float32{}, errors.New("invalid class stat payload size")
	}
	slots := [...]int{15, 16, 17, 13, 14, 18, 20, 21}
	var statCaps [8]float32
	for index, slot := range slots {
		statCap := math.Float32frombits(binary.LittleEndian.Uint32(payload[slot*4:]))
		if math.IsNaN(float64(statCap)) || math.IsInf(float64(statCap), 0) {
			return [8]float32{}, fmt.Errorf("invalid class stat cap at slot %d", slot)
		}
		statCaps[index] = statCap
	}
	return statCaps, nil
}

func encodeStatCaps(statCaps [8]float32) []byte {
	payload := make([]byte, len(statCaps)*4)
	for index, statCap := range statCaps {
		binary.LittleEndian.PutUint32(payload[index*4:], math.Float32bits(statCap))
	}
	return payload
}

func decodeStatCaps(payload []byte) ([8]float32, error) {
	var statCaps [8]float32
	err := validateStatCapPayload(payload)
	if err != nil {
		return statCaps, fmt.Errorf("statCapDecode: %w", err)
	}
	for index := range statCaps {
		statCaps[index] = math.Float32frombits(binary.LittleEndian.Uint32(payload[index*4:]))
	}
	return statCaps, nil
}

func validateStatCapPayload(payload []byte) error {
	if len(payload) != 8*4 {
		return errors.New("invalid stored stat cap size")
	}
	for index := 0; index < 8; index++ {
		statCap := math.Float32frombits(binary.LittleEndian.Uint32(payload[index*4:]))
		if math.IsNaN(float64(statCap)) || math.IsInf(float64(statCap), 0) {
			return fmt.Errorf("invalid stored stat cap at index %d", index)
		}
	}
	return nil
}

func writeHeroStatTuning(ctx context.Context, transaction *sql.Tx, installPath string) error {
	labs, resourceID, err := readMirrorTuningResource(ctx, transaction, installPath,
		"ServerData.package", prop.ResourceType, directorCompositionIdentity, directorCompositionIdentity)
	if err != nil {
		return fmt.Errorf("statLabs: %w", err)
	}
	document, err := prop.Decode(labs)
	if err != nil {
		return fmt.Errorf("statProperties: %w", err)
	}
	var payload []byte
	for _, property := range document.Properties {
		if property.ID != statCapScalePropertyID {
			continue
		}
		if payload != nil {
			return errors.New("duplicate stat cap rank scale property")
		}
		if property.Type != prop.TypeFloat || !property.IsArray || len(property.Items) == 0 {
			return errors.New("stat cap rank scale requires a nonempty float array")
		}
		payload = make([]byte, len(property.Items)*4)
		for index, item := range property.Items {
			if len(item) != 4 {
				return fmt.Errorf("statScaleSize[%d]: got %d", index, len(item))
			}
			binary.LittleEndian.PutUint32(payload[index*4:], binary.BigEndian.Uint32(item))
		}
	}
	if payload == nil {
		return errors.New("stat cap rank scale property missing")
	}
	err = validateStatCapScalePayload(payload)
	if err != nil {
		return fmt.Errorf("statScaleDecode: %w", err)
	}
	result, err := transaction.ExecContext(ctx, `INSERT INTO hero_stat_tuning
		(id, content_source_resource_id, rank_scale) VALUES (1, ?, ?)`, resourceID, payload)
	if err != nil {
		return fmt.Errorf("statScaleInsert: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("statScaleRows: %w", err)
	}
	if count != 1 {
		return fmt.Errorf("statScaleCount: got %d, want 1", count)
	}
	return nil
}

func decodeStatCapScales(payload []byte) ([]float32, error) {
	err := validateStatCapScalePayload(payload)
	if err != nil {
		return nil, fmt.Errorf("statScaleDecode: %w", err)
	}
	scales := make([]float32, len(payload)/4)
	for index := range scales {
		scales[index] = math.Float32frombits(binary.LittleEndian.Uint32(payload[index*4:]))
	}
	return scales, nil
}

func validateStatCapScalePayload(payload []byte) error {
	if len(payload) == 0 || len(payload)%4 != 0 {
		return errors.New("invalid stat cap rank scale size")
	}
	for index := 0; index < len(payload)/4; index++ {
		scale := math.Float32frombits(binary.LittleEndian.Uint32(payload[index*4:]))
		if math.IsNaN(float64(scale)) || math.IsInf(float64(scale), 0) || scale <= 0 {
			return fmt.Errorf("invalid stat cap rank scale at index %d", index)
		}
	}
	return nil
}

// StatCapScales reads the installed Labs purchased-rank scaling table used by
// build 103 9CEA60. Its authored array length is retained without padding.
func (e *Store) StatCapScales(ctx context.Context) ([]float32, error) {
	if e == nil || e.database == nil || ctx == nil {
		return nil, errors.New("stat cap scale store unavailable")
	}
	var payload []byte
	err := e.database.QueryRowContext(ctx, "SELECT rank_scale FROM hero_stat_tuning WHERE id=1").Scan(&payload)
	if err != nil {
		return nil, fmt.Errorf("statScaleQuery: %w", err)
	}
	scales, err := decodeStatCapScales(payload)
	if err != nil {
		return nil, fmt.Errorf("statScaleStored: %w", err)
	}
	return scales, nil
}

func verifyHeroStatTuning(ctx context.Context, database *sql.DB) (resultErr error) {
	var count int
	err := database.QueryRowContext(ctx, "SELECT COUNT(*) FROM hero_stat_tuning").Scan(&count)
	if err != nil {
		return fmt.Errorf("statTuningCount: %w", err)
	}
	if count != 1 {
		return fmt.Errorf("statTuningCount: got %d, want 1", count)
	}
	var scalePayload []byte
	err = database.QueryRowContext(ctx, `SELECT tuning.rank_scale FROM hero_stat_tuning AS tuning
		JOIN content_source_resource AS resource ON resource.id=tuning.content_source_resource_id
		JOIN content_source_package AS package ON package.id=resource.content_source_package_id
		WHERE tuning.id=1 AND package.package_name='ServerData.package'
		AND resource.type_id=? AND resource.group_id=? AND resource.instance_id=?`,
		prop.ResourceType, directorCompositionIdentity, directorCompositionIdentity).Scan(&scalePayload)
	if err != nil {
		return fmt.Errorf("statTuningSource: %w", err)
	}
	err = validateStatCapScalePayload(scalePayload)
	if err != nil {
		return fmt.Errorf("statTuningScale: %w", err)
	}
	rows, err := database.QueryContext(ctx, "SELECT id, stat_cap FROM creature_template")
	if err != nil {
		return fmt.Errorf("statCapQuery: %w", err)
	}
	defer closeContentRows(rows, &resultErr)
	for rows.Next() {
		var nounID uint32
		var payload []byte
		err = rows.Scan(&nounID, &payload)
		if err != nil {
			return fmt.Errorf("statCapScan: %w", err)
		}
		err = validateStatCapPayload(payload)
		if err != nil {
			return fmt.Errorf("statCapStored[%d]: %w", nounID, err)
		}
	}
	err = rows.Err()
	if err != nil {
		return fmt.Errorf("statCapRows: %w", err)
	}
	return nil
}
