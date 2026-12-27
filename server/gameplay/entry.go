package gameplay

import (
	"math"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
)

func campaignEntryMarkerIndex(director game.CampaignDirector, playerSlot uint16) int {
	index := int(playerSlot)
	if index < len(director.EntryPositions) && isFiniteCampaignPopulationPosition(director.EntryPositions[index]) {
		return index
	}
	for index, position := range director.EntryPositions {
		if isFiniteCampaignPopulationPosition(position) {
			return index
		}
	}
	return -1
}

func campaignEntryOrientation(director game.CampaignDirector, playerSlot uint16) raknet.Quaternion {
	index := campaignEntryMarkerIndex(director, playerSlot)
	if index < 0 || index >= len(director.EntryRotations) {
		return raknet.Quaternion{W: 1}
	}
	rotation := director.EntryRotations[index]
	sx, cx := math.Sincos(float64(rotation.X) * math.Pi / 360)
	sy, cy := math.Sincos(float64(rotation.Y) * math.Pi / 360)
	sz, cz := math.Sincos(float64(rotation.Z) * math.Pi / 360)
	return raknet.Quaternion(normalizedHeroOrientation(raknet.Quaternion{
		X: float32(cz*cy*sx - sz*sy*cx),
		Y: float32(cz*sy*cx + sz*cy*sx),
		Z: float32(sz*cy*cx - cz*sy*sx),
		W: float32(cz*cy*cx + sz*sy*sx),
	}))
}

// Preserve the authored entrance height and apply the same small party
// formation whenever a map does not provide a separate marker for a slot.
func campaignEntryOffset(position raknet.Vector3, playerSlot uint16) raknet.Vector3 {
	switch playerSlot {
	case 1:
		position.X += 3
	case 2:
		position.Y += 3
	case 3:
		position.X -= 3
	}
	return position
}
