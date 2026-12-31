package content

import (
	"errors"
	"fmt"
	"github.com/darkspinnet/darkspin/server/game"
	"strings"

	"github.com/darkspinnet/darkspin/server/attribute"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zoneobject "github.com/darkspinnet/darkspin/server/zone/object"
	zoneteleport "github.com/darkspinnet/darkspin/server/zone/teleport"
)

const campaignPlayerCompatibilityFootprint = float32(0.8)

// HeroAbilitySlot identifies one authored slot in a playable hero kit. The
// names match the source creature template rather than the client's action-bar
// index, which is a transport concern.
type HeroAbilitySlot uint8

const (
	HeroAbilityPassive HeroAbilitySlot = iota
	HeroAbilityBasic
	HeroAbilityRandom
	HeroAbilitySpecialOne
	HeroAbilitySpecialTwo
)

// HeroAbility retains both the immutable content identity and any definition
// understood by the constrained Lua compiler. An empty Definition with a
// CompileError remains useful evidence; it must not silently become a generic
// ability at runtime.
type HeroAbility struct {
	ID           uint32
	AssetName    string
	Definition   sim.AbilityDefinition
	CompileError string
}

// HeroKit is the five-slot authored ability kit for one playable hero noun.
type HeroKit struct {
	Noun      uint32
	Name      string
	Abilities map[HeroAbilitySlot]HeroAbility
}

type Programs struct {
	ChainLevel                   []string
	ArenaLevels                  map[string]ArenaLevel
	Critical                     sim.CriticalTuning
	Difficulty                   sim.DifficultyCombatTuning
	PlayerBasicAbility           map[uint32]sim.AbilityDefinition
	PlayerBasicUnsupported       map[uint32]string
	HeroKits                     map[uint32]HeroKit
	NonPlayerHitPoint            map[uint32]float32
	NonPlayerDefenses            map[uint32]game.CampaignNPCProfile
	CompanionMirrorTuning        game.AttributeMirrorTuning
	NonPlayerAggroRanges         map[uint32]float32
	NonPlayerCritical            map[uint32]sim.CriticalProfile
	NounPhysics                  map[string]NounPhysics
	NounPhysicsByID              map[uint32]NounPhysics
	NavigationFootprintsByNoun   map[uint32]game.NavigationFootprint
	OrbitDefinitionsByInstance   map[uint32]OrbitDefinition
	SpawnExtentsByNoun           map[string]game.Vec3
	NPCDeathAnimations           map[string]string
	NPCCriticalDeathAnimations   map[string][12]string
	HeroCriticalDeathStates      map[uint32][6]uint32
	ProjectileHalfExtent         sim.Position
	ProjectileDefinitions        map[uint32]ProjectileDefinition
	QuadraFirstAggro             sim.Program
	LightningBasic               sim.AbilityDefinition
	ElectronSphere               sim.AbilityDefinition
	SupportHealerBasic           sim.AbilityDefinition
	SupportHealerPassive         sim.SummonPassiveDefinition
	SupportHealerPetBasic        sim.AbilityDefinition
	SupportHealerPetAggroRange   float32
	SentryDroneLaser             sim.AbilityDefinition
	NomadDroneLaser              sim.AbilityDefinition
	FireTempestPetBasic          sim.AbilityDefinition
	BeastPetBasic                sim.AbilityDefinition
	PlasmaSentinelPetBasic       sim.AbilityDefinition
	PoisonMelee                  sim.AbilityDefinition
	PoisonCloud                  sim.AbilityDefinition
	PlasmaLightning              sim.AbilityDefinition
	TailZap                      sim.AbilityDefinition
	BurstShot                    sim.AbilityDefinition
	InteractWithObelisk          sim.AbilityDefinition
	InteractHealthObelisk        sim.AbilityDefinition
	IntroAbilitySecond           MarkerProgram
	IntroHealthAndPower          sim.MarkerTrigger
	IntroOverdrive               MarkerProgram
	IntroSecondCreature          MarkerProgram
	SecurityTeleporter           sim.LuaBytecode
	TeleporterModifier           sim.LuaBytecode
	AuraUtils                    sim.LuaBytecode
	SleepingCloud                sim.LuaBytecode
	Psistorm                     sim.LuaBytecode
	Strafe                       sim.LuaAbilityInput
	SmallStrafe                  sim.LuaAbilityInput
	FieldMedicHealthContribution attribute.Contribution
	BossTeleporter               zoneteleport.Simulation
	InvisibleBehavior            sim.Program
	SpawnModifier                sim.Program
	SoloSupportUnlock            sim.Program
	SupportUnlock                sim.Program
	OverdriveUnlock              sim.Program
	CatalystUnlock               sim.Program
	CrystalPickup                sim.Program
	ObjectiveInitializers        []sim.Program
	ObjectiveInput               []sim.LuaObjectiveInput
	CrystalDefinitions           []sim.CrystalDefinition
	CrystalEffectsByNoun         map[string]CrystalEffect
	CrystalLevelOffsets          []sim.CrystalLevelOffset
	CrystalLineBonusPercent      float32
	TutorialMajorStageCount      uint32
	CrystalMinorStageCount       uint32
	EliteRewardBonus             uint32
}

