package npc

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
	"github.com/darkspinnet/darkspin/server/sim"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
)

type BossIdentity struct {
	DisplayName   string
	AffixNames    [game.MaxCampaignNPCAffixCount]string
	ModifierNames [game.MaxCampaignNPCAffixCount + 1]string
	ModifierIDs   [game.MaxCampaignNPCAffixCount + 1]uint32
	AuraRadius    float32
	IsKnown       bool
}

// SpawnIntroduction identifies when and how an ordinary campaign actor first
// becomes visible. Zero preserves the proximity-driven population fallback.
type SpawnIntroduction uint8

const (
	SpawnIntroductionProximity SpawnIntroduction = iota
	SpawnIntroductionFloorWarp
	SpawnIntroductionDormant
	SpawnIntroductionAmbush
)

type SpawnPlan struct {
	IsSurvivalWaiting      bool
	NPCPassiveRank         int32
	AttributeMirror        AttributeMirror
	InvincitronRage        InvincitronRage
	PetHealthIncrease      float32
	scenarioControl        scenarioControlPlan
	ObjectID               uint32
	OwnerObjectID          uint32
	InitialTargetObjectID  uint32
	NounName               string
	AuthoredNounName       string
	Position               game.Vec3
	Rotation               game.Vec3
	PlacementScale         float32 // Authored marker multiplier; zero means one.
	IsPlacementKnown       bool
	IsPlacementVisible     bool
	IsPlacementCollidable  bool
	ScalePreviewMultiplier float32
	Experience             uint32
	LocusID                uint32
	DeathEventHash         uint32
	Kind                   sim.DirectorLocusKind
	IsCaptain              bool
	IsElite                bool
	IsBoss                 bool
	IsArena                bool
	IsFixture              bool
	// Current presentation state, retained across rejoin until the entrance reveals it.
	IsIntroductionHidden       bool
	IsIntroductionComplete     bool
	IsFirstAlert               bool
	IsSubsequentAggroPending   bool
	IsStartupInitialized       bool
	IsRoarInitialized          bool
	IsRoarSelected             bool
	IsAbsorptionShieldDepleted bool // Snapshot presentation; fresh spawns start charged.
	IsSecondaryStart           bool
	IsLootSuppressed           bool // Native object +153, independent of XP eligibility.
	IsExperienceSuppressed     bool // Native object +154.
	// Server encounter policy: excluded from progress and retired with its owner.
	IsEncounterAuxiliary        bool
	IsOwnedDeathPersistent      bool
	MovementSpeedBuff           float32
	SupportIdleMovementBuff     float32
	SwiftAuraSourceObjectID     uint32
	AffixAuras                  []AffixAura
	AffixDifficulty             uint32
	AffixAttackSpeedBonus       float32
	AffixCooldownReductionBonus float32
	AffixMovementSpeedBuff      float32
	PackflyHelperCount          uint32
	PackflyPassiveRank          int32
	MarkerSetName               string
	Introduction                SpawnIntroduction
	NPCProfile                  game.CampaignNPCProfile
	// Optional supplied current HP from CreateCreature; zero starts at maximum.
	InitialHitPoint float32
	BossIdentity    BossIdentity
	ActionProfile   ActionProfile
	IsActionKnown   bool
}

func (e SpawnPlan) Clone() SpawnPlan {
	e.AffixAuras = slices.Clone(e.AffixAuras)
	if e.NPCProfile.ActorFootprint != nil {
		footprint := *e.NPCProfile.ActorFootprint
		e.NPCProfile.ActorFootprint = &footprint
	}
	e.ActionProfile = e.ActionProfile.Clone()
	e.NPCProfile.DropTypes = slices.Clone(e.NPCProfile.DropTypes)
	e.NPCProfile.AIGraph = e.NPCProfile.AIGraph.Clone()
	return e
}

