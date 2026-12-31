package game

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/darkspinnet/darkspin/server/sporenet"
	"github.com/darkspinnet/darkspin/server/util"
)

var (
	ErrGameplayUserNotFound = errors.New("gameplay user not found")
	ErrGameplayGameNotFound = errors.New("gameplay game not found")
	ErrGameplaySlotNotFound = errors.New("gameplay slot not found")
	ErrGameplayTeamNotFound = errors.New("gameplay team not found")
	ErrGameplayNotReady     = errors.New("gameplay game not ready")
	ErrGameplayDifficulty   = errors.New("gameplay difficulty invalid")
	ErrGameplaySquadInvalid = errors.New("gameplay squad invalid")
)

const (
	MinimumCampaignDifficulty uint32 = 1
	FinalCampaignStage        uint32 = 72
	MaximumCampaignDifficulty uint32 = 100
)

// ActiveUserFinder resolves only users authenticated in the current server
// process. Gameplay identity binding must not load an unauthenticated profile
// directly from durable storage.
type ActiveUserFinder interface {
	UserByID(int64) *sporenet.User
}

// GameplayBinding is the authorized game membership needed by a gameplay
// transport. It deliberately contains no RakNet representation details.
type GameplayBinding struct {
	scenarioMapBinding
	scenarioRecipeBinding
	Endpoint                    NetworkEndpoint
	GameID                      uint32
	RunSeed                     uint64
	Level                       string
	IsTutorialV2Enabled         bool
	PlayerMask                  uint32
	UserID                      uint64
	IsServerBot                 bool
	BotOwnerUserID              uint64
	BotDisplayName              string
	BotSourceSquadID            uint32
	IsBotSquadMirroringDisabled bool
	AvatarID                    uint32
	AvatarLevel                 uint32
	AvatarXP                    float32
	DeckScore                   uint32
	StartingAvatarXP            float32
	FuelTankCapacity            uint32
	ChainProgression            uint32
	PartyCompletedStages        []uint32
	PreviousReplayMinions       []string
	IsFirstTimeDirectorEnabled  bool
	ChainLevelIndex             uint32
	StarLevel                   uint32
	IsOverdriveUnlocked         bool
	IsCatalystUnlocked          bool
	IsDiagonalCatalystUnlocked  bool
	CatalystSlotCount           uint32
	IsReplay                    bool
	IsReplayRandomized          bool
	IsNoReplay                  bool
	IsWarped                    bool
	IsSurvival                  bool
	SurvivalRound               uint32
	SurvivalStart               uint32
	IsCheckpointRestore         bool
	DNA                         uint32
	Difficulty                  uint32
	Mode                        Mode
	IsRanked                    bool
	Slot                        uint16
	Team                        uint16
	MemberLimit                 uint16
	ParticipantCount            uint16
	CombatParticipantCount      uint16
	SidekickRule                *SidekickRule
	SquadID                     uint32
	Creatures                   [3]GameplayCreature
	ActivatedCreatures          []GameplayCreature
}

// RefreshReplay derives the build-103 HasBeatenThisLevel predicate from the
// authorized account progression and selected one-based chain slot. IsReplay
// remains server-internal and is not a Blaze or RakNet field.
func (e *GameplayBinding) RefreshReplay() {
	if e == nil {
		return
	}
	e.IsReplay = e.IsWarped || e.Mode == ModeChain && e.ChainLevelIndex != 0 &&
		e.ChainProgression >= e.ChainLevelIndex
}

// IsFirstRunLevel reports whether the selected chain level has not been cleared.
func (e GameplayBinding) IsFirstRunLevel() bool {
	return e.Mode == ModeChain && !e.IsWarped && e.StarLevel == 0 && e.ChainLevelIndex != 0 &&
		e.ChainProgression < e.ChainLevelIndex
}

// GameplayRoster is the transport-neutral player presentation retained by a
// zone so every member can establish the same set of hero objects.
type GameplayRoster struct {
	AvatarLevel         uint32
	AvatarXP            float32
	DeckScore           uint32
	ChainProgression    uint32
	IsOverdriveUnlocked bool
	DNA                 uint32
	Creatures           [3]GameplayCreature
}

func (e GameplayBinding) Roster() GameplayRoster {
	return GameplayRoster{
		AvatarLevel: e.AvatarLevel, AvatarXP: e.AvatarXP,
		DeckScore:        e.DeckScore,
		ChainProgression: e.ChainProgression, DNA: e.DNA,
		IsOverdriveUnlocked: e.IsOverdriveUnlocked,
		Creatures:           e.Creatures,
	}
}

// GameplayCreature is the transport-neutral selected hero identity needed to
// construct a gameplay roster. Appearance assets remain a RakNet adapter concern.
type GameplayCreature struct {
	IsModBound                 bool
	ID                         uint32
	Name                       string
	Noun                       uint32
	Version                    uint32
	AppearanceVersion          uint32
	PassiveAbility             uint32
	AbilityRanks               [gameplayCharacterAbilitySlots]int32
	SharedAbilityOffset        Vec3
	EquipmentGrants            EquipmentGrant
	ElementType                string
	ClassType                  string
	HitPoint                   float32
	PowerPoint                 float32
	MaximumHitPoint            float32
	MaximumPowerPoint          float32
	GearScore                  float32
	ItemPoints                 float32
	FlattenedGearScore         float32
	FunctionalItemCount        uint32
	IgnoredFunctionalItemCount uint32
	FunctionalWeaponItemCount  uint32
	MinimumFunctionalItemLevel uint32
	MaximumFunctionalItemLevel uint32
	WeaponItemLevel            uint32
	WeaponDamageModifier       float32
	SidekickDamageRatio        float32
	PartAttribute              [partAttributeCount]float32
	Strength                   float32
	Dexterity                  float32
	Mind                       float32
	MinimumWeaponDamage        float32
	MaximumWeaponDamage        float32
	DamageProfile              DamageProfile
	HealingProfile             HealingProfile
	HealingTargetProfile       HealingTargetProfile
	TimingProfile              TimingProfile
	CriticalRating             float32
	CriticalRatingPerPercent   float32
	PhysicalDefense            float32
	EnergyDefense              float32
	PetDamage                  float32
	PetHealthIncrease          float32
	RangeIncrease              float32
	AreaDurationIncrease       float32
	OverdriveBuildupIncrease   float32
	OverdriveDurationIncrease  float32
	LifeSteal                  float32
	AutoCrit                   float32
	CriticalDamageIncrease     float32
	PhysicalDamageReduction    float32
	EnergyDamageReduction      float32
	DamageReflection           float32
	PassiveAuraRadius          float32
	PassiveKillDamageIncrease  float32
	PassiveMaximumStack        uint32
	PassiveStackPerKill        uint32
	PassiveMovementIncrease    float32
	PassiveHealthAttackMax     float32
	PassiveHealthMovementMax   float32
	PassiveBehindDamage        float32
	PlayerExperienceIncrease   float32
}

// GameplayJoin authorizes a gameplay connection against Blaze-created game
// membership without mutating the user or game.
type GameplayJoin struct {
	userFinder           ActiveUserFinder
	gameManager          *Manager
	partCatalog          *PartCatalog
	tutorialEndPublisher TutorialEndPublisher
	inventoryPublisher   InventoryPublisher
	systemChatPublisher  SystemChatPublisher
	kickPublisher        CampaignKickPublisher
	kickCheckpoint       CampaignKickCheckpoint
	appearanceStore      AppearanceStore
}

