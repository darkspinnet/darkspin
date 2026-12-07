package sqlite

import (
	"encoding/binary"
	"fmt"
)

// Build 103's cLabsMarker visits these nullable presentation bodies after
// SharedComponentData. Most contain inline scalars and fixed-size text.
// Only the listed pointer fields advance the serialized tail again.
var markerPresentationBodies = [...]struct {
	offset     int
	size       int
	references []int
}{
	{0x5c, 84, []int{0x28}},    // Point light
	{0x60, 96, []int{0x34}},    // Spot light
	{0x68, 84, nil},            // Parallel light
	{0x70, 1304, nil},          // Graphics
	{0x7c, 4, []int{0}},        // Animated data
	{0x78, 16, []int{0, 0x0c}}, // Animator
	{0x80, 268, nil},           // Decal
	{0x84, 432, nil},           // Water
	{0x88, 292, nil},           // Grass
	{0x8c, 84, nil},            // Map camera
	{0x94, 132, nil},           // Spline camera
	{0x98, 128, nil},           // Spline camera node
}

func skipMarkerPresentation(cursor *assetCursor, base int) error {
	// These reflected fields are null throughout the shipped 103 marker sets.
	// Reject an unknown body instead of losing the next marker's boundary.
	for _, offset := range [...]int{0x64, 0x74, 0x90, 0x58} {
		if binary.LittleEndian.Uint32(cursor.payload[base+offset:]) != 0 {
			return fmt.Errorf("markerPresentation[%#x]: unsupported", offset)
		}
	}
	for _, body := range markerPresentationBodies {
		start, err := cursor.optionalBody(base+body.offset, body.size)
		if err != nil {
			return fmt.Errorf("markerPresentation[%#x]: %w", body.offset, err)
		}
		if start < 0 {
			continue
		}
		for _, offset := range body.references {
			err := cursor.references(start + offset)
			if err != nil {
				return fmt.Errorf("markerPresentationReference[%#x:%#x]: %w", body.offset, offset, err)
			}
		}
	}
	return nil
}
