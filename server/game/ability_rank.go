package game

import (
	"strconv"
	"strings"

	"github.com/darkspinnet/darkspin/server/sporenet"
	"github.com/darkspinnet/darkspin/server/util"
)

const (
	baseGameplayAbilityRank       = 1
	maximumGameplayAbilityRank    = 8
	gameplayCharacterAbilitySlots = 5
	supportAbilitySlot            = 4
	firstSquadAbilitySlot         = 6
)

// GameplayAbilityRank maps the build-103 action slots to the hero who owns
// the ability. Squad support uses that owner's slot 4 even when a different
// hero is deployed.
func GameplayAbilityRank(creatures []GameplayCreature, creatureIndex, abilityIndex uint32) int32 {
	if abilityIndex >= firstSquadAbilitySlot {
		creatureIndex = abilityIndex - firstSquadAbilitySlot
		abilityIndex = supportAbilitySlot
	}
	if creatureIndex >= uint32(len(creatures)) || abilityIndex >= gameplayCharacterAbilitySlots {
		return baseGameplayAbilityRank
	}
	return max(baseGameplayAbilityRank, creatures[creatureIndex].AbilityRanks[abilityIndex])
}

func (e *PartCatalog) applyAbilityAffixes(creature *GameplayCreature, template *sporenet.TemplateCreature, part *sporenet.Part) {
	if e == nil || template == nil {
		return
	}
	// The native PlayerClass slots use a different order from the editor API.
	abilityIDs := [...]uint32{
		template.AbilityBasic, template.AbilityPassive, template.AbilitySpecial2,
		template.AbilityRandom, template.AbilitySpecial1,
	}
	for index, affixID := range [...]uint16{part.SuffixAssetID, part.PrefixAssetID, part.PrefixSecondaryAssetID} {
		if affixID == 0 {
			continue
		}
		kind := "prefix"
		if index == 0 {
			kind = "suffix"
		}
		affix := e.affixesByName[partAffixKey(kind, affixID)]
		for _, grantName := range affix.ModifierGrants {
			creature.EquipmentGrants |= equipmentGrant(grantName)
		}
		for _, improvement := range affix.AbilityImprovements {
			abilityName, rankText, isDelimited := strings.Cut(improvement, ",")
			abilityName = strings.TrimSpace(abilityName)
			if !isDelimited || abilityName == "" {
				continue
			}
			rank, err := strconv.ParseInt(strings.TrimSpace(rankText), 10, 32)
			if err != nil || rank < baseGameplayAbilityRank || rank > maximumGameplayAbilityRank {
				continue
			}
			abilityID := util.HashID(abilityName)
			for slot, ownedAbilityID := range abilityIDs {
				if abilityID == ownedAbilityID {
					creature.AbilityRanks[slot] = max(creature.AbilityRanks[slot], int32(rank))
				}
			}
		}
	}
}