func NewGameplayJoin(
	userFinder ActiveUserFinder, gameManager *Manager, partCatalog ...*PartCatalog,
) (*GameplayJoin, error) {
	if userFinder == nil {
		return nil, errors.New("create gameplay join: nil user finder")
	}
	if gameManager == nil {
		return nil, errors.New("create gameplay join: nil game manager")
	}
	operation := &GameplayJoin{userFinder: userFinder, gameManager: gameManager}
	if len(partCatalog) > 0 {
		operation.partCatalog = partCatalog[0]
	}
	return operation, nil
}

// ReserveCampaignLaunchHandoff protects the frozen co-op roster during preparation.
func (o *GameplayJoin) ReserveCampaignLaunchHandoff(gameID uint32) error {
	if o == nil || o.gameManager == nil {
		return errors.New("campaign launch handoff unavailable")
	}
	instance := o.gameManager.Game(gameID)
	if instance == nil {
		return fmt.Errorf("campaignHandoffGame: %w", ErrGameplayGameNotFound)
	}
	instance.ReserveLaunchHandoffRemovals()
	return nil
}

// ConfirmBotHostLoading releases a pending leave only on the human's loading status.
func (e *GameplayJoin) ConfirmBotHostLoading(gameID uint32, userID uint64) {
	if e == nil || e.gameManager == nil {
		return
	}
	instance := e.gameManager.Game(gameID)
	if instance == nil {
		return
	}
	instance.mu.Lock()
	defer instance.mu.Unlock()
	if instance.botHostLoading != nil && instance.hostUserID == int64(userID) {
		close(instance.botHostLoading)
		instance.botHostLoading = nil
	}
}

// ExpireCampaignLaunchHandoff retires an unused shell-removal allowance once
// this player has entered gameplay. A later Abort must leave the mission.
func (e *GameplayJoin) ExpireCampaignLaunchHandoff(gameID uint32, userID uint64) bool {
	if e == nil || e.gameManager == nil {
		return false
	}
	instance := e.gameManager.Game(gameID)
	if instance == nil {
		return false
	}
	return instance.ConsumeLaunchHandoffRemoval(int64(userID))
}

func (o *GameplayJoin) GenerateCampaignPart(
	creature GameplayCreature, difficulty uint32, campaignStage uint32, choice uint32, isBoss bool,
) (sporenet.Part, error) {
	if o == nil || o.partCatalog == nil {
		return sporenet.Part{}, errors.New("campaign part catalog unavailable")
	}
	part, err := o.partCatalog.GenerateCampaignCreaturePart(
		creature.ClassType, creature.ElementType, creature.Name,
		max(uint32(1), difficulty),
		max(uint32(1), campaignStage), choice, isBoss,
	)
	if err != nil {
		return sporenet.Part{}, fmt.Errorf("campaignPartGenerate: %w", err)
	}
	return part, nil
}

// GenerateCampaignPartFromBag applies the ordinary campaign drop policy with
// player-local category rotation and rarity pity owned by the gameplay session.
func (e *GameplayJoin) GenerateCampaignPartFromBag(
	creature GameplayCreature, difficulty uint32, campaignStage uint32, choice uint32,
	slotBag *CampaignPartSlotBag, rarityBag *CampaignPartRarityBag, isBoss bool,
) (sporenet.Part, error) {
	if e == nil || e.partCatalog == nil {
		return sporenet.Part{}, errors.New("campaign part catalog unavailable")
	}
	part, err := e.partCatalog.GenerateCampaignPartFromBag(
		creature.ClassType, creature.ElementType, creature.Name,
		max(uint32(1), difficulty),
		max(uint32(1), campaignStage), choice, slotBag, rarityBag, isBoss,
	)
	if err != nil {
		return sporenet.Part{}, fmt.Errorf("campaignPartBagGenerate: %w", err)
	}
	return part, nil
}

// GenerateCampaignSpecialPartFromBag applies player-local rarity pity to a
// compatible limited-edition campaign drop.
func (e *GameplayJoin) GenerateCampaignSpecialPartFromBag(
	creature GameplayCreature, difficulty uint32, campaignStage uint32, choice uint32,
	rigblockID uint16, rarityBag *CampaignPartRarityBag, isBoss bool,
) (sporenet.Part, error) {
	if e == nil || e.partCatalog == nil {
		return sporenet.Part{}, errors.New("campaign special part catalog unavailable")
	}
	part, err := e.partCatalog.GenerateCampaignSpecialPartFromBag(
		creature.ClassType, creature.ElementType, creature.Name,
		max(uint32(1), difficulty),
		max(uint32(1), campaignStage), choice, rigblockID, rarityBag, isBoss,
	)
	if err != nil {
		return sporenet.Part{}, fmt.Errorf("campaignSpecialPartBagGenerate: %w", err)
	}
	return part, nil
}

// GenerateCampaignPartForSlot applies the ordinary campaign drop policy while
// restricting compatible bases to one equipment slot.
func (o *GameplayJoin) GenerateCampaignPartForSlot(
	creature GameplayCreature, difficulty uint32, campaignStage uint32, choice uint32,
	slotType string, isBoss bool,
) (sporenet.Part, error) {
	if o == nil || o.partCatalog == nil {
		return sporenet.Part{}, errors.New("campaign part catalog unavailable")
	}
	part, err := o.partCatalog.GenerateCampaignCreaturePartForSlot(
		creature.ClassType, creature.ElementType, creature.Name,
		max(uint32(1), difficulty),
		max(uint32(1), campaignStage), choice, slotType, isBoss,
	)
	if err != nil {
		return sporenet.Part{}, fmt.Errorf("campaignPartSlotGenerate: %w", err)
	}
	return part, nil
}

// CampaignPartDefinition returns the immutable base-item metadata used to
// explain a generated campaign drop without exposing the catalog itself.
func (o *GameplayJoin) CampaignPartDefinition(rigblockID uint16) (PartDefinition, bool) {
	if o == nil || o.partCatalog == nil {
		return PartDefinition{}, false
	}
	return o.partCatalog.ByRigblock(rigblockID)
}

// ValidateGeneratedCampaignPart checks a generated descriptor at a gameplay
// publication boundary against the loaded catalog.
func (e *GameplayJoin) ValidateGeneratedCampaignPart(part sporenet.Part) error {
	if e == nil || e.partCatalog == nil {
		return errors.New("campaign part catalog unavailable")
	}
	err := e.partCatalog.ValidateGeneratedCampaignPart(part)
	if err != nil {
		return fmt.Errorf("campaignPartValidate: %w", err)
	}
	return nil
}

func (o *GameplayJoin) GenerateCampaignSpecialPart(
	creature GameplayCreature, difficulty uint32, campaignStage uint32, choice uint32,
	rigblockID uint16, isBoss bool,
) (sporenet.Part, error) {
	if o == nil || o.partCatalog == nil {
		return sporenet.Part{}, errors.New("campaign special part catalog unavailable")
	}
	part, err := o.partCatalog.GenerateCampaignSpecialPart(
		creature.ClassType, creature.ElementType, max(uint32(1), difficulty),
		max(uint32(1), campaignStage), choice, rigblockID, isBoss,
	)
	if err != nil {
		return sporenet.Part{}, fmt.Errorf("campaignSpecialPartGenerate: %w", err)
	}
	return part, nil
}

