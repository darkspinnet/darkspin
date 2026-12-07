package game

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/sporenet"
	"github.com/darkspinnet/darkspin/server/util"
)

type profileAbilityLocaleKey struct {
	tableID uint32
	nameID  uint32
}

// These build-103 scripts assign localizedName and localizedDescription from
// intermediate fields. Older content caches miss the indirect assignments.
var profileAbilityLocaleKeys = map[uint32]profileAbilityLocaleKey{
	util.HashID("Pummel"):        {tableID: 0x06458f60, nameID: 0xeeef0000},
	util.HashID("DeathsEmbrace"): {tableID: 0x06458f60, nameID: 0xeeef0010},
	util.HashID("Ghostform"):     {tableID: 0x06458f60, nameID: 0xeeef0020},
	util.HashID("CrushingDread"): {tableID: 0x06458f60, nameID: 0xeeef0030},
	util.HashID("Sprout"):        {tableID: 0xb3459533, nameID: 0xeeea0000},
	util.HashID("Sporogenesis"):  {tableID: 0xb3459533, nameID: 0xeeea0010},
	util.HashID("SleepingCloud"): {tableID: 0xb3459533, nameID: 0xeeea0020},
	util.HashID("RampantGrowth"): {tableID: 0xb3459533, nameID: 0xeeea0030},
	util.HashID("Weakness"):      {tableID: 0xc55a81cc, nameID: 0xeeee0000},
	util.HashID("Psistorm"):      {tableID: 0xc55a81cc, nameID: 0xeeee0010},
	util.HashID("GraspingDead"):  {tableID: 0xc55a81cc, nameID: 0xeeee0030},
	util.HashID("QuantumState"):  {tableID: 0x0ab0f124, nameID: 0xeeeb0020},
}

func fallbackProfileAbilityLocale(abilityID uint32) sporenet.AbilityLocale {
	keys, isFound := profileAbilityLocaleKeys[abilityID]
	if !isFound {
		return sporenet.AbilityLocale{}
	}
	return sporenet.AbilityLocale{
		LocalizationTableID: keys.tableID,
		NameLocaleID:        fmt.Sprintf("0x%08x", keys.nameID),
		DescriptionLocaleID: fmt.Sprintf("0x%08x", keys.nameID+1),
	}
}