func (e SpawnPlan) IsEqual(other SpawnPlan) bool {
	if e.IsSurvivalWaiting != other.IsSurvivalWaiting {
		return false
	}
	return e.NPCPassiveRank == other.NPCPassiveRank && e.AttributeMirror == other.AttributeMirror && e.InvincitronRage == other.InvincitronRage && e.PetHealthIncrease == other.PetHealthIncrease && e.scenarioControl == other.scenarioControl && e.ObjectID == other.ObjectID &&
		e.OwnerObjectID == other.OwnerObjectID &&
		e.InitialTargetObjectID == other.InitialTargetObjectID &&
		e.NounName == other.NounName &&
		e.AuthoredNounName == other.AuthoredNounName &&
		e.Position == other.Position &&
		e.Rotation == other.Rotation &&
		e.PlacementScale == other.PlacementScale &&
		e.IsPlacementKnown == other.IsPlacementKnown &&
		e.IsPlacementVisible == other.IsPlacementVisible &&
		e.IsPlacementCollidable == other.IsPlacementCollidable &&
		e.ScalePreviewMultiplier == other.ScalePreviewMultiplier &&
		e.Experience == other.Experience &&
		e.LocusID == other.LocusID &&
		e.DeathEventHash == other.DeathEventHash &&
		e.Kind == other.Kind &&
		e.IsCaptain == other.IsCaptain &&
		e.IsElite == other.IsElite &&
		e.IsBoss == other.IsBoss &&
		e.IsArena == other.IsArena &&
		e.IsSubsequentAggroPending == other.IsSubsequentAggroPending &&
		e.IsFixture == other.IsFixture &&
		e.IsAbsorptionShieldDepleted == other.IsAbsorptionShieldDepleted &&
		e.IsLootSuppressed == other.IsLootSuppressed &&
		e.IsExperienceSuppressed == other.IsExperienceSuppressed &&
		e.IsEncounterAuxiliary == other.IsEncounterAuxiliary &&
		e.IsOwnedDeathPersistent == other.IsOwnedDeathPersistent &&
		e.MovementSpeedBuff == other.MovementSpeedBuff &&
		e.SupportIdleMovementBuff == other.SupportIdleMovementBuff &&
		e.SwiftAuraSourceObjectID == other.SwiftAuraSourceObjectID &&
		slices.Equal(e.AffixAuras, other.AffixAuras) &&
		e.AffixDifficulty == other.AffixDifficulty &&
		e.AffixAttackSpeedBonus == other.AffixAttackSpeedBonus &&
		e.AffixCooldownReductionBonus == other.AffixCooldownReductionBonus &&
		e.AffixMovementSpeedBuff == other.AffixMovementSpeedBuff &&
		e.PackflyHelperCount == other.PackflyHelperCount &&
		e.PackflyPassiveRank == other.PackflyPassiveRank &&
		e.MarkerSetName == other.MarkerSetName &&
		e.InitialHitPoint == other.InitialHitPoint &&
		e.Introduction == other.Introduction &&
		reflect.DeepEqual(e.NPCProfile, other.NPCProfile) &&
		e.BossIdentity == other.BossIdentity &&
		e.ActionProfile.IsEqual(other.ActionProfile) &&
		e.IsActionKnown == other.IsActionKnown
}

type ActionOwner struct {
	UserID         uint64
	PeerGeneration uint64
}

// Faction identifies which side an NPC or target belongs to. The two current
// factions deliberately leave room for player-aligned companions and future
// non-player allies without treating every NPC as an enemy.
type Faction uint8

const (
	FactionUnknown Faction = iota
	FactionPlayerAligned
	FactionNonPlayerAligned
)

type Target struct {
	ObjectID        uint32
	Position        game.Vec3
	FootprintRadius float32
	Faction         Faction
	Owner           ActionOwner
	IsAlive         bool
	IsStealthed     bool
}