func (o *GameplayJoin) GenerateCampaignRewardPart(
	creature GameplayCreature, chainArgument uint32, campaignStage uint32, choice uint32,
	rarity sporenet.PartRarity,
) (sporenet.Part, error) {
	if o == nil || o.partCatalog == nil {
		return sporenet.Part{}, errors.New("campaign reward part catalog unavailable")
	}
	part, err := o.partCatalog.GenerateCampaignCreatureRewardPart(
		creature.ClassType, creature.ElementType, creature.Name,
		max(uint32(1), chainArgument),
		max(uint32(1), campaignStage), choice, rarity,
	)
	if err != nil {
		return sporenet.Part{}, fmt.Errorf("campaignRewardPartGenerate: %w", err)
	}
	return part, nil
}

func (o *GameplayJoin) Execute(ctx context.Context, userID int64) (GameplayBinding, error) {
	if ctx == nil {
		return GameplayBinding{}, errors.New("gameplay join: nil context")
	}
	err := ctx.Err()
	if err != nil {
		return GameplayBinding{}, fmt.Errorf("joinContext: %w", err)
	}
	user := o.userFinder.UserByID(userID)
	if user == nil {
		return GameplayBinding{}, fmt.Errorf("joinUser: %w", ErrGameplayUserNotFound)
	}
	err = authorizeGameplayAccount(ctx, o.userFinder, userID)
	if err != nil {
		return GameplayBinding{}, fmt.Errorf("joinAccess: %w", err)
	}
	instance := o.gameManager.Game(user.CurrentGameID())
	if instance == nil {
		return GameplayBinding{}, fmt.Errorf("joinGame: %w", ErrGameplayGameNotFound)
	}
	slot, playerMask, isFound := instance.PlayerBinding(user.Account.ID)
	if !isFound {
		return GameplayBinding{}, fmt.Errorf("joinSlot: %w", ErrGameplaySlotNotFound)
	}
	err = instance.waitGameplayReady(ctx)
	if err != nil {
		return GameplayBinding{}, fmt.Errorf("joinReady: %w", err)
	}
	err = ctx.Err()
	if err != nil {
		return GameplayBinding{}, fmt.Errorf("joinWaitContext: %w", err)
	}
	if o.userFinder.UserByID(userID) != user {
		return GameplayBinding{}, fmt.Errorf("joinIdentity: %w", ErrGameplayUserNotFound)
	}
	err = authorizeGameplayAccount(ctx, o.userFinder, userID)
	if err != nil {
		return GameplayBinding{}, fmt.Errorf("joinAdmission: %w", err)
	}
	if o.gameManager.Game(user.CurrentGameID()) != instance {
		return GameplayBinding{}, fmt.Errorf("joinInstance: %w", ErrGameplayGameNotFound)
	}
	slot, playerMask, isFound = instance.PlayerBinding(user.Account.ID)
	if !isFound || playerMask&(uint32(1)<<slot) == 0 {
		return GameplayBinding{}, fmt.Errorf("joinMember: %w", ErrGameplaySlotNotFound)
	}
	team, isTeamFound := instance.PlayerTeam(user.Account.ID)
	if instance.Info.Mode == ModeArena && !isTeamFound {
		return GameplayBinding{}, fmt.Errorf("joinTeam: %w", ErrGameplayTeamNotFound)
	}
	endpoint := instance.Info.HostNetwork.External
	if endpoint == (NetworkEndpoint{}) {
		endpoint = instance.Info.HostNetwork.Internal
	}
	view := user.View()
	squadID := view.Account.DefaultDeckPVEID
	if instance.Info.Mode == ModeArena {
		squadID = view.Account.DefaultDeckPVPID
	}
	difficulty, err := resolveGameplayDifficulty(instance.Info)
	if err != nil {
		return GameplayBinding{}, fmt.Errorf("joinDifficulty: %w", err)
	}
	binding := GameplayBinding{
		Endpoint: endpoint, GameID: instance.ID, RunSeed: instance.RunSeed,
		Level:      instance.Info.Level,
		PlayerMask: playerMask, UserID: uint64(user.Account.ID),
		AvatarID:    user.Account.AvatarID,
		AvatarLevel: user.Account.Level, AvatarXP: float32(user.Account.XP),
		StartingAvatarXP:    float32(user.Account.XP),
		FuelTankCapacity:    view.Account.UnlockFuelTanks,
		ChainProgression:    user.Account.ChainProgression,
		IsOverdriveUnlocked: user.Account.IsOverdriveUnlocked,
		DNA:                 user.Account.DNA, Difficulty: difficulty,
		Mode: instance.Info.Mode, Slot: slot, Team: team, MemberLimit: instance.Info.MaxPlayers,
		IsRanked:               instance.Info.Mode == ModeArena && instance.Info.Attributes["Ranked"] == "1",
		ParticipantCount:       instance.RosterParticipantCount(),
		CombatParticipantCount: instance.CombatParticipantCount(),
		IsWarped:               instance.Info.IsWarped,
		IsSurvival:             instance.Info.IsSurvival,
		SurvivalRound:          instance.Info.SurvivalRound,
		SurvivalStart:          instance.Info.SurvivalStart,
		StarLevel:              instance.Info.StarLevel,
		IsReplayRandomized:     instance.Info.IsReplayRandomized,
		IsNoReplay:             instance.Info.IsNoReplay,
		IsCheckpointRestore:    instance.IsCheckpointRestore(),
		SquadID:                squadID,
	}
	if !o.gameManager.levelAddons.allowsLevel(binding.Level, binding.Mode) {
		return GameplayBinding{}, fmt.Errorf("levelUnavailable: %q", binding.Level)
	}
	binding.IsTutorialV2Enabled = o.gameManager.levelAddons.IsTutorialEnabled && IsTutorialLevel(binding.Level)
	if binding.IsTutorialV2Enabled {
		binding.Level = TutorialLevel
	}
	binding.SidekickRule = o.partCatalog.sidekickRule()
	matchCatalog := o.partCatalog.forGameplayBinding(binding)
	binding.Creatures = selectedGameplayCreatures(view, matchCatalog, squadID)
	if binding.Mode == ModeChain {
		completeStarterSquad(view, matchCatalog, squadID, &binding.Creatures)
	}
	if binding.Mode != ModeTutorial {
		binding.DeckScore = matchCatalog.deckScore(binding.Creatures)
	}
	binding.ActivatedCreatures = activatedGameplayCreatures(view, matchCatalog)
	if binding.StarLevel != 0 && (binding.Mode != ModeChain || binding.Difficulty != FinalCampaignStage ||
		binding.ChainProgression < FinalCampaignStage || binding.IsWarped) {
		return GameplayBinding{}, errors.New("invalid endless deployment")
	}
	if binding.Mode == ModeChain && binding.Level != "" {
		selectedLevel, isSelected := o.gameManager.ChainLevelForSelection(binding.Difficulty)
		if (binding.IsWarped || binding.IsReplayRandomized) && !isSelected {
			return GameplayBinding{}, fmt.Errorf(
				"joinWarpSelection[%d]: unavailable", binding.Difficulty,
			)
		} else if binding.IsReplayRandomized {
			err = o.gameManager.ValidateCampaignAdmission(instance, binding.ChainProgression)
			if err != nil {
				return GameplayBinding{}, fmt.Errorf("joinReplay: %w", err)
			}
			binding.ChainLevelIndex = binding.Difficulty
		} else if binding.IsWarped {
			binding.ChainLevelIndex = binding.Difficulty
		} else if isSelected {
			if !strings.EqualFold(selectedLevel, binding.Level) {
				return GameplayBinding{}, fmt.Errorf(
					"joinChainSelection[%d]: got %q, want %q",
					binding.Difficulty, binding.Level, selectedLevel,
				)
			}
			binding.ChainLevelIndex = binding.Difficulty
		} else {
			chainLevelIndex, isFound := o.gameManager.ChainLevelIndex(binding.Level)
			if !isFound {
				return GameplayBinding{}, fmt.Errorf("joinChainLevel: %q", binding.Level)
			}
			if binding.Difficulty != chainLevelIndex {
				return GameplayBinding{}, fmt.Errorf(
					"joinChainSelection[%d]: got %q at %d",
					binding.Difficulty, binding.Level, chainLevelIndex,
				)
			}
			binding.ChainLevelIndex = chainLevelIndex
		}
	}
	err = o.resolveAppearances(ctx, &binding, view)
	if err != nil {
		return GameplayBinding{}, fmt.Errorf("joinAppearance: %w", err)
	}
	binding.RefreshReplay()
	binding.IsCatalystUnlocked = binding.Mode == ModeChain &&
		binding.ChainProgression >= 3
	binding.IsDiagonalCatalystUnlocked = user.Account.UnlockDiagonalCatalysts != 0
	binding.CatalystSlotCount = min(uint32(9), max(uint32(3), user.Account.UnlockCatalysts))
	err = o.gameManager.attachScenarioMap(&binding)
	if err != nil {
		return GameplayBinding{}, fmt.Errorf("joinScenario: %w", err)
	}
	err = o.gameManager.attachFocusedRecipe(&binding)
	if err != nil {
		return GameplayBinding{}, fmt.Errorf("joinRecipe: %w", err)
	}
	return binding, nil
}

