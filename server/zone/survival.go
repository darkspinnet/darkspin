package zone

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/zone/npc"
)

const (
	SurvivalIntro      = 10 * time.Second
	SurvivalDuration   = 10 * time.Minute
	SurvivalWaveCount  = int(SurvivalDuration / time.Minute)
	survivalPullWindow = 55 * time.Second
)

type Survival struct {
	startedAt         time.Time
	Modifier          uint32
	IsMiniBossSpawned bool
	Wave              int
	AlertWave         int
	IsWaiting         bool
	LeaderID          uint32
	IsRefreshStarted  bool
	PendingObeliskIDs []uint32
}

// NextWave keeps the charge deadlines fixed even if players clear a wave early.
func (e Survival) NextWave(elapsed time.Duration) (isSpawnDue, isChargeDue bool) {
	if e.Wave >= SurvivalWaveCount {
		return false, false
	}
	chargeAt := SurvivalIntro + time.Duration(e.Wave)*time.Minute
	return !e.IsWaiting && elapsed >= chargeAt-survivalPullWindow, elapsed >= chargeAt
}

// SurvivalCenter selects the walkable defense site on each build-103 map.
func SurvivalCenter(level string) game.Vec3 {
	switch strings.ToLower(level) {
	case "nocturna_1":
		return game.Vec3{X: -231.87, Y: 425.14, Z: 45.54}
	case "test_survivor_arena":
		return game.Vec3{X: 950.28, Y: 673.35, Z: 0.58}
	}
	return game.Vec3{X: -454.29, Y: 263.28, Z: 60.57}
}

// SurvivalRoster supplies both deployment portraits and the live wave rotation.
func SurvivalRoster(director game.CampaignDirector, difficulty uint32) ([]game.CampaignDirectorEntry, error) {
	entries := make([]game.CampaignDirectorEntry, 0, 6)
	for _, kind := range []string{"minion", "special"} {
		candidates, err := director.EligibleEntries(kind, difficulty)
		if err != nil {
			if kind == "special" && len(entries) != 0 {
				break
			}
			return nil, fmt.Errorf("survivalPool[%s]: %w", kind, err)
		}
		for _, entry := range candidates {
			if entry.NounName != "" && entry.NPCProfile.IsKnown && entry.NPCProfile.IsTargetable && entry.NPCProfile.HitPoint > 0 {
				entries = append(entries, entry)
			}
		}
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("no survival enemies for %s", director.Level)
	}
	return entries, nil
}

// StartSurvival synchronizes all members to the first committed dungeon setup.
func (e *Zone) StartSurvival(now time.Time, round uint32) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.survival.startedAt.IsZero() {
		e.survival.startedAt = now
		e.survival.Modifier = SurvivalModifier(e.info.RunSeed, round)
	}
}

// SurvivalModifier uses its own stream so roster and loot draws remain independent.
func SurvivalModifier(seed uint64, round uint32) uint32 {
	if round <= 1 {
		return 0
	}
	random := sim.NewSimulatorRandom(uint32(seed) ^ uint32(seed>>32) ^ round*0x85ebca6b)
	return 1 + uint32(uint64(random.Uint32())*3>>32)
}

func SurvivalBonusPercent(round uint32) uint32 {
	if round < 2 {
		return 0
	}
	return min(round-1, 10) * 10
}

// SurvivalProgress returns the shared elapsed time and committed wave.
func (e *Zone) SurvivalProgress(now time.Time) (time.Duration, Survival) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return max(0, now.Sub(e.survival.startedAt)), e.survival
}

// CommitSurvival records a published wave or the shared completion identity.
func (e *Zone) CommitSurvival(progress Survival) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.survival = progress
}

