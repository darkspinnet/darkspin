package contentsqlite

import (
	"context"
	"fmt"

	contentstore "github.com/darkspinnet/darkspin/content/sqlite"
	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
	zonecontent "github.com/darkspinnet/darkspin/server/zone/content"
)

func loadArenaLevels(
	ctx context.Context, store *contentstore.Store,
) (map[string]zonecontent.ArenaLevel, error) {
	markers, err := store.ArenaSpawnMarkers(ctx)
	if err != nil {
		return nil, fmt.Errorf("spawnLoad: %w", err)
	}
	levels := make(map[string]zonecontent.ArenaLevel)
	for _, levelName := range game.ArenaLevelNames() {
		levels[levelName] = zonecontent.ArenaLevel{}
	}
	for _, marker := range markers {
		level, isFound := levels[marker.LevelName]
		if !isFound {
			continue
		}
		group := arenaSpawnGroup(marker.NounName)
		if group == 0 {
			continue
		}
		spawn := zonecontent.ArenaSpawn{
			Position: sim.Position{
				X: marker.PositionX, Y: marker.PositionY, Z: marker.PositionZ,
			},
			RotationDegrees: marker.RotationDegrees,
		}
		level.SpawnGroups[group-1] = append(level.SpawnGroups[group-1], spawn)
		levels[marker.LevelName] = level
	}
	for _, levelName := range game.ArenaLevelNames() {
		level := levels[levelName]
		for groupIndex, spawns := range level.SpawnGroups {
			if len(spawns) == 0 {
				return nil, fmt.Errorf(
					"spawnGroup[%s/%d]: empty", levelName, groupIndex+1,
				)
			}
		}
	}
	vents, err := store.ArenaFireVentMarkers(ctx)
	if err != nil {
		return nil, fmt.Errorf("ventLoad: %w", err)
	}
	level := levels["infinity_1_PVP"]
	for _, marker := range vents {
		level.FireVents = append(level.FireVents, arenaHazardMarker(marker))
	}
	levels["infinity_1_PVP"] = level
	geysers, err := store.ArenaCryosGeyserMarkers(ctx)
	if err != nil {
		return nil, fmt.Errorf("geyserLoad: %w", err)
	}
	level = levels["cryos_2_PVP"]
	var previousOrdinal uint32
	for _, marker := range geysers {
		if len(level.GeyserSets) == 0 || marker.SetOrdinal != previousOrdinal {
			level.GeyserSets = append(level.GeyserSets, zonecontent.ArenaGeyserSet{Weight: marker.SetWeight})
		}
		set := &level.GeyserSets[len(level.GeyserSets)-1]
		set.Markers = append(set.Markers, arenaHazardMarker(marker))
		previousOrdinal = marker.SetOrdinal
	}
	levels["cryos_2_PVP"] = level
	trees, err := store.ArenaVerdanthTreeMarkers(ctx)
	if err != nil {
		return nil, fmt.Errorf("verdanthTreeLoad: %w", err)
	}
	level = levels["verdanth_3_PVP"]
	for _, marker := range trees {
		level.Scenery = append(level.Scenery, arenaHazardMarker(marker))
	}
	levels["verdanth_3_PVP"] = level
	return levels, nil
}

func arenaHazardMarker(marker contentstore.ArenaHazardMarker) game.CampaignDirectorMarker {
	return game.CampaignDirectorMarker{
		MarkerID: marker.MarkerID, NounName: marker.NounName,
		Position: game.Vec3{X: marker.Position[0], Y: marker.Position[1], Z: marker.Position[2]},
		Rotation: game.Vec3{X: marker.Rotation[0], Y: marker.Rotation[1], Z: marker.Rotation[2]},
		Scale:    marker.Scale, IsVisible: marker.IsVisible, IsCollisionEnabled: marker.IsCollisionEnabled,
	}
}

func arenaSpawnGroup(nounName string) int {
	switch nounName {
	case "SpawnPoint_Team1.Noun":
		return 1
	case "SpawnPoint_Team2.Noun":
		return 2
	case "SpawnPoint_Team3.Noun":
		return 3
	case "SpawnPoint_Team4.Noun":
		return 4
	default:
		return 0
	}
}