// SelectCampaignSquad authorizes the squad selected by the client during the
// campaign preparation vote and replaces the provisional default squad.
func (o *GameplayJoin) SelectCampaignSquad(
	binding GameplayBinding, squadID uint32,
) (GameplayBinding, error) {
	if o == nil || o.userFinder == nil || binding.Mode != ModeChain || squadID == 0 {
		return GameplayBinding{}, fmt.Errorf("squadRequest: %w", ErrGameplaySquadInvalid)
	}
	user := o.userFinder.UserByID(int64(binding.UserID))
	if user == nil {
		return GameplayBinding{}, fmt.Errorf("squadUser: %w", ErrGameplayUserNotFound)
	}
	view := user.View()
	var selectedSquad *sporenet.Squad
	for index := range view.Squads {
		squad := &view.Squads[index]
		if squad.ID != squadID {
			continue
		}
		selectedSquad = squad
		break
	}
	if selectedSquad == nil {
		return GameplayBinding{}, fmt.Errorf("squadMissing[%d]: %w", squadID, ErrGameplaySquadInvalid)
	}
	// Account projection and deck updates both treat an empty legacy category
	// as PVE. Build 103's PlanetScreen sends the persistent deck ID after its
	// sub_4E4C40 full-roster/lock check, so rejecting that category here strands
	// an otherwise selectable squad after the screen has closed.
	if selectedSquad.Category != "" && !strings.EqualFold(selectedSquad.Category, "pve") {
		return GameplayBinding{}, fmt.Errorf(
			"squadCategory[%d:%q]: %w", squadID, selectedSquad.Category, ErrGameplaySquadInvalid,
		)
	}
	if selectedSquad.IsLockedFor(view.Account) {
		return GameplayBinding{}, fmt.Errorf(
			"squadLocked[%d:%d:%d]: %w", squadID, selectedSquad.Slot,
			max(uint32(1), view.Account.UnlockPVEDecks), ErrGameplaySquadInvalid,
		)
	}
	binding.SidekickRule = o.partCatalog.sidekickRule()
	matchCatalog := o.partCatalog.forGameplayBinding(binding)
	creatures := selectedGameplayCreatures(view, matchCatalog, squadID)
	completeStarterSquad(view, matchCatalog, squadID, &creatures)
	for index := range creatures {
		if creatures[index].ID == 0 || creatures[index].Noun == 0 {
			return GameplayBinding{}, fmt.Errorf(
				"squadCreature[%d:%d:%d]: %w", squadID, index,
				selectedSquad.CreatureIDs[index], ErrGameplaySquadInvalid,
			)
		}
	}
	binding.SquadID = squadID
	for index := range creatures {
		for _, activated := range binding.ActivatedCreatures {
			if creatures[index].ID == activated.ID {
				creatures[index].AppearanceVersion = activated.AppearanceVersion
				break
			}
		}
	}
	binding.Creatures = creatures
	binding.DeckScore = matchCatalog.deckScore(creatures)
	activatedCreatures := activatedGameplayCreatures(view, matchCatalog)
	for index := range activatedCreatures {
		for _, previous := range binding.ActivatedCreatures {
			if activatedCreatures[index].ID == previous.ID {
				activatedCreatures[index].AppearanceVersion = previous.AppearanceVersion
				break
			}
		}
	}
	binding.ActivatedCreatures = activatedCreatures
	err := o.gameManager.attachScenarioMap(&binding)
	if err != nil {
		return GameplayBinding{}, fmt.Errorf("squadScenario: %w", err)
	}
	err = o.gameManager.attachFocusedRecipe(&binding)
	if err != nil {
		return GameplayBinding{}, fmt.Errorf("squadRecipe: %w", err)
	}
	return binding, nil
}

func resolveGameplayDifficulty(info Info) (uint32, error) {
	if info.Mode == ModeTutorial || info.Mode == ModeArena {
		return MinimumCampaignDifficulty, nil
	}
	rawDifficulty := info.Attributes["SelectedDifficulty"]
	if rawDifficulty == "" {
		return MinimumCampaignDifficulty, nil
	}
	parsedDifficulty, err := strconv.ParseUint(rawDifficulty, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("difficultyParse: %w", ErrGameplayDifficulty)
	}
	difficulty := uint32(parsedDifficulty)
	if difficulty < MinimumCampaignDifficulty || difficulty > MaximumCampaignDifficulty {
		return 0, fmt.Errorf("difficultyRange[%d]: %w", difficulty, ErrGameplayDifficulty)
	}
	return difficulty, nil
}

// Build 103 can submit the starter deck ID without saving its newly activated third slot.
func completeStarterSquad(view sporenet.UserView, catalog *PartCatalog, squadID uint32, creatures *[3]GameplayCreature) {
	if len(view.Creatures) != 3 || creatures[0].ID == 0 || creatures[1].ID == 0 ||
		creatures[0].ID == creatures[1].ID || creatures[2].ID != 0 {
		return
	}
	for _, squad := range view.Squads {
		if squad.ID != squadID || squad.Slot != 1 || squad.CreatureIDs[2] != 0 ||
			(squad.Category != "" && squad.Category != "pve") || squad.IsLockedFor(view.Account) {
			continue
		}
		for _, creature := range view.Creatures {
			if creature != nil && creature.Template != nil && creature.ID != 0 &&
				creature.ID != creatures[0].ID && creature.ID != creatures[1].ID {
				creatures[2] = gameplayCreature(view, creature, catalog)
				return
			}
		}
	}
}

