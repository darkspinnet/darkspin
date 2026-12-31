package game

import (
	"context"
	"fmt"
	"strings"

	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
)

// SurvivalObelisks reuses an installed health component without bringing the
// source level's objective listeners or navigation obstacles into the arena.
func (e *CampaignSetup) SurvivalObelisks(ctx context.Context, registry *CampaignScriptRegistry, positions []Vec3) ([]CampaignScriptObject, error) {
	template, err := registry.director.healthObeliskTemplate()
	if err != nil {
		return nil, fmt.Errorf("obeliskObjects: %w", err)
	}
	if template.Interactable == nil {
		// Survivor Arena has no health obelisk in its own catalog.
		source, loadErr := e.directorSource.LoadCampaignDirector(ctx, "cryos_1", registry.director.Difficulty)
		if loadErr != nil {
			return nil, fmt.Errorf("obeliskSource: %w", loadErr)
		}
		template, err = source.healthObeliskTemplate()
		if err != nil {
			return nil, fmt.Errorf("obeliskFallback: %w", err)
		}
	}
	if template.Interactable == nil {
		return nil, fmt.Errorf("survival health obelisk unavailable on %s", registry.director.Level)
	}
	placements := make([]CampaignScriptObject, len(positions))
	for index, position := range positions {
		name := fmt.Sprintf("DarkSpinSurvivalHealth%d", index)
		component := CampaignInteractableDefinition{AbilityHash: template.Interactable.AbilityHash, AbilityName: template.Interactable.AbilityName,
			Challenge: template.InteractableChallenge, UseLimit: 1}
		placements[index] = CampaignScriptObject{
			MarkerID: util.HashID(name), MarkerName: name, Position: position, Scale: template.Scale, NounName: template.NounName,
			IsVisible: true, IsCollisionEnabled: true, Interactable: &component, InteractableUseLimit: 1,
			InteractableChallenge: component.Challenge, InteractableAbility: template.InteractableAbility,
		}
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	for _, obj := range placements {
		if _, isPresent := registry.interactablesByMarkerID[obj.MarkerID]; isPresent || len(registry.director.ScriptBindings(obj.MarkerID, obj.InteractableAbility)) != 0 {
			return nil, fmt.Errorf("survival obelisk marker conflict %d", obj.MarkerID)
		}
	}
	for _, obj := range placements {
		registry.interactablesByMarkerID[obj.MarkerID] = obj
	}
	return placements, nil
}

func (e CampaignDirector) healthObeliskTemplate() (CampaignScriptObject, error) {
	objects, err := e.campaignInteractableObjects()
	if err != nil {
		return CampaignScriptObject{}, fmt.Errorf("healthObjects: %w", err)
	}
	for _, obj := range objects {
		if obj.InteractableAbility == "InteractHealthObelisk" && obj.Interactable != nil &&
			obj.InteractableChallenge > 0 && obj.InteractableUseLimit == 1 {
			return obj, nil
		}
	}
	return CampaignScriptObject{}, nil
}

// RechargeHealthObelisk waits until the prior interaction has removed the
// old object so its delayed retirement cannot delete the replacement.
func (e *CampaignScriptRegistry) RechargeHealthObelisk(objectID uint32) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.retiredObeliskObjectIDs[objectID] || e.registrationsByObjectID[objectID].CallbackName != "InteractHealthObelisk" {
		return false
	}
	delete(e.retiredObeliskObjectIDs, objectID)
	delete(e.useCountsByObjectID, objectID)
	return true
}

// SurvivalLevel keeps the same three-map rotation for party members and rejoins.
func SurvivalLevel(seed uint64, round uint32) string {
	levels := [...]string{"cryos_1", "nocturna_1", "test_survivor_arena"}
	return levels[(seed%3+uint64(round)-1)%3]
}

func survivalDirector(director CampaignDirector, round uint32) (CampaignDirector, error) {
	secondary, err := campaignScienceConfig(director.SecondaryType)
	if err != nil {
		return CampaignDirector{}, fmt.Errorf("survivalScience: %w", err)
	}
	sources := append([]CampaignDirectorPool(nil), director.Pools...)
	for _, pool := range director.ExternalPools {
		if strings.EqualFold(pool.ConfigurationName, director.PlanetConfigName) || strings.EqualFold(pool.ConfigurationName, secondary) {
			sources = append(sources, pool)
		}
	}
	random := sim.NewSimulatorRandom(uint32(director.RunSeed) ^ uint32(director.RunSeed>>32) ^ round*0x9e3779b9)
	director.Pools = nil
	for _, kind := range []string{"minion", "special", "captain"} {
		entries := eligiblePolicyEntries(sources, kind, director.Difficulty, false)
		if len(entries) > 1 {
			err = shuffleCampaignRoster(entries, random)
			if err != nil {
				return CampaignDirector{}, fmt.Errorf("survivalShuffle: %w", err)
			}
		}
		director.Pools = append(director.Pools, CampaignDirectorPool{ConfigurationName: "levelConfig", ConfigKind: kind, Entries: entries})
	}
	return director, nil
}
