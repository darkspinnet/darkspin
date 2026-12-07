package sim

import "fmt"

// Build 103 distinguishes reading the current global timer from starting it.
// The Basic descriptor bypasses admission, but only noGlobalCooldown exempts
// an ordinary activation from starting the timer.
type GlobalCooldownPolicy struct {
	IsKnown  bool
	IsExempt bool
	IsBasic  bool
	IsManual bool
}

func globalCooldownFromLua(table *luaTable) (GlobalCooldownPolicy, error) {
	isExempt, err := luaAbilityBoolean(table, "noGlobalCooldown")
	if err != nil {
		return GlobalCooldownPolicy{}, fmt.Errorf("exemption: %w", err)
	}
	descriptors, areDescriptorsAuthored, err := luaAbilityOptionalUint32(table, "descriptors")
	if err != nil {
		return GlobalCooldownPolicy{}, fmt.Errorf("descriptors: %w", err)
	}
	mode, isModeAuthored, err := luaAbilityOptionalUint32(table, "cooldownType")
	if err != nil {
		return GlobalCooldownPolicy{}, fmt.Errorf("mode: %w", err)
	}
	return GlobalCooldownPolicy{IsKnown: !isModeAuthored || mode <= 2, IsExempt: isExempt,
		IsBasic: areDescriptorsAuthored && descriptors&2 != 0, IsManual: isModeAuthored && mode == 2}, nil
}