type Snapshot struct {
	poisonImmunity                  float32
	IsBirthPending                  bool
	birthOwner                      ActionOwner
	Mutation                        MutationState
	orcusConsumeBands               uint8
	IsOrcusFollowing                bool
	repairStackCount                uint32
	IsNashiraPassiveActive          bool
	NashiraFiendOwnerObjectID       uint32
	NashiraFiendCasterObjectID      uint32
	GraphState                      GraphState
	Navigation                      navigation.ActorNavigation
	PerceptionOffset                game.Vec3
	OrbitDirection                  game.Vec3
	IsPerceptionOffsetCached        bool
	threats                         []Threat
	IsInitialAggroSet               bool
	InitialAggroAnimationFlag       uint32
	recentDamages                   []recentDamage
	combatIdle                      combatIdleState
	targetTooFar                    targetTooFarState
	Plan                            SpawnPlan
	Origin                          game.Vec3
	Facing                          game.Vec3
	Faction                         Faction
	HitPoint                        float32
	ManaPoint                       float32
	TargetObjectID                  uint32
	TargetFaction                   Faction
	TargetOwner                     ActionOwner
	ActionOwner                     ActionOwner
	ActionGeneration                uint64
	PositionRevision                uint64
	forcedTravel                    *game.ForcedTravel
	IsDefeated                      bool
	IsActionStarted                 bool
	IsFirstActionStarted            bool
	AdditionalKit                   AdditionalKitState
	IsPublished                     bool
	IsShieldTriggered               bool
	IsShieldActive                  bool
	IsSpawnStealthActive            bool
	IsTurtleTriggered               bool
	IsTurtleActive                  bool
	ReviveCount                     uint8
	IsSelfResurrectionTriggered     bool
	stalkerResurrection             stalkerResurrectionCycle
	invincitronShieldEnd            time.Time
	publishedPassiveEnd             time.Time
	IsAffixResurrectionTriggered    bool
	IsAffixResurrectionPending      bool
	IsCorruptorStageTwo             bool
	IsNavigationCollisionEnabled    bool
	IsInvisibleToSecurityTeleporter bool
	status                          status
	corruptorCombat                 corruptorCombat
	merakBoltReadyAt                time.Time
	merakDamage                     float32
	nashiraTossReadyAt              time.Time
	nashiraSwipeReadyAt             time.Time
	nashiraPanicReadyAt             time.Time
	nocturnaHomerReadyAt            time.Time
	scaldronBlinkMeleeReadyAt       time.Time
	scaldronBlinkTeleportReadyAt    time.Time
	merakMeleeReadyAt               time.Time
	nomadDragReadiness              NomadDragReadiness
	ArcturusSawReadyAt              time.Time
	BarracudaShotReadyAt            time.Time
	BarracudaBlinkReadyAt           time.Time
	NomadLeapReadyAt                time.Time
	ElectronBursterReadyAt          time.Time
	SpacetimeBlinkReadyAt           time.Time
	IsBlastopodDeployed             bool
	BlastopodBoltReadyAt            time.Time
	cinematic                       cinematicHold
	actionRetryAt                   time.Time
	nashiraSplit                    nashiraSplitState
	isNashiraSplitReady             bool
	zapCharge                       *zapChargeState
	voltroidCharge                  voltroidChargeCounter
	introduction                    introductionTimeline
}

type DamageResult struct {
	IsKnockback                bool
	HitDirection               game.Vec3
	IsPeriodic                 bool
	IsAreaAttack               bool
	Thorns                     *ThornsDamage
	AffixResurrectionFraction  float32
	ObjectID                   uint32
	CorruptorTauntMask         uint8
	DeletedOwnedObjectIDs      []uint32
	LocusID                    uint32
	MarkerSetName              string
	PreviousHealth             float32
	HitPoint                   float32
	Damage                     float32
	ResolvedDamage             float32 // Mitigated hit before remaining health caps it.
	AbsorbedDamage             float32
	RemainingLocusActorCount   int
	RemainingMarkerSetCount    int
	RemainingActorCount        int
	IsDefeated                 bool
	IsShieldStarted            bool
	IsSpawnStealthRevealed     bool
	IsTurtleStarted            bool
	IsSelfResurrectionStarted  bool
	IsCorruptorStageTwoStarted bool
	IsAreaShiftStarted         bool
	IsDamageImmune             bool
	IsAbsorptionShieldHit      bool
	IsAbsorptionShieldBroken   bool
	IsAbsorptionShieldRenewed  bool
	IsLocusCleared             bool
	AreAllNPCsDefeated         bool
	PassiveHeals               []PassiveHeal
	EnragedObjectIDs           []uint32
}

type PassiveHeal struct {
	IsCritical     bool
	SourceObjectID uint32
	Target         Snapshot
	Amount         float32
}

// DamageEvent is one resolved nonlethal NPC damage outcome for member
// projection. Presentation adapters decide how to encode damage and immune
// feedback for each client.
type DamageEvent struct {
	IsPeriodic     bool
	SourceObjectID uint32
	TargetObjectID uint32
	Position       game.Vec3
	Damage         float32
	HitPoint       float32
	IsCritical     bool
	IsDamageImmune bool
}

type ActionEventKind uint8

const (
	ActionEventAggro ActionEventKind = iota + 1
	ActionEventPursuit
	ActionEventPursuitStep
	ActionEventPursuitRedirect
	ActionEventAttack
	ActionEventCancel
	ActionEventReturn
	ActionEventBossActive
	ActionEventMovementPause
	ActionEventAnimationState
)

type ActionEvent struct {
	Kind                  ActionEventKind
	Plan                  FirstActionPlan
	Timestamp             uint64
	DisplayedBossObjectID uint32
	AnimationState        uint32
}

