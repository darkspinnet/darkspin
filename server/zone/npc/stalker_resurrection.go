package npc

import (
	"fmt"
	"time"
)

// Build 103 Modifiers/0x270EAC51.lua restores 60% health and holds Immune
// throughout gen_death_resurrected, then removes it after this float32 wait.
const StalkerResurrectionDuration = time.Duration(2_029_999_971)

func (e *Session) ResurrectStalker(objectID uint32) (Snapshot, error) {
	npc, err := e.resurrect(objectID, 0.6, true, StalkerResurrectionDuration)
	if err != nil {
		return Snapshot{}, fmt.Errorf("stalkerResurrect: %w", err)
	}
	return npc, nil
}