func selectedGameplayCreatures(
	view sporenet.UserView, partCatalog *PartCatalog, squadID uint32,
) [3]GameplayCreature {
	var selected [3]GameplayCreature
	var creatureID [3]uint32
	for _, squad := range view.Squads {
		if squad.ID == squadID {
			creatureID = squad.CreatureIDs
			break
		}
	}
	for position, id := range creatureID {
		for _, creature := range view.Creatures {
			if creature == nil || creature.ID != id {
				continue
			}
			selected[position] = gameplayCreature(view, creature, partCatalog)
			break
		}
	}
	return selected
}

func activatedGameplayCreatures(view sporenet.UserView, partCatalog *PartCatalog) []GameplayCreature {
	creatures := make([]GameplayCreature, 0, len(view.Creatures))
	for _, creature := range view.Creatures {
		if creature == nil || creature.Template == nil {
			continue
		}
		creatures = append(creatures, gameplayCreature(view, creature, partCatalog))
	}
	return creatures
}

func gameplayCreature(
	view sporenet.UserView, creature *sporenet.Creature, partCatalog *PartCatalog,
) GameplayCreature {
	selected := GameplayCreature{
		ID: creature.ID, Name: creature.Name(), Noun: creature.Noun(),
		IsModBound: view.Settings["mod.binding."+strconv.FormatUint(uint64(creature.Noun()), 10)] != "",
		Version:    creature.Version,
		GearScore:  creature.GearScore, ItemPoints: creature.ItemPoints, FlattenedGearScore: creature.FlattenedGearScore(),
	}
	if creature.Template != nil {
		offset := creature.Template.SharedAbilityOffset
		selected.SharedAbilityOffset = Vec3{X: offset[0], Y: offset[1], Z: offset[2]}
		selected.PassiveAbility = creature.Template.AbilityPassive
		selected.ElementType = strings.ToLower(creature.Template.ElementType)
		selected.ClassType = strings.ToLower(creature.Template.ClassType)
		selected.MinimumWeaponDamage = float32(creature.Template.WeaponMinDamage)
		selected.MaximumWeaponDamage = float32(creature.Template.WeaponMaxDamage)
	}
	partAttribute := [partAttributeCount]float32{}
	weaponDamageModifier := float32(0)
	maximumUnclassifiedItemLevel := uint32(0)
	maximumUnclassifiedDamageLevel := uint32(0)
	equippedParts, ignoredPartCount := gameplayEquippedParts(view.Parts, creature.ID)
	selected.IgnoredFunctionalItemCount = ignoredPartCount
	for index := range equippedParts {
		part := &equippedParts[index]
		if partCatalog != nil && !partCatalog.isPartAffixValid(part) {
			selected.IgnoredFunctionalItemCount++
			continue
		}
		selected.FunctionalItemCount++
		partCatalog.applyAbilityAffixes(&selected, creature.Template, part)
		partLevel := uint32(part.Level)
		if selected.MinimumFunctionalItemLevel == 0 ||
			partLevel < selected.MinimumFunctionalItemLevel {
			selected.MinimumFunctionalItemLevel = partLevel
		}
		selected.MaximumFunctionalItemLevel = max(
			selected.MaximumFunctionalItemLevel, partLevel,
		)
		definition, isDefinitionFound := partCatalog.ByRigblock(part.RigblockAssetID)
		if !isDefinitionFound {
			maximumUnclassifiedItemLevel = max(maximumUnclassifiedItemLevel, partLevel)
			maximumUnclassifiedDamageLevel = max(maximumUnclassifiedDamageLevel, partCatalog.effectiveItemLevel(partLevel, part.Rarity))
		}
		if isDefinitionFound && definition.SlotType == "weapon" {
			selected.FunctionalWeaponItemCount++
			selected.WeaponItemLevel = max(selected.WeaponItemLevel, partLevel)
		}
		attributes, isFound := partCatalog.runtimeAttributes(part)
		if !isFound {
			continue
		}
		for attributeIndex, amount := range attributes {
			partAttribute[attributeIndex] += amount
		}
		modifier := partCatalog.WeaponDamageModifier(part)
		if modifier > 0 {
			weaponDamageModifier = max(weaponDamageModifier, modifier)
		}
	}
	// A missing catalog definition cannot recover the persisted editor slot.
	// Retain that recovery only for unclassified items: known armor must never
	// supply a weapon level when the hero has no equipped weapon.
	if weaponDamageModifier <= 0 && maximumUnclassifiedItemLevel > 0 {
		selected.FunctionalWeaponItemCount = 1
		selected.WeaponItemLevel = maximumUnclassifiedItemLevel
		weaponDamageModifier = partCatalog.weaponDamageModifier(maximumUnclassifiedDamageLevel)
	}
	if weaponDamageModifier <= 0 {
		weaponDamageModifier = 1
	}
	sidekickRatio := float32(1)
	if creature.Template != nil && len(creature.Template.Stats) != 0 {
		sidekickRatio = partCatalog.sidekickRatio(selected.FlattenedGearScore)
	}
	if sidekickRatio < 1 {
		selected.SidekickDamageRatio = sidekickRatio
		for _, index := range [...]int{102, 103, 104, 105, 108} {
			partAttribute[index] *= sidekickRatio
		}
	}
	selected.WeaponDamageModifier = weaponDamageModifier
	selected.MinimumWeaponDamage, selected.MaximumWeaponDamage = equippedWeaponDamageRange(
		selected.MinimumWeaponDamage, selected.MaximumWeaponDamage,
		weaponDamageModifier, partAttribute,
	)
	isArena := partCatalog != nil && partCatalog.isArena
	var sidekick *heroStatSidekick
	if sidekickRatio < 1 {
		sidekick = &heroStatSidekick{ratio: sidekickRatio}
	}
	stats := gameplayCreatureStatsForMatch(creature, partAttribute, view.Account.UnlockStats, isArena, sidekick)
	for _, stat := range stats {
		amount := float32(stat.Maximum)
		attribute, isKnown := gameplayCorePartAttribute(stat.Name)
		if sidekick != nil && isKnown {
			amount = sidekick.attributes[attribute]
		}
		switch stat.Name {
		case "STR":
			selected.Strength = amount
		case "DEX":
			selected.Dexterity = amount
		case "MIND":
			selected.Mind = amount
		case "HLTH":
			selected.HitPoint = amount
			selected.MaximumHitPoint = selected.HitPoint
		case "MANA":
			selected.PowerPoint = amount
			selected.MaximumPowerPoint = selected.PowerPoint
		case "CRTR":
			selected.CriticalRating = amount
		case "PDEF":
			selected.PhysicalDefense = amount
		case "EDEF":
			selected.EnergyDefense = amount
		}
	}
	selected.PetDamage += partAttribute[63]
	// Equipment refresh applies movement deltas to this same baseline. Include
	// the initial loadout too, so ordinary movement and slow recovery agree.
	// LabsTuning 0x93b7e2b5 caps the equipment baseline before live buffs.
	partAttribute[48] = min(partAttribute[48], 1)
	selected.PassiveMovementIncrease += partAttribute[48]
	selected.PetHealthIncrease += partAttribute[64]
	selected.RangeIncrease += partAttribute[67]
	selected.AreaDurationIncrease += partAttribute[95]
	selected.OverdriveBuildupIncrease += partAttribute[69]
	selected.OverdriveDurationIncrease += partAttribute[70]
	selected.LifeSteal += partAttribute[35]
	selected.AutoCrit += partAttribute[19]
	selected.CriticalDamageIncrease += partAttribute[22]
	selected.PlayerExperienceIncrease += partAttribute[111]
	selected.PartAttribute = partAttribute
	if creature.Template != nil {
		primaryAttribute, isPrimaryAttributeFound := profilePrimaryAttribute(creature.Template, stats)
		if sidekick != nil && isPrimaryAttributeFound {
			index, isKnown := gameplayCorePartAttribute(profilePrimaryAttributeStat(creature.Template.Class))
			if isKnown {
				primaryAttribute = float64(sidekick.attributes[index])
			}
		}
		selected.DamageProfile = damageProfile(
			float32(primaryAttribute), isPrimaryAttributeFound, partAttribute,
		)
		if sidekickRatio < 1 {
			selected.DamageProfile.sidekickRatio = sidekickRatio
			selected.DamageProfile.minimumBaseWeaponDamage = float32(creature.Template.WeaponMinDamage)
			selected.DamageProfile.maximumBaseWeaponDamage = float32(creature.Template.WeaponMaxDamage)
		}
		selected.HealingProfile = healingProfile(
			float32(primaryAttribute), isPrimaryAttributeFound, partAttribute,
		)
		applyPassiveProperties(
			&selected,
			creature.Template.AbilityProperty[creature.Template.AbilityPassive],
		)
		applyRecoveredPassiveProperties(&selected)
	}
	selected.HealingTargetProfile = healingTargetProfile(partAttribute)
	selected.TimingProfile = timingProfile(partAttribute)
	selected.DamageProfile.PhysicalDefenseBoost = selected.PhysicalDefense
	selected.DamageProfile.EnergyDefenseBoost = selected.EnergyDefense
	return selected
}

