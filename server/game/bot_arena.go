package game

import (
	"errors"
	"fmt"
	"math/rand/v2"

	"github.com/darkspinnet/darkspin/server/sporenet"
)

// Arena uses the installed client's normalized item power. Give each preset
// hero a set of functional parts so that normalization has equipment to scale.
func (e *GameplayJoin) arenaBotCreatures(crew [3]*sporenet.TemplateCreature, seed uint64) ([3]GameplayCreature, error) {
	catalog := e.partCatalog.forGameplayMode(ModeArena)
	if catalog == nil || catalog.tuning == nil {
		return [3]GameplayCreature{}, errors.New("Arena equipment catalog unavailable")
	}
	random := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	var creatures [3]GameplayCreature
	for index, template := range crew {
		if template == nil || template.Noun == 0 {
			return [3]GameplayCreature{}, fmt.Errorf("Arena hero unavailable at index %d", index)
		}
		creature := sporenet.NewCreature(template)
		creature.ID = uint32(index + 1)
		parts := make([]sporenet.Part, 0, maximumGameplayFunctionalItemCount)
		for _, slot := range campaignPartSlotTypes {
			if slot == "grasper" && template.EquipableParts == sporenet.CreatureNoHands ||
				slot == "foot" && template.EquipableParts == sporenet.CreatureNoFeet {
				continue
			}
			part, isFound := catalog.arenaBotPart(template, slot, random)
			if !isFound {
				continue
			}
			part.ID = uint64(len(parts) + 1)
			part.EquippedToCreatureID = creature.ID
			parts = append(parts, part)
		}
		creature.GearScore, creature.ItemPoints = catalog.EquipmentScore(parts)
		creatures[index] = gameplayCreature(sporenet.UserView{Parts: parts}, creature, catalog)
	}
	return creatures, nil
}

func (e *PartCatalog) arenaBotPart(template *sporenet.TemplateCreature, slot string, random *rand.Rand) (sporenet.Part, bool) {
	const itemLevel = uint32(64)
	bestDistance := ^uint32(0)
	var choices []PartDefinition
	for _, definition := range e.rigblocks {
		if definition.SlotType != slot || definition.IsUniqueFamily ||
			definition.MinimumLevel > definition.MaximumLevel || definition.ContentFlags&0x70 != 0 ||
			definition.WeaponOwnerName != "" && !botHeroMatches(template.Name, definition.WeaponOwnerName) {
			continue
		}
		if slot == "weapon" && (definition.WeaponSlotType == "grasper" && template.EquipableParts == sporenet.CreatureNoHands ||
			definition.WeaponSlotType == "foot" && template.EquipableParts == sporenet.CreatureNoFeet) {
			continue
		}
		distance := campaignPartLevelDistance(itemLevel, definition)
		if distance > bestDistance {
			continue
		}
		if distance < bestDistance {
			bestDistance = distance
			choices = choices[:0]
		}
		choices = append(choices, definition)
	}
	if len(choices) == 0 {
		return sporenet.Part{}, false
	}
	definition := choices[random.IntN(len(choices))]
	part := sporenet.NewPart(definition.RigblockID)
	part.Level = uint16(min(uint32(^uint16(0)), min(definition.MaximumLevel, max(definition.MinimumLevel, itemLevel))))
	part.Rarity = sporenet.PartUncommon
	part.MarketStatus = sporenet.PartMarketOwned
	return part, part.RigblockAssetID != 0
}
