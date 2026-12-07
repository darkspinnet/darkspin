package sqlite

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
)

type NounProjectile struct {
	CreatureVolume *NounProjectileVolume
	OtherVolume    *NounProjectileVolume
	TargetType     uint32
}

type NounProjectileVolume struct {
	Shape        uint32
	BoxDimension [3]float32
	SphereRadius float32
}

func decodeNounProjectile(cursor *assetCursor, base int) (*NounProjectile, error) {
	payload := cursor.payload
	definition := &NounProjectile{TargetType: binary.LittleEndian.Uint32(payload[base+8:])}
	for index, destination := range [...]**NounProjectileVolume{&definition.CreatureVolume, &definition.OtherVolume} {
		volumeBase, err := cursor.optionalBody(base+index*4, 20)
		if err != nil {
			return nil, fmt.Errorf("volumeBody[%d]: %w", index, err)
		}
		if volumeBase < 0 {
			continue
		}
		*destination = &NounProjectileVolume{
			Shape: binary.LittleEndian.Uint32(payload[volumeBase:]), SphereRadius: readFloat32(payload, volumeBase+16),
			BoxDimension: [3]float32{readFloat32(payload, volumeBase+4), readFloat32(payload, volumeBase+8), readFloat32(payload, volumeBase+12)},
		}
	}
	return definition, nil
}

func writeNounProjectile(ctx context.Context, transaction *sql.Tx, ordinal int, definition *NounProjectile) error {
	encoded, err := json.Marshal(definition)
	if err != nil {
		return fmt.Errorf("definitionEncode: %w", err)
	}
	result, err := transaction.ExecContext(ctx, `INSERT INTO noun_projectile (content_source_resource_id, definition)
		SELECT resource.id, ? FROM content_source_resource AS resource
		JOIN content_source_package AS package ON package.id=resource.content_source_package_id
		WHERE package.package_name=? AND resource.ordinal=?`, string(encoded), lootAssetPackage, ordinal)
	if err != nil {
		return fmt.Errorf("definitionInsert: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("definitionRows: %w", err)
	}
	if count != 1 {
		return fmt.Errorf("definitionCount: got %d, want 1", count)
	}
	return nil
}

func (e *Store) NounProjectileDefinitions(ctx context.Context) (map[uint32]NounProjectile, error) {
	var isPresent bool
	err := e.database.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='noun_projectile')`).Scan(&isPresent)
	if err != nil {
		return nil, fmt.Errorf("definitionTable: %w", err)
	}
	if !isPresent {
		return nil, nil
	}
	rows, err := e.database.QueryContext(ctx, `SELECT resource.instance_id, projectile.definition
		FROM noun_projectile AS projectile JOIN content_source_resource AS resource ON resource.id=projectile.content_source_resource_id`)
	if err != nil {
		return nil, fmt.Errorf("definitionQuery: %w", err)
	}
	defer rows.Close()
	definitions := make(map[uint32]NounProjectile)
	for rows.Next() {
		var instanceID uint32
		var encoded string
		err = rows.Scan(&instanceID, &encoded)
		if err != nil {
			return nil, fmt.Errorf("definitionScan: %w", err)
		}
		var definition NounProjectile
		err = json.Unmarshal([]byte(encoded), &definition)
		if err != nil {
			return nil, fmt.Errorf("definitionDecode[%d]: %w", instanceID, err)
		}
		definitions[instanceID] = definition
	}
	err = rows.Err()
	if err != nil {
		return nil, fmt.Errorf("definitionRead: %w", err)
	}
	return definitions, nil
}
