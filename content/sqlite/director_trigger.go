package sqlite

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
)

// Read the cached build-103 resources for fields outside the legacy
// marker projections. Each affected marker set is decoded once.
func (e *Store) readDirectorMarkerResources(ctx context.Context, director *LevelDirector) error {
	for setIndex := range director.MarkerSets {
		set := &director.MarkerSets[setIndex]
		var triggerIndexes []int
		for triggerIndex, trigger := range set.Triggers {
			if strings.EqualFold(trigger.NounName, "TriggerZone.Noun") && trigger.SpawnTrigger == nil {
				triggerIndexes = append(triggerIndexes, triggerIndex)
			}
		}
		var barrierIndexes []int
		for markerIndex, marker := range set.Markers {
			if strings.EqualFold(marker.NounName, "TestDoor_design_blockin_horde_open.Noun") {
				barrierIndexes = append(barrierIndexes, markerIndex)
			}
		}
		if len(triggerIndexes) == 0 && len(barrierIndexes) == 0 {
			continue
		}
		var compressedPayload []byte
		var expectedDigest string
		var expectedSize int
		err := e.database.QueryRowContext(ctx, `
			SELECT source_payload, COALESCE(source_sha256, ''), COALESCE(source_size, 0)
			FROM level_marker_set WHERE level_id=? AND ordinal=?`, director.LevelID, set.Ordinal).
			Scan(&compressedPayload, &expectedDigest, &expectedSize)
		if err != nil {
			return fmt.Errorf("markerResource[%d]: %w", set.Ordinal, err)
		}
		if len(compressedPayload) == 0 {
			continue
		}
		payload, err := decompressContent(compressedPayload)
		if err != nil {
			return fmt.Errorf("markerDecompress[%d]: %w", set.Ordinal, err)
		}
		if len(payload) != expectedSize || fmt.Sprintf("%x", sha256.Sum256(payload)) != expectedDigest {
			return fmt.Errorf("markerDigest[%d]: marker resource mismatch", set.Ordinal)
		}
		decoded, err := decodeMarkerSetAsset(payload)
		if err != nil {
			return fmt.Errorf("markerDecode[%d]: %w", set.Ordinal, err)
		}
		for _, triggerIndex := range triggerIndexes {
			trigger := &set.Triggers[triggerIndex]
			if trigger.Ordinal < 0 || trigger.Ordinal >= len(decoded.markers) ||
				decoded.markers[trigger.Ordinal].markerID != trigger.MarkerID {
				return fmt.Errorf("triggerMarker[%d]: marker %d mismatch", set.Ordinal, trigger.MarkerID)
			}
			trigger.SharedTrigger = decoded.markers[trigger.Ordinal].trigger
		}
		for _, markerIndex := range barrierIndexes {
			marker := &set.Markers[markerIndex]
			if marker.Ordinal < 0 || marker.Ordinal >= len(decoded.markers) ||
				decoded.markers[marker.Ordinal].markerID != marker.MarkerID {
				return fmt.Errorf("barrierMarker[%d]: marker %d mismatch", set.Ordinal, marker.MarkerID)
			}
			marker.DefaultGraphicsState = decoded.markers[marker.Ordinal].defaultGraphicsState
		}
	}
	return nil
}