func equippedWeaponDamageRange(
	minimum float32, maximum float32, weaponDamageModifier float32,
	partAttribute [partAttributeCount]float32,
) (float32, float32) {
	// Build 103 0x4ce151 keeps both cached endpoints in floating point.
	minimum = (minimum*weaponDamageModifier + partAttribute[104]) * (1 + partAttribute[106])
	maximum = (maximum*weaponDamageModifier + partAttribute[105]) * (1 + partAttribute[107])
	maximum = max(minimum, maximum)
	return minimum, maximum
}

const maximumGameplayFunctionalItemCount = 6

// gameplayEquippedParts applies the same six-functional-item boundary used by
// editor gear scoring. Legacy or malformed saves can retain more equipped
// rows; those rows must not silently grant combat stats that the editor never
// includes in the displayed loadout score.
func gameplayEquippedParts(
	parts []sporenet.Part, creatureID uint32,
) ([]sporenet.Part, uint32) {
	equippedParts := make([]sporenet.Part, 0, maximumGameplayFunctionalItemCount)
	seenPartIDs := make(map[uint64]struct{}, maximumGameplayFunctionalItemCount)
	ignoredPartCount := uint32(0)
	for _, part := range parts {
		if part.MarketStatus != sporenet.PartMarketOwned || part.EquippedToCreatureID != creatureID || part.IsFlair {
			continue
		}
		if _, isSeen := seenPartIDs[part.ID]; isSeen {
			ignoredPartCount++
			continue
		}
		seenPartIDs[part.ID] = struct{}{}
		if len(equippedParts) >= maximumGameplayFunctionalItemCount {
			ignoredPartCount++
			continue
		}
		equippedParts = append(equippedParts, part)
	}
	return equippedParts, ignoredPartCount
}

// gameplayCreatureStats rebuilds mission core stats from immutable template
// values and the equipped functional-item vector. The editor snapshot remains
// a compatibility fallback, but it is not authoritative for gameplay because
// it can be stale when a mission is entered immediately after an equipment
// change.
func gameplayCreatureStats(
	creature *sporenet.Creature, partAttributes [partAttributeCount]float32,
	unlockRanks ...uint32,
) []sporenet.Stat {
	unlockRank := uint32(0)
	if len(unlockRanks) > 0 {
		unlockRank = unlockRanks[0]
	}
	return gameplayCreatureStatsForMatch(creature, partAttributes, unlockRank, false, nil)
}

func gameplayCreatureStatsForMatch(
	creature *sporenet.Creature, partAttributes [partAttributeCount]float32, unlockRank uint32, isArena bool, sidekick *heroStatSidekick,
) []sporenet.Stat {
	if creature == nil {
		return nil
	}
	if creature.Template == nil || len(creature.Template.Stats) == 0 {
		stats := cappedHeroStats(creature.Stats, creature.Template, unlockRank)
		if isArena {
			for index := range stats {
				stat := &stats[index]
				base := limitArenaHeroStat(float32(stat.Maximum), creature.Template, stat.Name)
				total := limitArenaHeroStat(float32(stat.Maximum)+float32(stat.Current), creature.Template, stat.Name)
				stat.Maximum = uint32(base)
				stat.Current = uint32(max(float32(0), total-base))
			}
		}
		return stats
	}
	// Native 103 derives secondary attributes from the capped core attributes,
	// so excess equipment strength must not still grant uncapped health.
	for _, stat := range creature.Template.Stats {
		attributeIndex, isFound := gameplayCorePartAttribute(stat.Name)
		if !isFound || attributeIndex > 2 {
			continue
		}
		base := float32(stat.Maximum)
		amount := limitHeroStat(base+partAttributes[attributeIndex], creature.Template, stat.Name, unlockRank)
		if isArena && attributeIndex <= 2 {
			amount = limitArenaHeroStat(amount, creature.Template, stat.Name)
		}
		partAttributes[attributeIndex] = amount - base
	}
	// Native 103 sub_9E2580 derives health, energy,
	// defenses and critical rating from core attributes. MagicNumbers supplies
	// coefficients 5/6/4/6/1 at offsets 12/16/20/24/28. Template stats already
	// include base attributes, so convert only equipment deltas here.
	partAttributes[4] += partAttributes[0] * 5
	partAttributes[5] += partAttributes[2]
	partAttributes[7] += partAttributes[1] * 6
	partAttributes[9] += partAttributes[2] * 6
	partAttributes[10] += partAttributes[1] * 4
	stats := append([]sporenet.Stat(nil), creature.Template.Stats...)
	for index := range stats {
		attributeIndex, isFound := gameplayCorePartAttribute(stats[index].Name)
		if !isFound {
			continue
		}
		maximum := limitHeroStat(float32(stats[index].Maximum)+partAttributes[attributeIndex], creature.Template, stats[index].Name, unlockRank)
		if isArena {
			maximum = limitArenaHeroStat(maximum, creature.Template, stats[index].Name)
		}
		if sidekick != nil {
			maximum = scaleSidekickStat(float32(stats[index].Maximum), maximum, sidekick.ratio)
			sidekick.attributes[attributeIndex] = maximum
		}
		stats[index].Maximum = uint32(maximum)
		// The legacy Stat field names describe neither health nor resources:
		// build 103 serializes this pair as base plus bonus. This total already
		// includes equipment, so repeating it as the bonus doubles profiles.
		stats[index].Current = 0
	}
	return stats
}

func gameplayCorePartAttribute(name string) (int, bool) {
	switch name {
	case "STR":
		return 0, true
	case "DEX":
		return 1, true
	case "MIND":
		return 2, true
	case "HLTH":
		return 4, true
	case "MANA":
		return 5, true
	case "PDEF":
		return 7, true
	case "EDEF":
		return 9, true
	case "CRTR":
		return 10, true
	default:
		return 0, false
	}
}

