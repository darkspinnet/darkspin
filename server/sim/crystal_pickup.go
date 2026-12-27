package sim

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

const CrystalSlotCount = 9

// IsCrystalSlotAvailable preserves the authored grid identity. Tutorial
// admission is a separate gate; the first three indices are always available.
func IsCrystalSlotAvailable(index, slotCount int) bool {
	switch index {
	case 0, 1, 2:
		return true
	case 3:
		return slotCount >= 4
	case 4:
		return slotCount >= 6
	case 5:
		return slotCount >= 7
	case 6:
		return slotCount >= 5
	case 7:
		return slotCount >= 8
	case 8:
		return slotCount >= 9
	default:
		return false
	}
}

const crystalPickupRange = float32(2)
const crystalPickupReleaseDelay = time.Second
const crystalFullEventID uint32 = 0x6ea4091e
const crystalLinkBonus = float32(0.5)

var crystalLines = [8][3]int{
	{0, 1, 2}, {3, 4, 5}, {6, 7, 8},
	{0, 3, 6}, {1, 4, 7}, {2, 5, 8},
	{0, 4, 8}, {2, 4, 6},
}

type CrystalPickupAdmission uint8

const (
	CrystalPickupRejected CrystalPickupAdmission = iota
	CrystalPickupPursuit
	CrystalPickupAccepted
)

type CrystalPickupCommand struct {
	PlayerRole         Role
	PlayerIndex        uint8
	AgentRole          Role
	TargetRole         Role
	RangeDistance      float32
	IsAgentOwned       bool
	IsTargetLive       bool
	IsTargetPhaseOwned bool
	IsLootDataPresent  bool
	IsAbleToHit        bool
	SlotCount          int
	IsDiagonalUnlocked bool
}

type CrystalPickupToken struct {
	PlayerRole         Role
	PlayerIndex        uint8
	AgentRole          Role
	TargetRole         Role
	ReleaseAt          time.Duration
	SlotCount          int
	IsDiagonalUnlocked bool
}

type CrystalPickupAdmissionResult struct {
	Kind  CrystalPickupAdmission
	Token CrystalPickupToken
}

func AdmitCrystalPickup(
	now time.Duration, command CrystalPickupCommand,
) (CrystalPickupAdmissionResult, error) {
	if now < 0 || command.PlayerRole == "" || command.AgentRole == "" || command.TargetRole == "" ||
		math.IsNaN(float64(command.RangeDistance)) || math.IsInf(float64(command.RangeDistance), 0) ||
		command.RangeDistance < 0 {
		return CrystalPickupAdmissionResult{}, errors.New("invalid crystal pickup command")
	}
	if command.PlayerIndex >= 8 {
		return CrystalPickupAdmissionResult{}, fmt.Errorf("playerIndex: %d", command.PlayerIndex)
	}
	if command.SlotCount < 1 || command.SlotCount > CrystalSlotCount {
		return CrystalPickupAdmissionResult{}, fmt.Errorf("slotCount: %d", command.SlotCount)
	}
	if !command.IsAgentOwned || !command.IsTargetLive || !command.IsTargetPhaseOwned ||
		!command.IsLootDataPresent || !command.IsAbleToHit {
		return CrystalPickupAdmissionResult{Kind: CrystalPickupRejected}, nil
	}
	if command.RangeDistance > crystalPickupRange {
		return CrystalPickupAdmissionResult{Kind: CrystalPickupPursuit}, nil
	}
	return CrystalPickupAdmissionResult{
		Kind: CrystalPickupAccepted,
		Token: CrystalPickupToken{
			PlayerRole: command.PlayerRole, PlayerIndex: command.PlayerIndex,
			AgentRole: command.AgentRole, TargetRole: command.TargetRole,
			ReleaseAt:          now + crystalPickupReleaseDelay,
			SlotCount:          command.SlotCount,
			IsDiagonalUnlocked: command.IsDiagonalUnlocked,
		},
	}, nil
}

type CrystalSlot struct {
	IsOccupied   bool
	NounName     string
	NounAsset    uint32
	CrystalType  int32
	CrystalLevel int32
	Rarity       int32
}

type CrystalInventory struct {
	Slots              [CrystalSlotCount]CrystalSlot
	IsDiagonalUnlocked bool
}

type CrystalLinks struct {
	AreLinesActive [len(crystalLines)]bool
	LinkCounts     [CrystalSlotCount]int
}

type CrystalPickupObject struct {
	Role              Role
	NounName          string
	NounAsset         uint32
	CrystalType       int32
	CrystalLevel      int32
	Rarity            int32
	Position          Position
	LobEnd            time.Duration
	IsLive            bool
	IsPhaseOwned      bool
	IsLootDataPresent bool
}

type CrystalCollectionActionKind string

