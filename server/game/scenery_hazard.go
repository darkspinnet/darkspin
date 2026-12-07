package game

import (
	"strings"

	"github.com/darkspinnet/darkspin/server/util"
)

// SceneryHazardAbility resolves supported Citadel behavior from the noun's
// authored AI, including classless vents. Plasma pools have a separate owner.
func (e CampaignDirector) SceneryHazardAbility(nounName string) string {
	if strings.EqualFold(nounName, "dest_citadel_plasma_pool.noun") {
		return "CitadelPlasmaBurn"
	}
	nounStem := strings.TrimSuffix(strings.ToLower(nounName), ".noun")
	graph := e.NounAIGraphsByInstance[util.HashID(nounStem)]
	if graph != nil && graph.IsResolved && graph.PassiveAbility != nil && *graph.PassiveAbility == "VentFlameCone" {
		return "VentFlameCone"
	}
	return ""
}

// IsFireVentFixtureNoun restricts the live fixture poll before snapshots are
// copied. The director checks the passive when the fixture is used.
func IsFireVentFixtureNoun(nounName string) bool {
	switch strings.ToLower(strings.TrimSpace(nounName)) {
	case "dest_citadel_factoryvent.noun", "dest_prefab_citadel_factoryvent.noun",
		"dest_citadel_factoryvent_boss.noun":
		return true
	default:
		return false
	}
}
