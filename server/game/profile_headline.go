package game

import (
	"fmt"
	"strings"

	"github.com/darkspinnet/darkspin/server/sporenet"
)

type profileHeadlineDefinition struct {
	key    string
	tokens []string
}

// Build 103's Client.getCreatureAbilityKeyvalues switch at 0x4CECE0.
var profileHeadlineDefinitions = map[uint8]profileHeadlineDefinition{
	1:  {"DMG", []string{"minDamage", "maxDamage"}},
	2:  {"METERS", []string{"radius"}},
	3:  {"SECONDS", []string{"duration"}},
	4:  {"HEAL", []string{"minHealing", "maxHealing"}},
	7:  {"SECONDS", []string{"channelDuration"}},
	8:  {"DMG", []string{"petMinDamage", "petMaxDamage"}},
	11: {"SECONDS", []string{"duration"}},
	12: {"SECONDS", []string{"duration"}},
	13: {"DMG", []string{"damage"}},
	14: {"HEAL", []string{"healing"}},
	15: {"DPS", []string{"damage"}},
	16: {"HPS", []string{"healing"}},
	17: {"PCT", []string{"percent"}},
}

type profileHeadlineValue struct {
	token    string
	lookup   string
	property sporenet.AbilityProperty
	number   float64
}

type profileAbilityHeadline struct {
	key    string
	values []profileHeadlineValue
}

func profileHeadlineValues(template *sporenet.TemplateCreature, abilityID uint32) profileAbilityHeadline {
	headline, isKnown := template.AbilityHeadlines[abilityID]
	definition, isSupported := profileHeadlineDefinitions[headline.DisplayType]
	if !isKnown || !isSupported {
		return profileAbilityHeadline{}
	}
	values := make([]profileHeadlineValue, 0, len(definition.tokens))
	for _, lookup := range definition.tokens {
		token := lookup
		if headline.Delegate != "" {
			token = headline.Delegate + "." + token
		} else if headline.DisplayType == 17 {
			// This branch evaluates percent but writes the petMinDamage label.
			// Preserve that 103 wire label without treating the value as damage.
			token = "petMinDamage"
		}
		property, number, isFound := profileHeadlineProperty(template, abilityID, headline, lookup)
		if !isFound {
			return profileAbilityHeadline{}
		}
		values = append(values, profileHeadlineValue{token: token, lookup: lookup, property: property, number: number})
	}
	return profileAbilityHeadline{key: definition.key, values: values}
}

func profileHeadlineProperty(template *sporenet.TemplateCreature, abilityID uint32, headline sporenet.AbilityHeadline, lookup string) (sporenet.AbilityProperty, float64, bool) {
	properties := template.AbilityProperty[abilityID]
	if headline.Delegate != "" {
		for _, property := range properties {
			if property.Evidence == "TranslateToken bytecode" && property.Name == headline.Delegate+"."+lookup {
				return property, property.Minimum, true
			}
		}
		return sporenet.AbilityProperty{}, 0, false
	}
	if abilityID == template.AbilityBasic {
		switch lookup {
		case "minDamage":
			return sporenet.AbilityProperty{}, template.WeaponMinDamage, true
		case "maxDamage":
			return sporenet.AbilityProperty{}, template.WeaponMaxDamage, true
		}
	}
	// TranslateToken may compute a different displayed value from a raw field
	// with the same name, for example total healing from a channel tick.
	for _, property := range properties {
		if property.Name == lookup && property.Evidence == "TranslateToken bytecode" {
			return property, property.Minimum, true
		}
	}
	if headline.DisplayType == 15 || headline.DisplayType == 16 || headline.DisplayType == 17 {
		// Periodic and percentage headlines can require arithmetic that the
		// corresponding raw damage, healing or percent field does not encode.
		return sporenet.AbilityProperty{}, 0, false
	}
	for _, property := range properties {
		if property.SourceTableName == headline.TableName && property.Name == lookup && property.Minimum == property.Maximum {
			return property, property.Minimum, true
		}
	}
	root := ""
	switch lookup {
	case "minDamage", "maxDamage":
		root = "damage"
	case "minHealing", "maxHealing":
		root = "healing"
	case "petMinDamage", "petMaxDamage":
		root = "petDamage"
	}
	if root != "" {
		for _, property := range properties {
			if property.SourceTableName != headline.TableName || property.Name != root {
				continue
			}
			if strings.HasPrefix(lookup, "max") || strings.HasPrefix(lookup, "petMax") {
				return property, property.Maximum, true
			}
			return property, property.Minimum, true
		}
	}
	return sporenet.AbilityProperty{}, 0, false
}

func profileAbilityHeadlineText(template *sporenet.TemplateCreature, abilityID [5]uint32) string {
	fields := make([]string, 0, len(abilityID))
	for _, slot := range [...]int{1, 3, 4, 2, 0} {
		id := abilityID[slot]
		headline := profileHeadlineValues(template, id)
		if len(headline.values) == 0 {
			if slot == 0 {
				fields = append(fields, fmt.Sprintf("%d!CRTD!percent", id))
			} else {
				fields = append(fields, fmt.Sprintf("%d!DMG!minDamage,maxDamage", id))
			}
			continue
		}
		tokens := make([]string, 0, len(headline.values))
		for _, field := range headline.values {
			tokens = append(tokens, field.token)
		}
		fields = append(fields, fmt.Sprintf("%d!%s!%s", id, headline.key, strings.Join(tokens, ",")))
	}
	return strings.Join(fields, ";") + ";"
}