const (
	CrystalSlotAssigned      CrystalCollectionActionKind = "slot_assigned"
	CrystalPickupDeleted     CrystalCollectionActionKind = "pickup_deleted"
	CrystalAcquiredPublished CrystalCollectionActionKind = "acquired_published"
	CrystalBonusRecomputed   CrystalCollectionActionKind = "bonus_recomputed"
	CrystalFullPublished     CrystalCollectionActionKind = "full_published"
	CrystalPickupRelaunched  CrystalCollectionActionKind = "pickup_relaunched"
)

type CrystalCollectionAction struct {
	Kind           CrystalCollectionActionKind
	Slot           int32
	Role           Role
	NounName       string
	NounAsset      uint32
	CrystalType    int32
	CrystalLevel   int32
	ClientEventID  uint32
	PlayerSelector uint8
	Lob            CrystalLob
}

type CrystalCollectionResult struct {
	Actions []CrystalCollectionAction
}

func (e *CrystalInventory) ReleasePickup(
	now time.Duration, token CrystalPickupToken, pickup *CrystalPickupObject,
) (CrystalCollectionResult, error) {
	if e == nil || now < token.ReleaseAt || token.PlayerRole == "" || token.AgentRole == "" ||
		token.TargetRole == "" || token.PlayerIndex >= 8 {
		return CrystalCollectionResult{}, errors.New("invalid crystal pickup release")
	}
	if pickup == nil || !pickup.IsLive || pickup.Role != token.TargetRole {
		return CrystalCollectionResult{}, nil
	}
	if !pickup.IsPhaseOwned || !pickup.IsLootDataPresent || pickup.NounAsset == 0 ||
		!isFinitePosition(pickup.Position) {
		return CrystalCollectionResult{}, errors.New("invalid crystal pickup object")
	}
	e.IsDiagonalUnlocked = token.IsDiagonalUnlocked
	for index := range e.Slots {
		if !IsCrystalSlotAvailable(index, token.SlotCount) || e.Slots[index].IsOccupied {
			continue
		}
		e.Slots[index] = CrystalSlot{
			IsOccupied: true, NounName: pickup.NounName,
			NounAsset: pickup.NounAsset, CrystalType: pickup.CrystalType,
			CrystalLevel: pickup.CrystalLevel, Rarity: pickup.Rarity,
		}
		return CrystalCollectionResult{Actions: []CrystalCollectionAction{
			{Kind: CrystalSlotAssigned, Slot: int32(index), NounName: pickup.NounName,
				NounAsset:   pickup.NounAsset,
				CrystalType: pickup.CrystalType, CrystalLevel: pickup.CrystalLevel},
			{Kind: CrystalPickupDeleted, Role: pickup.Role},
			{Kind: CrystalAcquiredPublished, Slot: int32(index), NounName: pickup.NounName,
				NounAsset:   pickup.NounAsset,
				CrystalType: pickup.CrystalType, CrystalLevel: pickup.CrystalLevel},
			{Kind: CrystalBonusRecomputed},
		}}, nil
	}
	action := make([]CrystalCollectionAction, 0, 2)
	if now >= pickup.LobEnd {
		lob := CrystalLob{
			StartTime: now, Duration: 500 * time.Millisecond, Height: 3,
			PlaneDirectionVelocity: 2, UpLinearParameter: 12, UpQuadraticParameter: -12,
			IsGroundCollisionOnly: true,
		}
		pickup.LobEnd = now + lob.Duration
		action = append(action, CrystalCollectionAction{
			Kind: CrystalPickupRelaunched, Role: pickup.Role, Lob: lob,
		})
	}
	action = append(action, CrystalCollectionAction{
		Kind: CrystalFullPublished, ClientEventID: crystalFullEventID,
		PlayerSelector: ^uint8(1 << token.PlayerIndex),
	})
	return CrystalCollectionResult{Actions: action}, nil
}

// Move swaps an occupied catalyst into one of the player's unlocked slots.
func (e *CrystalInventory) Move(source int, destination int, slotCount int) bool {
	if e == nil || slotCount < 1 || slotCount > len(e.Slots) ||
		!IsCrystalSlotAvailable(source, slotCount) ||
		!IsCrystalSlotAvailable(destination, slotCount) || !e.Slots[source].IsOccupied {
		return false
	}
	e.Slots[source], e.Slots[destination] = e.Slots[destination], e.Slots[source]
	return true
}

// Remove releases one catalyst from an unlocked slot for a world drop.
func (e *CrystalInventory) Remove(source int, slotCount int) (CrystalSlot, bool) {
	if e == nil || slotCount < 1 || slotCount > len(e.Slots) ||
		!IsCrystalSlotAvailable(source, slotCount) || !e.Slots[source].IsOccupied {
		return CrystalSlot{}, false
	}
	slot := e.Slots[source]
	e.Slots[source] = CrystalSlot{}
	return slot, true
}

