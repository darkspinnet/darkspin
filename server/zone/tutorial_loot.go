package zone

import "github.com/darkspinnet/darkspin/server/game"

// MarkTutorialLootPickedUp reports the first successful equipment pickup in
// this tutorial run. The zone owns the flag across peer reconnects.
func (e *Zone) MarkTutorialLootPickedUp() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.isTutorialLootPickedUp || !game.IsTutorialLevel(e.info.Level) {
		return false
	}
	e.isTutorialLootPickedUp = true
	return true
}