type ForcedMovementEvent struct {
	Plan        AttackPlan
	Destination game.Vec3
	Timestamp   uint64
	IsLanding   bool
}

type DeathEventKind uint8

const (
	DeathDamage DeathEventKind = iota + 1
	DeathHitPoint
	DeathTargetable
	DeathAnimation
	DeathEffect
	DeathMovementStop
	DeathCollision
	DeathDelete
	DeathGraphics
	DeathPositionedEffect
)

// DeathEvent is one protocol-independent presentation mutation emitted by the
// retained death simulation.
type DeathEvent struct {
	Kind                DeathEventKind
	SourceObjectID      uint32
	TargetObjectID      uint32
	Damage              float32
	HitPoint            float32
	IntegerHitPoint     int32
	Timestamp           uint64
	AnimationName       string
	EffectName          string
	EffectSlot          uint8
	GraphicsState       uint32
	Position            game.Vec3
	Facing              game.Vec3
	IsFacingOmitted     bool
	IsSimpleSwarmEffect bool
	IsCritical          bool
	IsTargetable        bool
	IsEffectStopped     bool
	IsCollisionEnabled  bool
}

func ValidateSpawnPlan(plan SpawnPlan, objectIDLimit uint32) error {
	if math.IsNaN(float64(plan.SupportIdleMovementBuff)) || math.IsInf(float64(plan.SupportIdleMovementBuff), 0) ||
		plan.SupportIdleMovementBuff <= -1 || plan.SupportIdleMovementBuff > 0 {
		return errors.New("invalid support idle movement buff")
	}
	if plan.NPCPassiveRank < 0 || plan.NPCPassiveRank > 3 {
		return errors.New("invalid NPC passive rank")
	}
	mirrorErr := validateAttributeMirrorPlan(plan)
	if mirrorErr != nil {
		return fmt.Errorf("spawnMirror: %w", mirrorErr)
	}
	profile := plan.NPCProfile
	if plan.InitialHitPoint < 0 || math.IsNaN(float64(plan.InitialHitPoint)) ||
		math.IsInf(float64(plan.InitialHitPoint), 0) {
		return errors.New("invalid initial health")
	}
	if math.IsNaN(float64(plan.ScalePreviewMultiplier)) || math.IsInf(float64(plan.ScalePreviewMultiplier), 0) ||
		(plan.ScalePreviewMultiplier != 0 && (plan.ScalePreviewMultiplier < 0.25 || plan.ScalePreviewMultiplier > 4)) {
		return errors.New("invalid scale preview")
	}
	if plan.PlacementScale < 0 || math.IsNaN(float64(plan.PlacementScale)) ||
		math.IsInf(float64(plan.PlacementScale), 0) {
		return errors.New("invalid placement scale")
	}
	if objectIDLimit == 0 || plan.ObjectID == 0 || plan.ObjectID >= objectIDLimit ||
		plan.NounName == "" || !profile.IsKnown || profile.HitPoint <= 0 ||
		profile.PowerPoint < 0 || !zonegeometry.IsFinite(plan.Position) ||
		!zonegeometry.IsFinite(plan.Rotation) {
		return errors.New("invalid plan")
	}
	if plan.Introduction > SpawnIntroductionAmbush {
		return errors.New("invalid introduction")
	}
	if plan.BossIdentity.IsKnown {
		if !IsBossIdentityValid(plan.BossIdentity) {
			return errors.New("invalid elite identity")
		}
		if !plan.IsBoss && !plan.IsCaptain && !plan.IsElite {
			return errors.New("unexpected elite identity")
		}
	} else if plan.IsBoss {
		return errors.New("missing boss identity")
	}
	for _, stat := range []float32{
		profile.HitPoint, profile.PowerPoint, profile.Strength, profile.Dexterity,
		profile.Mind, profile.DodgeRating, profile.ResistRating, profile.CriticalRating,
		profile.DifficultyDamageMultiplier,
	} {
		if math.IsNaN(float64(stat)) || math.IsInf(float64(stat), 0) || stat < 0 {
			return errors.New("invalid profile")
		}
	}
	return nil
}

// SpawnHitPoint keeps supplied current health separate from class maximum HP.
// Build 103 CreateCreature caps its optional HP operand after actor creation.
func (e SpawnPlan) SpawnHitPoint() float32 {
	if e.InitialHitPoint > 0 {
		return min(e.InitialHitPoint, e.NPCProfile.HitPoint)
	}
	return e.NPCProfile.HitPoint
}
