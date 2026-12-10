package chat

import "time"

// BugFight retains numeric encounter evidence independently of rolling traces.
// HP samples are observations, not a complete damage/healing replay.
type BugFight struct {
	Mission                    BugMission       `json:"mission"`
	RunSeed                    uint64           `json:"run_seed"`
	GameID                     uint32           `json:"game_id"`
	EncounterID                uint64           `json:"encounter_id"`
	ObjectID                   uint32           `json:"object_id"`
	NounName                   string           `json:"noun_name"`
	MarkerSetName              string           `json:"marker_set_name,omitempty"`
	Position                   [3]float32       `json:"position"`
	DisplayName                string           `json:"display_name,omitempty"`
	IsBoss                     bool             `json:"is_boss"`
	IsCaptain                  bool             `json:"is_captain"`
	IsReplayRandomized         bool             `json:"is_replay_randomized"`
	IsNoReplay                 bool             `json:"is_noreplay"`
	IsGodModeEnabled           bool             `json:"is_god_mode_enabled"`
	PartyCount                 uint16           `json:"party_count"`
	HeroName                   string           `json:"hero_name,omitempty"`
	HeroLevel                  uint32           `json:"hero_level"`
	NPCRank                    int32            `json:"npc_rank"`
	NPCType                    uint32           `json:"npc_type"`
	PreModifierMaximumHitPoint float32          `json:"pre_modifier_maximum_hit_point"`
	FirstMaximumHitPoint       float32          `json:"first_maximum_hit_point"`
	FirstHitPoint              float32          `json:"first_hit_point"`
	MaximumHitPoint            float32          `json:"maximum_hit_point"`
	HitPoint                   float32          `json:"hit_point"`
	AffixNames                 []string         `json:"affix_names,omitempty"`
	FirstObservedAt            time.Time        `json:"first_observed_at"`
	LastObservedAt             time.Time        `json:"last_observed_at"`
	FirstDamageAt              time.Time        `json:"first_damage_at,omitempty"`
	LastDamageAt               time.Time        `json:"last_damage_at,omitempty"`
	DefeatedAt                 time.Time        `json:"defeated_at,omitempty"`
	DefeatingHit               *BugFightHit     `json:"defeating_hit,omitempty"`
	TotalDamage                float64          `json:"total_damage"`
	AbsorbedDamage             float64          `json:"absorbed_damage"`
	HitCount                   uint64           `json:"hit_count"`
	ImmuneHitCount             uint64           `json:"immune_hit_count"`
	Samples                    []BugFightSample `json:"samples"`
}

type BugFightHit struct {
	PreviousHitPoint float32 `json:"previous_hit_point"`
	Damage           float32 `json:"damage"`
	AbsorbedDamage   float32 `json:"absorbed_damage"`
}

type BugFightSample struct {
	ObservedAt      time.Time `json:"observed_at"`
	HitPoint        float32   `json:"hit_point"`
	MaximumHitPoint float32   `json:"maximum_hit_point"`
	IsDefeated      bool      `json:"is_defeated"`
}
