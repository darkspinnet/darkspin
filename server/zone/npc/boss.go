package npc

import (
	"math"
	"strings"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/util"
)

const (
	EliteModifierName     = "EliteModifier"
	CaptainModifierName   = "CaptainModifier"
	EliteModifierDuration = 1_000_000 * time.Second
	eliteMinionNPCType    = uint32(0)
	// Chunk 802's CaptainModifier adds 4 minus the lieutenant elite HP bonus.
	// Both MaxHealth percentage modifiers add against the same base HP.
	captainHealthBonus = float32(4 - 0.75)
)

type EliteBonus struct {
	Health    float32
	Damage    float32
	BodyScale float32
}

func (e SpawnPlan) bossPassiveName() string {
	graph := e.NPCProfile.AIGraph
	if graph == nil || !graph.IsResolved || graph.PassiveAbility == nil {
		return ""
	}
	return strings.TrimSuffix(strings.ToLower(*graph.PassiveAbility), ".ability")
}

// Build 103's Scaldron passives grant displacement and banish immunity
// without StandardBossSetup's duration reduction or stealth detection.
func (e SpawnPlan) HasBossControlImmunity() bool {
	switch e.bossPassiveName() {
	case "scaldronboss_aipassive", "scaldronboss_aipassivestage2":
		return true
	}
	return hasStandardBossSetup(e)
}

func (e SpawnPlan) HasReducedControlDuration() bool {
	return e.IsCaptain || hasStandardBossSetup(e)
}

func hasStandardBossSetup(plan SpawnPlan) bool {
	switch plan.bossPassiveName() {
	case "citadelbosspassive", "cryosbosspassive", "shadowbosspassive", "verdanthbosspassive", "zelembosspassive":
		return true
	}
	return false
}

func (e Snapshot) CanDetectStealth() bool {
	// Build 103 ends BossStealthDetect on first aggro, even if the threat list later clears.
	return !e.IsInitialAggroSet && e.IsPublished && !e.IsDefeated && !e.IsBirthPending && e.HitPoint > 0 &&
		hasStandardBossSetup(e.Plan)
}

func (e *Session) CanDetectStealth(objectID uint32) bool {
	if e == nil || objectID == 0 {
		return false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.npcs[objectID].CanDetectStealth()
}

// EliteBonusForType matches indexed Lua chunk 650's GetNPCType(Minion) branch.
// NPC type, rather than spawn-pool membership or NPC rank, selects the bonuses.
func EliteBonusForType(npcType uint32) EliteBonus {
	if npcType == eliteMinionNPCType {
		return EliteBonus{Health: 4, Damage: 1.5, BodyScale: 0.5}
	}
	return EliteBonus{Health: 0.75, Damage: 0.5, BodyScale: 0.25}
}

// BossIdentityFromContent converts the identity authored in ClassAttributes
// into the runtime modifiers used by zone simulation. Every elite-ranked
// identity receives the shared elite profile in addition to its authored
// affixes.
func BossIdentityFromContent(
	contentIdentity game.CampaignNPCIdentity,
) (BossIdentity, bool) {
	if !contentIdentity.IsKnown || strings.TrimSpace(contentIdentity.DisplayName) == "" {
		return BossIdentity{}, false
	}
	identity := BossIdentity{
		DisplayName: contentIdentity.DisplayName,
		IsKnown:     true,
	}
	modifierIndex := 0
	isAffixGap := false
	for affixIndex, affixName := range contentIdentity.NPCAffixNames {
		modifierName := contentIdentity.NPCAffixModifierNames[affixIndex]
		modifierID := contentIdentity.NPCAffixModifierIDs[affixIndex]
		if affixName == "" {
			if modifierName != "" || modifierID != 0 {
				return BossIdentity{}, false
			}
			isAffixGap = true
			continue
		}
		if isAffixGap || !isNPCAffixMappingValid(affixName, modifierName, modifierID) {
			return BossIdentity{}, false
		}
		assetStem := strings.TrimSuffix(affixName, ".NPCAffix")
		identity.AffixNames[affixIndex] = affixName
		identity.ModifierNames[modifierIndex] = modifierName
		identity.ModifierIDs[modifierIndex] = modifierID
		modifierIndex++
		if strings.HasPrefix(assetStem, "Aura_") {
			identity.AuraRadius = 12
		}
	}
	identity.ModifierNames[modifierIndex] = EliteModifierName
	identity.ModifierIDs[modifierIndex] = util.HashID(EliteModifierName)
	return identity, true
}

func isNPCAffixMappingValid(affixName string, modifierName string, modifierID uint32) bool {
	return strings.HasSuffix(affixName, ".NPCAffix") &&
		strings.TrimSuffix(affixName, ".NPCAffix") != "" && modifierID != 0 &&
		(modifierName == "" || util.HashID(modifierName) == modifierID)
}

func IsBossIdentityValid(identity BossIdentity) bool {
	if !identity.IsKnown || strings.TrimSpace(identity.DisplayName) == "" ||
		identity.AuraRadius < 0 || math.IsNaN(float64(identity.AuraRadius)) ||
		math.IsInf(float64(identity.AuraRadius), 0) {
		return false
	}
	modifierIndex := 0
	isAffixGap := false
	for affixIndex, affixName := range identity.AffixNames {
		if affixName == "" {
			isAffixGap = true
			continue
		}
		if isAffixGap || !isNPCAffixMappingValid(affixName,
			identity.ModifierNames[affixIndex], identity.ModifierIDs[affixIndex]) {
			return false
		}
		modifierIndex++
	}
	if identity.ModifierNames[modifierIndex] != EliteModifierName ||
		identity.ModifierIDs[modifierIndex] != util.HashID(EliteModifierName) {
		return false
	}
	for index := modifierIndex + 1; index < len(identity.ModifierNames); index++ {
		if identity.ModifierNames[index] != "" || identity.ModifierIDs[index] != 0 {
			return false
		}
	}
	return true
}

func (e BossIdentity) HasModifier(modifierName string) bool {
	if modifierName == "" {
		return false
	}
	modifierID := util.HashID(modifierName)
	for _, candidateID := range e.ModifierIDs {
		if candidateID == modifierID {
			return true
		}
	}
	return false
}

func ApplyEliteProfile(profile game.CampaignNPCProfile) game.CampaignNPCProfile {
	profile.HitPoint *= 1 + EliteBonusForType(profile.NPCType).Health
	return profile
}

// ApplyCaptainProfile applies the authored MaxHealth percentage changes to an
// unmodified profile. Rejoin restores the result without reapplying it.
func ApplyCaptainProfile(profile game.CampaignNPCProfile, identity BossIdentity) game.CampaignNPCProfile {
	bonus := EliteBonusForType(profile.NPCType).Health + captainHealthBonus
	if identity.HasModifier(toughModifierName) {
		bonus += ToughHealthBonusForType(profile.NPCType)
	}
	profile.HitPoint *= 1 + bonus
	return profile
}