// CrystalEffect is noun-owned catalyst identity for pickup, HUD, and effect
// consumers. The drop selection weights remain in CrystalDefinitions.
type CrystalEffect struct {
	ResourceID   int64
	NounAsset    uint32
	ModifierHash uint32
	ModifierName *string
	Color        uint32
	Rarity       uint32
}

// ArenaSpawn is one content-authored player placement and facing.
type ArenaSpawn struct {
	Position        sim.Position
	RotationDegrees float32
}

// ArenaLevel retains the four authored spawn groups for one PVP map. Groups
// one and two are staging lobbies; groups three and four are combat starts.
type ArenaLevel struct {
	SpawnGroups [4][]ArenaSpawn
	Scenery     []game.CampaignDirectorMarker
	FireVents   []game.CampaignDirectorMarker
	GeyserSets  []ArenaGeyserSet
}

type ArenaGeyserSet struct {
	Markers []game.CampaignDirectorMarker
	Weight  uint32
}

// CryosGeyserMarkers draws one published variant per match, so setup and the
// shared hazard clock agree across peers, rounds and reconnects.
func (e ArenaLevel) CryosGeyserMarkers(gameID uint32) []game.CampaignDirectorMarker {
	var totalWeight uint64
	for _, set := range e.GeyserSets {
		totalWeight += uint64(set.Weight)
	}
	if totalWeight == 0 {
		return nil
	}
	random := sim.NewSimulatorRandom(gameID ^ 0x65122d2f)
	draw := uint64(random.Float64() * float64(totalWeight))
	for _, set := range e.GeyserSets {
		if draw < uint64(set.Weight) {
			return set.Markers
		}
		draw -= uint64(set.Weight)
	}
	return nil
}

// ArenaSpawnGroup returns one authored one-based spawn group.
func (e *Programs) ArenaSpawnGroup(levelName string, group uint16) []ArenaSpawn {
	if group == 0 || group > 4 {
		return nil
	}
	level, isFound := e.ArenaLevels[levelName]
	if !isFound {
		return nil
	}
	return level.SpawnGroups[group-1]
}

// HeroAbility resolves an authored hero slot without applying a wire-index or
// compatibility fallback.
func (e *Programs) HeroAbility(noun uint32, slot HeroAbilitySlot) (HeroAbility, bool) {
	kit, isFound := e.HeroKits[noun]
	if !isFound {
		return HeroAbility{}, false
	}
	ability, isFound := kit.Abilities[slot]
	return ability, isFound
}

type NounPhysics = zoneobject.NounPhysics

type OrbitDefinition struct {
	Height float32
	Radius float32
	Speed  float32
}

func (e *Programs) NounOrbitDefinition(nounName string) (OrbitDefinition, bool) {
	nounStem := strings.TrimSuffix(strings.ToLower(nounName), ".noun")
	definition, isFound := e.OrbitDefinitionsByInstance[util.HashID(nounStem)]
	return definition, isFound
}