// Restore puts a catalyst back if world-drop publication cannot commit.
func (i *CrystalInventory) Restore(slotIndex int, slot CrystalSlot) bool {
	if i == nil || slotIndex < 0 || slotIndex >= len(i.Slots) ||
		i.Slots[slotIndex].IsOccupied || !slot.IsOccupied {
		return false
	}
	i.Slots[slotIndex] = slot
	return true
}

// Links derives the eight replicated line flags and each slot's overlapping
// link count from one authoritative grid calculation.
func (e CrystalInventory) Links() CrystalLinks {
	links := CrystalLinks{}
	lineCount := 6
	if e.IsDiagonalUnlocked {
		lineCount = len(crystalLines)
	}
	for lineIndex := 0; lineIndex < lineCount; lineIndex++ {
		line := crystalLines[lineIndex]
		if !crystalRowMatches(e.Slots[line[0]], e.Slots[line[1]], e.Slots[line[2]]) {
			continue
		}
		links.AreLinesActive[lineIndex] = true
		for _, slotIndex := range line {
			links.LinkCounts[slotIndex]++
		}
	}
	return links
}

// Attributes derives server-owned catalyst contributions and matching-line
// bonuses using the build-103 item attribute indices consumed by gameplay.
func (e CrystalInventory) Attributes() map[int]float32 {
	links := e.Links()
	attributes := make(map[int]float32)
	for index, slot := range e.Slots {
		if !slot.IsOccupied {
			continue
		}
		if slot.CrystalType >= 15 && slot.CrystalType <= 18 {
			// Build 103 chunk 774 grants one additional immunity per rarity, without link scaling.
			immunities := [...][3]int{{80, 81, 79}, {75, 77, 78}, {83, 82, 84}, {73, 76, 61}}
			for _, attribute := range immunities[slot.CrystalType-15][:1+min(max(slot.Rarity, 0), 2)] {
				attributes[attribute]++
			}
			continue
		}
		attributeIndex, amount, isAuthored := authoredCrystalAttribute(slot)
		if !isAuthored {
			continue
		}
		amount *= 1 + crystalLinkBonus*float32(links.LinkCounts[index])
		attributes[attributeIndex] += amount
	}
	return attributes
}

// ThornsDamages returns the independent TookDamage hits of the active Thorns
// catalysts. Build 103 Modifiers/0x547C6FFA.lua floors before the link bonus.
func (e CrystalInventory) ThornsDamages() []float32 {
	var damages []float32
	links := e.Links()
	for index, slot := range e.Slots {
		if !slot.IsOccupied || slot.CrystalType != 34 {
			continue
		}
		rarity := min(max(slot.Rarity, int32(0)), int32(2))
		divisor := [...]float32{21, 10.5, 7}[rarity]
		damage := scaledCrystalAmount(slot.CrystalLevel, divisor) * (1 + crystalLinkBonus*float32(links.LinkCounts[index]))
		if damage > 0 {
			damages = append(damages, damage)
		}
	}
	return damages
}

