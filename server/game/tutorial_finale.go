package game

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/darkspinnet/darkspin/server/util"
)

type TutorialFinale struct {
	Position       Vec3
	WaveCount      int
	Dwell          time.Duration
	SpawnPoints    []Vec3
	ProfilesByNoun map[string]CampaignNPCProfile
	trigger        CampaignDirectorTrigger
}

func (e CampaignDirector) TutorialFinale() (TutorialFinale, error) {
	if !IsTutorialLevel(e.Level) {
		return TutorialFinale{}, errors.New("tutorial finale level unavailable")
	}
	const markerID = 1730050752
	const eventName = "horde triggered02"
	finale := TutorialFinale{ProfilesByNoun: make(map[string]CampaignNPCProfile)}
	for _, set := range e.MarkerSets {
		for _, marker := range set.Markers {
			if strings.EqualFold(marker.NounName, "SpawnPoint_DirectorHorde.Noun") &&
				marker.EventListener.Handles(eventName, "HordeSpawner_Register") {
				finale.SpawnPoints = append(finale.SpawnPoints, marker.Position)
			}
			if marker.MarkerID == markerID && marker.SpawnTrigger != nil {
				finale.trigger = CampaignDirectorTrigger{Position: marker.Position,
					Rotation: marker.Rotation, SpawnTrigger: marker.SpawnTrigger}
			}
		}
		for _, trigger := range set.Triggers {
			if trigger.MarkerID != markerID || trigger.SpawnTrigger == nil {
				continue
			}
			finale.trigger = trigger
		}
	}
	spawn := finale.trigger.SpawnTrigger
	if spawn == nil || spawn.TriggerVolume == nil {
		return TutorialFinale{}, errors.New("tutorial finale trigger unavailable")
	}
	if len(finale.SpawnPoints) != 2 {
		return TutorialFinale{}, fmt.Errorf("tutorial finale requires two spawn points, found %d", len(finale.SpawnPoints))
	}
	volume := spawn.TriggerVolume
	if volume.OnEnterHash != util.HashID("DirectorTrigger_SpawnBoss") ||
		volume.OnEnterEvent == nil || !strings.EqualFold(*volume.OnEnterEvent, eventName) ||
		volume.Shape != uint32(TriggerSphere) || volume.SphereRadius <= 0 || volume.TimeToActivate <= 0 ||
		volume.TriggerActivationType != uint32(TriggerAnyObject) || !volume.IsTriggerOnceOnly ||
		volume.IsPersistentTimer || volume.IsTriggerIfNotBeaten || volume.IsUsingObjectDimensions ||
		volume.IsKinematic || spawn.ChallengeOverride != 0 || spawn.WaveOverride <= 0 {
		return TutorialFinale{}, errors.New("tutorial finale trigger unsupported")
	}
	finale.Position = finale.trigger.Position
	finale.WaveCount = int(spawn.WaveOverride)
	finale.Dwell = time.Duration(float64(volume.TimeToActivate) * float64(time.Second))
	difficulty := max(e.Difficulty, 1)
	// The ordinary director samples the first-time roster. The authored
	// tutorial finale needs its full roster to populate all four waves.
	for _, pool := range e.LocalPools {
		if !strings.EqualFold(pool.ConfigurationName, "firstTimeConfig") ||
			(pool.ConfigKind != "minion" && pool.ConfigKind != "special") {
			continue
		}
		for _, entry := range pool.Entries {
			if entry.IsHordeLegal && difficulty >= entry.MinimumDifficulty && difficulty <= entry.MaximumDifficulty {
				finale.ProfilesByNoun[strings.ToLower(entry.NounName)] = entry.NPCProfile
			}
		}
	}
	return finale, nil
}

func (e TutorialFinale) Contains(position Vec3, footprint *NavigationFootprint) bool {
	return e.trigger.SpawnTrigger != nil && campaignBodyCrossed(e.trigger.SpawnTrigger.TriggerVolume,
		e.trigger.Position, e.trigger.Rotation, position, position, footprint)
}