// NPCDeathPhysics overlays animation selection without changing combat geometry.
func (e *Programs) NPCDeathPhysics(nounName string) NounPhysics {
	physics := e.NounPhysics[nounName]
	nounKey := strings.ToLower(nounName)
	animationName := e.NPCDeathAnimations[nounKey]
	if animationName == "" {
		// Named captains use the same noun rig as their ordinary ranked family.
		animationName = e.NPCDeathAnimations[strings.ReplaceAll(nounKey, "_captain", "")]
	}
	if animationName != "" {
		physics.OrdinaryDeathAnimation = animationName
	}
	criticalAnimations := e.NPCCriticalDeathAnimations[nounKey]
	if criticalAnimations == [12]string{} {
		criticalAnimations = e.NPCCriticalDeathAnimations[strings.ReplaceAll(nounKey, "_captain", "")]
	}
	physics.CriticalDeathAnimations = criticalAnimations
	return physics
}

type MarkerProgram struct {
	Program      sim.Program
	Trigger      sim.MarkerTrigger
	CallbackName string
}

func (e *Programs) FootprintRadius(assetName string) (float32, error) {
	noun, isFound := e.NounPhysics[assetName]
	if !isFound || noun.FootprintRadius <= 0 {
		return 0, fmt.Errorf("nounFootprint: %s", assetName)
	}
	return noun.FootprintRadius, nil
}

func (e *Programs) FootprintRadiusByNoun(noun uint32) (float32, error) {
	if noun == 0 {
		return 0, errors.New("nounFootprint: invalid noun")
	}
	for assetName, physics := range e.NounPhysics {
		if util.HashID(assetName) == noun && physics.FootprintRadius > 0 {
			return physics.FootprintRadius, nil
		}
	}
	if _, isPlayerCreature := e.PlayerBasicAbility[noun]; isPlayerCreature {
		return campaignPlayerCompatibilityFootprint, nil
	}
	return 0, fmt.Errorf("nounFootprint: %#x", noun)
}

func (e *Programs) BasicAttackCenterRange(
	assetName string, abilityRange float32,
) (float32, error) {
	attackerFootprint, err := e.FootprintRadius(assetName)
	if err != nil {
		return 0, fmt.Errorf("attackerFootprint: %w", err)
	}
	playerFootprint, err := e.FootprintRadius("PC_EL_Rogue.Noun")
	if err != nil {
		return 0, fmt.Errorf("playerFootprint: %w", err)
	}
	if abilityRange <= 0 {
		return 0, errors.New("abilityRange: invalid")
	}
	return abilityRange + attackerFootprint + playerFootprint, nil
}

func (e *Programs) SummonCompanionAttackCenterRange(
	assetName string, abilityRange float32,
) (float32, error) {
	companionFootprint, err := e.FootprintRadius("HelperMelee.Noun")
	if err != nil {
		return 0, fmt.Errorf("companionFootprint: %w", err)
	}
	targetFootprint, err := e.FootprintRadius(assetName)
	if err != nil {
		return 0, fmt.Errorf("targetFootprint: %w", err)
	}
	if abilityRange <= 0 {
		return 0, errors.New("abilityRange: invalid")
	}
	return abilityRange + companionFootprint + targetFootprint, nil
}

func (e *Programs) ProjectileGeometry(
	zOverride float32,
) (zoneability.ProjectileCollisionGeometry, error) {
	player, isFound := e.NounPhysics["PC_EL_Rogue.Noun"]
	if !isFound || e.ProjectileHalfExtent.X <= 0 || e.ProjectileHalfExtent.Y <= 0 ||
		e.ProjectileHalfExtent.Z <= 0 {
		return zoneability.ProjectileCollisionGeometry{},
			errors.New("projectileGeometry: missing")
	}
	halfExtent := e.ProjectileHalfExtent
	if zOverride > 0 {
		halfExtent.Z = zOverride
	}
	return zoneability.ProjectileCollisionGeometry{
		ProjectileHalfExtent: halfExtent,
		TargetMinimum:        player.BoundMinimum,
		TargetMaximum:        player.BoundMaximum,
	}, nil
}

func (e *Programs) NavigationRadiusByNoun(noun uint32, scale float32) (float32, error) {
	footprint, isFound := e.NavigationFootprintsByNoun[noun]
	if !isFound {
		return 0, errors.New("navigation noun footprint unavailable")
	}
	radius, err := footprint.ActorRadius(scale)
	if err != nil {
		return 0, fmt.Errorf("nounActorRadius: %w", err)
	}
	return radius, nil
}