func applyPassiveProperties(selected *GameplayCreature, properties []sporenet.AbilityProperty) {
	if selected == nil {
		return
	}
	for _, property := range properties {
		if property.AuthoredMinimum != property.AuthoredMaximum {
			continue
		}
		amount := float32(property.AuthoredMinimum)
		switch property.SourceName {
		case "criticalDamageIncrease":
			selected.CriticalDamageIncrease += amount
		case "physicalDamageReduction", "physicalDamageReductionPercent":
			if property.SourceTableName == "nModifier_CrushingDread" ||
				property.SourceTableName == "nModifier_ThornBark" {
				selected.PhysicalDamageReduction += amount
			}
		case "energyDamageReduction", "energyDamageReductionPercent":
			selected.EnergyDamageReduction += amount
		case "damageReflectionPercent":
			selected.DamageReflection += amount
		case "dotDamageIncrease":
			selected.DamageProfile.DamageOverTimeIncrease += amount
			selected.HealingProfile.HealingOverTimeIncrease += amount
		case "damageIncrease":
			if property.SourceTableName == "nModifier_GravityTempest_Passive" {
				selected.DamageProfile.ProjectileDamage += amount
			}
		case "speedIncrease":
			if property.SourceTableName == "nModifier_GravityTempest_Passive" {
				selected.TimingProfile.ProjectileSpeedIncrease += amount
			}
		case "auraRadius":
			selected.PassiveAuraRadius = max(selected.PassiveAuraRadius, amount)
		case "damageBonusPerSoul":
			selected.PassiveKillDamageIncrease = amount
		case "percentOfDefense":
			if property.SourceTableName == "nModifier_BinarySentinel_Passive" {
				selected.DamageProfile.PhysicalDefenseDamageBoost += amount
			}
		case "maxSlots":
			if amount > 0 && amount == float32(uint32(amount)) {
				selected.PassiveMaximumStack = uint32(amount)
			}
		case "soulsPerKill":
			if amount > 0 && amount == float32(uint32(amount)) {
				selected.PassiveStackPerKill = uint32(amount)
			}
		}
	}
}

func applyRecoveredPassiveProperties(selected *GameplayCreature) {
	if selected == nil {
		return
	}
	switch selected.PassiveAbility {
	case util.HashID("CrushingDread"):
		selected.PassiveAuraRadius = max(selected.PassiveAuraRadius, 12)
		selected.PhysicalDamageReduction = max(selected.PhysicalDamageReduction, 0.15)
		selected.EnergyDamageReduction = max(selected.EnergyDamageReduction, 0.15)
	case util.HashID("RampantGrowth"):
		selected.DamageProfile.DamageOverTimeIncrease = max(selected.DamageProfile.DamageOverTimeIncrease, 0.25)
		selected.HealingProfile.HealingOverTimeIncrease = max(selected.HealingProfile.HealingOverTimeIncrease, 0.25)
	case util.HashID("GravityTempestPassive"):
		selected.TimingProfile.ProjectileSpeedIncrease = max(selected.TimingProfile.ProjectileSpeedIncrease, 0.25)
		selected.DamageProfile.ProjectileDamage = max(selected.DamageProfile.ProjectileDamage, 0.10)
	case util.HashID("SoulRavagerPassive"):
		selected.PassiveKillDamageIncrease = max(selected.PassiveKillDamageIncrease, 0.05)
		selected.PassiveMaximumStack = max(selected.PassiveMaximumStack, 5)
		selected.PassiveStackPerKill = max(selected.PassiveStackPerKill, 1)
	case util.HashID("BinarySentinelPassive"):
		selected.DamageProfile.PhysicalDefenseDamageBoost = max(selected.DamageProfile.PhysicalDefenseDamageBoost, 0.01)
	case util.HashID("LightningTempest_Passive"):
		selected.PassiveAuraRadius = max(selected.PassiveAuraRadius, 30)
	case util.HashID("VoodooTempestPassive"):
		selected.PassiveAuraRadius = max(selected.PassiveAuraRadius, 8)
	case util.HashID("TimeRavagerPassiveModifier"):
		selected.TimingProfile.AttackSpeed += 0.10
		selected.PassiveAuraRadius = max(selected.PassiveAuraRadius, 12)
	case util.HashID("LightspeedTempestPassive"):
		selected.PassiveHealthAttackMax = 0.20
		selected.PassiveHealthMovementMax = 0.25
	case util.HashID("QuantumPositioning"):
		// Rank one applies a 100-percent Physical Defense change. The separate
		// Energy Defense change is gated by overdrive in the authored modifier.
		selected.PhysicalDefense *= 2
	case util.HashID("ShadowRavagerPassive"):
		selected.PassiveBehindDamage = 0.25
	}
}

// MarkTutorialComplete authorizes and records the gameplay-side completion
// boundary without mutating the persistent account.
func (o *GameplayJoin) MarkTutorialComplete(ctx context.Context, userID int64, gameID uint32) error {
	if ctx == nil {
		return errors.New("tutorial completion: nil context")
	}
	err := ctx.Err()
	if err != nil {
		return fmt.Errorf("completionContext: %w", err)
	}
	user := o.userFinder.UserByID(userID)
	if user == nil {
		return fmt.Errorf("completionUser: %w", ErrGameplayUserNotFound)
	}
	instance := o.gameManager.Game(gameID)
	if instance == nil {
		return fmt.Errorf("completionGame: %w", ErrGameplayGameNotFound)
	}
	if instance.Info.Mode != ModeTutorial || instance.Info.Level != TutorialLevel {
		return errors.New("completionGame: not tutorial")
	}
	if !instance.MarkTutorialComplete(userID) {
		return fmt.Errorf("completionPlayer: %w", ErrGameplaySlotNotFound)
	}
	return nil
}

// RollbackTutorialComplete releases the gameplay marker when the server could
// not publish the terminal director transition.
func (o *GameplayJoin) RollbackTutorialComplete(ctx context.Context, userID int64, gameID uint32) error {
	if ctx == nil {
		return errors.New("tutorial rollback: nil context")
	}
	err := ctx.Err()
	if err != nil {
		return fmt.Errorf("rollbackContext: %w", err)
	}
	user := o.userFinder.UserByID(userID)
	if user == nil {
		return fmt.Errorf("rollbackUser: %w", ErrGameplayUserNotFound)
	}
	instance := o.gameManager.Game(gameID)
	if instance == nil {
		return fmt.Errorf("rollbackGame: %w", ErrGameplayGameNotFound)
	}
	if !instance.RollbackTutorialComplete(userID) {
		return fmt.Errorf("rollbackPlayer: %w", ErrGameplaySlotNotFound)
	}
	return nil
}