// SurvivalTarget directs the horde toward the living defender nearest the center.
func (e *Zone) SurvivalTarget() uint32 {
	e.mu.RLock()
	defer e.mu.RUnlock()
	center := SurvivalCenter(e.info.Level)
	best := float32(math.MaxFloat32)
	var id uint32
	for _, target := range e.playerHeroTargets(false) {
		x, y := target.Position.X-center.X, target.Position.Y-center.Y
		if target.IsAlive && x*x+y*y < best {
			best = x*x + y*y
			id = target.ObjectID
		}
	}
	return id
}

// SurvivalWave rotates the incoming directions on the walkable ring.
func (e *Zone) SurvivalWave(wave int, participantCount uint16, modifier uint32) ([]npc.SpawnPlan, error) {
	entries, err := SurvivalRoster(e.DirectorDefinition(), e.info.Difficulty)
	if err != nil {
		return nil, fmt.Errorf("waveRoster: %w", err)
	}
	count := min(16, 7+int(participantCount)*2+(wave-1)/2)
	if modifier == 1 {
		count += 2
	}
	radius := float32(30)
	if strings.EqualFold(e.info.Level, "test_survivor_arena") {
		radius = 22
	}
	isMiniBoss := wave == 0
	if isMiniBoss || wave > SurvivalWaveCount {
		count = 1
	}
	plans := make([]npc.SpawnPlan, count)
	for i := range plans {
		entry := entries[(i+max(0, wave-1)*7)%len(entries)]
		if isMiniBoss {
			for _, candidate := range entries {
				if candidate.NPCProfile.ChallengeValue > entry.NPCProfile.ChallengeValue {
					entry = candidate
				}
			}
		}
		direction := (i/2 + (i%2)*8 + wave + int(e.info.RunSeed%16)) % 16
		angle := float64(direction) * math.Pi / 8
		if i >= 16 || isMiniBoss {
			angle += math.Pi / 16
		}
		y, x := math.Sincos(angle)
		position := SurvivalCenter(e.info.Level)
		position.X += radius * float32(x)
		position.Y += radius * float32(y)
		// Ambush entrances can hide idle enemies until aggro, preventing early pulls.
		plans[i] = npc.SpawnPlan{
			NounName: entry.NounName, NPCProfile: entry.NPCProfile, Position: position,
			IsEncounterAuxiliary: true, IsSurvivalWaiting: true,
			IsStartupInitialized: true, IsIntroductionComplete: true,
		}
		if isMiniBoss {
			plans[i].IsElite = true
			plans[i].IsSurvivalWaiting = false
			plans[i].NPCProfile = npc.ApplyEliteProfile(entry.NPCProfile)
			plans[i].NPCProfile.HitPoint *= 3
			plans[i].PlacementScale = 1.4
		} else if wave <= SurvivalWaveCount {
			if wave%3 == 0 && i%4 == 0 || modifier == 3 && i == 1 {
				plans[i].IsElite = true
				plans[i].NPCProfile = npc.ApplyEliteProfile(entry.NPCProfile)
			}
			if modifier == 2 {
				plans[i].NPCProfile.HitPoint *= 1.25
			}
		} else {
			director := e.DirectorDefinition()
			for _, pool := range director.Pools {
				if pool.ConfigKind != "captain" && pool.ConfigKind != "special" {
					continue
				}
				for _, candidate := range pool.Entries {
					if candidate.NPCProfile.IsTargetable && candidate.NounName != "" {
						entry = candidate
						break
					}
				}
			}
			identity, isKnown := npc.BossIdentityFromContent(director.NPCIdentitiesByNoun[strings.ToLower(entry.NounName)])
			plans[i] = npc.SpawnPlan{NounName: entry.NounName, Position: position, NPCProfile: npc.ApplyCaptainProfile(entry.NPCProfile, identity),
				IsBoss: true, IsCaptain: isKnown, BossIdentity: identity, MarkerSetName: "SurvivalBoss", Kind: sim.DirectorLocusBoss, LocusID: 1}
		}
	}
	plans, err = e.AssignSpawnPlanIDs(plans)
	if err != nil {
		return nil, fmt.Errorf("waveIDs: %w", err)
	}
	return plans, nil
}
