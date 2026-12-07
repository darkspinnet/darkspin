package game

import "math/rand/v2"

// Build 103 Arena rotation, in the order authored by asset 4ce665b0.
var arenaRotationLevelNames = [...]string{
	"infinity_1_PVP",
	"zelems_2_PVP",
	"nocturna_2_PVP",
	"scaldron_1_PVP",
	"cryos_2_PVP",
}

// RandomArenaLevel returns a level from the build-103 Arena rotation.
func RandomArenaLevel() string {
	return arenaRotationLevelNames[rand.IntN(len(arenaRotationLevelNames))]
}

// ArenaLevelNames returns the levels available to load, including explicit Verdanth sessions.
func ArenaLevelNames() []string {
	levelNames := make([]string, 0, len(arenaRotationLevelNames)+1)
	levelNames = append(levelNames, arenaRotationLevelNames[:]...)
	return append(levelNames, "verdanth_3_PVP")
}