// EndTutorial starts the client's normal post-game leave exchange. Keep the
// membership until RemovePlayer so its response can notify the departing user.
func (o *GameplayJoin) EndTutorial(ctx context.Context, userID int64, gameID uint32) error {
	if ctx == nil {
		return errors.New("tutorial end: nil context")
	}
	err := ctx.Err()
	if err != nil {
		return fmt.Errorf("endContext: %w", err)
	}
	if o == nil || o.userFinder == nil || o.gameManager == nil || gameID == 0 {
		return errors.New("tutorial end unavailable")
	}
	user := o.userFinder.UserByID(userID)
	if user == nil {
		return fmt.Errorf("endUser: %w", ErrGameplayUserNotFound)
	}
	if user.CurrentGameID() != gameID {
		return errors.New("endMembership: current game changed")
	}
	instance := o.gameManager.Game(gameID)
	if instance == nil {
		return fmt.Errorf("endGame: %w", ErrGameplayGameNotFound)
	}
	if instance.Info.Mode != ModeTutorial || !IsTutorialLevel(instance.Info.Level) {
		return errors.New("endMode: not tutorial")
	}
	if !instance.IsTutorialComplete(userID) {
		return errors.New("endPlayer: tutorial incomplete")
	}
	if o.tutorialEndPublisher == nil {
		return errors.New("tutorial end publisher unavailable")
	}
	err = o.tutorialEndPublisher.PublishTutorialEnd(ctx, userID, gameID)
	if err != nil {
		return fmt.Errorf("tutorialEndPublish: %w", err)
	}
	instance.SetState(StatePostGame)
	return nil
}

// ConsumeEffectPreview authorizes and consumes a chat-requested presentation
// asset for the active gameplay member.
func (o *GameplayJoin) ConsumeEffectPreview(
	ctx context.Context, userID int64, gameID uint32,
) (EffectPreview, bool, error) {
	if ctx == nil {
		return EffectPreview{}, false, errors.New("effect preview: nil context")
	}
	err := ctx.Err()
	if err != nil {
		return EffectPreview{}, false, fmt.Errorf("effectContext: %w", err)
	}
	user := o.userFinder.UserByID(userID)
	if user == nil {
		return EffectPreview{}, false, fmt.Errorf("effectUser: %w", ErrGameplayUserNotFound)
	}
	instance := o.gameManager.Game(gameID)
	if instance == nil {
		return EffectPreview{}, false, fmt.Errorf("effectGame: %w", ErrGameplayGameNotFound)
	}
	preview, isFound := instance.ConsumeEffectPreview(userID)
	return preview, isFound, nil
}

// ConsumePlayerResourceCommand authorizes and consumes one developer resource mutation.
func (o *GameplayJoin) ConsumePlayerResourceCommand(
	ctx context.Context, userID int64, gameID uint32,
) (PlayerResourceCommand, bool, error) {
	if ctx == nil {
		return PlayerResourceCommand{}, false, errors.New("player resource: nil context")
	}
	err := ctx.Err()
	if err != nil {
		return PlayerResourceCommand{}, false, fmt.Errorf("resourceContext: %w", err)
	}
	user := o.userFinder.UserByID(userID)
	if user == nil {
		return PlayerResourceCommand{}, false, fmt.Errorf("resourceUser: %w", ErrGameplayUserNotFound)
	}
	instance := o.gameManager.Game(gameID)
	if instance == nil {
		return PlayerResourceCommand{}, false, fmt.Errorf("resourceGame: %w", ErrGameplayGameNotFound)
	}
	command, isFound := instance.ConsumePlayerResourceCommand(userID)
	return command, isFound, nil
}

// ConsumePlayerEventCommand authorizes and consumes one allowlisted developer event.
func (o *GameplayJoin) ConsumePlayerEventCommand(
	ctx context.Context, userID int64, gameID uint32, isScheduleAvailable bool,
) (PlayerEventCommand, bool, error) {
	if ctx == nil {
		return PlayerEventCommand{}, false, errors.New("player event: nil context")
	}
	err := ctx.Err()
	if err != nil {
		return PlayerEventCommand{}, false, fmt.Errorf("eventContext: %w", err)
	}
	user := o.userFinder.UserByID(userID)
	if user == nil {
		return PlayerEventCommand{}, false, fmt.Errorf("eventUser: %w", ErrGameplayUserNotFound)
	}
	instance := o.gameManager.Game(gameID)
	if instance == nil {
		return PlayerEventCommand{}, false, fmt.Errorf("eventGame: %w", ErrGameplayGameNotFound)
	}
	command, isFound := instance.ConsumePlayerEventCommand(userID, isScheduleAvailable)
	return command, isFound, nil
}

// ConsumePlayerLevelUpdate authorizes and consumes a live progression reflection.
func (o *GameplayJoin) ConsumePlayerLevelUpdate(
	ctx context.Context, userID int64, gameID uint32,
) (PlayerLevelUpdate, bool, error) {
	if ctx == nil {
		return PlayerLevelUpdate{}, false, errors.New("player level update: nil context")
	}
	err := ctx.Err()
	if err != nil {
		return PlayerLevelUpdate{}, false, fmt.Errorf("levelContext: %w", err)
	}
	user := o.userFinder.UserByID(userID)
	if user == nil {
		return PlayerLevelUpdate{}, false, fmt.Errorf("levelUser: %w", ErrGameplayUserNotFound)
	}
	instance := o.gameManager.Game(gameID)
	if instance == nil {
		return PlayerLevelUpdate{}, false, fmt.Errorf("levelGame: %w", ErrGameplayGameNotFound)
	}
	update, isFound := instance.ConsumePlayerLevelUpdate(userID)
	return update, isFound, nil
}

// RequestPlayerLevelUpdate queues one authorized live progression reflection
// for a member of the active game instance.
func (o *GameplayJoin) RequestPlayerLevelUpdate(
	userID int64, gameID uint32, update PlayerLevelUpdate,
) bool {
	if o == nil || userID <= 0 || gameID == 0 || update.Level == 0 {
		return false
	}
	instance := o.gameManager.Game(gameID)
	if instance == nil {
		return false
	}
	return instance.RequestPlayerLevelUpdate(userID, update)
}

// ConsumePlayerDNAUpdate authorizes and consumes a live currency reflection.
func (o *GameplayJoin) ConsumePlayerDNAUpdate(
	ctx context.Context, userID int64, gameID uint32,
) (PlayerDNAUpdate, bool, error) {
	if ctx == nil {
		return PlayerDNAUpdate{}, false, errors.New("player DNA update: nil context")
	}
	err := ctx.Err()
	if err != nil {
		return PlayerDNAUpdate{}, false, fmt.Errorf("dnaContext: %w", err)
	}
	user := o.userFinder.UserByID(userID)
	if user == nil {
		return PlayerDNAUpdate{}, false, fmt.Errorf("dnaUser: %w", ErrGameplayUserNotFound)
	}
	instance := o.gameManager.Game(gameID)
	if instance == nil {
		return PlayerDNAUpdate{}, false, fmt.Errorf("dnaGame: %w", ErrGameplayGameNotFound)
	}
	update, isFound := instance.ConsumePlayerDNAUpdate(userID)
	return update, isFound, nil
}

// ConsumeItemPresentation authorizes and consumes a live persisted-item presentation.
func (o *GameplayJoin) ConsumeItemPresentation(
	ctx context.Context, userID int64, gameID uint32,
) (sporenet.Part, bool, error) {
	if ctx == nil {
		return sporenet.Part{}, false, errors.New("item presentation: nil context")
	}
	err := ctx.Err()
	if err != nil {
		return sporenet.Part{}, false, fmt.Errorf("itemContext: %w", err)
	}
	user := o.userFinder.UserByID(userID)
	if user == nil {
		return sporenet.Part{}, false, fmt.Errorf("itemUser: %w", ErrGameplayUserNotFound)
	}
	instance := o.gameManager.Game(gameID)
	if instance == nil {
		return sporenet.Part{}, false, fmt.Errorf("itemGame: %w", ErrGameplayGameNotFound)
	}
	part, isFound := instance.ConsumeItemPresentation(userID)
	return part, isFound, nil
}