// Authored catalyst modifiers use flat amounts or divide GetCrystalPoints by
// a rarity coefficient before the matching-line bonus is applied.
func authoredCrystalAttribute(slot CrystalSlot) (int, float32, bool) {
	rarity := min(max(slot.Rarity, int32(0)), int32(2))
	switch slot.CrystalType {
	case 0:
		return 37, [...]float32{0.06, 0.12, 0.18}[rarity], true
	case 1:
		return 23, [...]float32{0.05, 0.075, 0.10}[rarity], true
	case 2:
		return 50, [...]float32{0.1, 0.2, 0.4}[rarity], true
	case 3:
		return 93, [...]float32{0.10, 0.20, 0.30}[rarity], true
	case 4:
		return 24, [...]float32{0.05, 0.10, 0.15}[rarity], true
	case 5:
		return 10, scaledCrystalAmount(slot.CrystalLevel, [...]float32{1.1, 0.55, 0.367}[rarity]), true
	case 6:
		return 13, [...]float32{0.04, 0.08, 0.12}[rarity], true
	case 7:
		return 13, crystalAuraAmount(rarity), true
	case 8:
		return 51, crystalPoints(slot.CrystalLevel) / [...]float32{250, 125, 62.5}[rarity], true
	case 9:
		return 53, [...]float32{0.1, 0.2, 0.4}[rarity], true
	case 10:
		return 7, scaledCrystalAmount(slot.CrystalLevel, [...]float32{10, 5, 2.5}[rarity]), true
	case 11:
		return 9, scaledCrystalAmount(slot.CrystalLevel, [...]float32{0.8, 0.4, 0.267}[rarity]), true
	case 12:
		return 1, scaledCrystalAmount(slot.CrystalLevel, [...]float32{10, 6.67, 5}[rarity]), true
	case 13:
		return 7, scaledCrystalAmount(slot.CrystalLevel, [...]float32{0.6, 0.3, 0.2}[rarity]), true
	case 14:
		return 4, scaledCrystalAmount(slot.CrystalLevel, [...]float32{1.25, 0.67, 0.42}[rarity]), true
	case 19:
		return 37, [...]float32{0.02, 0.04, 0.08}[rarity], true
	case 20:
		return 35, [...]float32{0.02, 0.03, 0.04}[rarity], true
	case 21:
		return 5, scaledCrystalAmount(slot.CrystalLevel, [...]float32{3, 1.5, 1}[rarity]), true
	case 23:
		// Build 103 ManaLeechCrystal (chunk 435) contributes ManaSteal.
		return 52, [...]float32{0.01, 0.015, 0.02}[rarity], true
	case 24:
		return 2, scaledCrystalAmount(slot.CrystalLevel, [...]float32{10, 6.67, 5}[rarity]), true
	case 25:
		// The ordinary epic noun is authored with AttackSpeedCrystalEpic.
		if strings.EqualFold(slot.NounName, "crystal_movespeed_epic.noun") {
			return 23, 0.10, true
		}
		return 48, [...]float32{0.04, 0.06, 0.08}[rarity], true
	case 26:
		return 68, [...]float32{0.10, 0.15, 0.20}[rarity], true
	case 27:
		return 69, [...]float32{0.10, 0.15, 0.20}[rarity], true
	case 28:
		return 63, [...]float32{0.1, 0.2, 0.4}[rarity], true
	case 29:
		return 64, [...]float32{0.1, 0.2, 0.4}[rarity], true
	case 30:
		return 26, [...]float32{0.15, 0.30, 0.45}[rarity], true
	case 31:
		return 67, [...]float32{0.1, 0.2, 0.4}[rarity], true
	case 32:
		return 0, scaledCrystalAmount(slot.CrystalLevel, [...]float32{10, 6.67, 5}[rarity]), true
	case 33:
		return 72, [...]float32{0.10, 0.20, 0.30}[rarity], true
	default:
		return 0, 0, false
	}
}

func crystalPoints(level int32) float32 {
	// Build 103 Lua stores the result of each arithmetic opcode as float32.
	power := float32(math.Pow(float64(float32(1.0333)), float64(level)))
	return 25 * power
}

func scaledCrystalAmount(level int32, divisor float32) float32 {
	amount := crystalPoints(level) / divisor
	return float32(math.Floor(float64(amount)))
}

func crystalRowMatches(first CrystalSlot, second CrystalSlot, third CrystalSlot) bool {
	if !first.IsOccupied || !second.IsOccupied || !third.IsOccupied {
		return false
	}
	for color := int32(0); color <= 4; color++ {
		if color == 1 {
			continue
		}
		if crystalMatchesColor(first, color) && crystalMatchesColor(second, color) &&
			crystalMatchesColor(third, color) {
			return true
		}
	}
	return false
}

func crystalMatchesColor(slot CrystalSlot, color int32) bool {
	isPrismatic := strings.HasPrefix(strings.ToLower(slot.NounName), "crystal_wild_")
	return isPrismatic || CrystalColorForType(slot.CrystalType) == color
}

// CrystalColorForType maps the server-owned stat identity to the five-way
// catalyst color consumed by build 103's crystal HUD packet.
func CrystalColorForType(crystalType int32) int32 {
	switch crystalType {
	case 0, 1, 5, 6, 7, 9, 19, 21, 30:
		return 3
	case 2, 8, 12, 24, 28, 29, 32:
		return 2
	case 3, 10, 11, 13, 14, 15, 16, 17, 18, 22, 33, 34:
		return 0
	default:
		return 4
	}
}

// CrystalColorForNoun preserves the prismatic class authored by wild nouns;
// ordinary nouns use the color associated with their stat identity.
func CrystalColorForNoun(nounName string, crystalType int32) int32 {
	name := strings.ToLower(strings.TrimSpace(nounName))
	if strings.HasPrefix(name, "crystal_wild_") {
		return 1
	}
	return CrystalColorForType(crystalType)
}

// DamageAuraBonus sums the provider's linked Damage Aura catalysts (build 103 chunk 550).
func (e CrystalInventory) DamageAuraBonus() float32 {
	var amount float32
	links := e.Links()
	for index, slot := range e.Slots {
		if !slot.IsOccupied || slot.CrystalType != 7 {
			continue
		}
		amount += crystalAuraAmount(slot.Rarity) * (1 + crystalLinkBonus*float32(links.LinkCounts[index]))
	}
	return amount
}

func crystalAuraAmount(rarity int32) float32 {
	return [...]float32{0.01, 0.02, 0.04}[min(max(rarity, 0), 2)]
}
