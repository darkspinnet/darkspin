package companion

// EntrancePhase is the replicated state of a summon before control is released.
type EntrancePhase uint8

const (
	EntranceInactive EntrancePhase = iota
	EntranceHidden
	EntranceAnimating
	EntranceVisible
)

// AdvanceEntrance updates the live actor and invalidates any reconnect snapshot
// that raced this change while its recipient was waiting for the baseline.
func (e *Session) AdvanceEntrance(objectID uint32, animation string, phase EntrancePhase) bool {
	if e == nil || (phase != EntranceAnimating && phase != EntranceVisible) {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.actors[objectID]
	if !isFound || actor.HitPoint <= 0 || !actor.IsAbilityControlled || actor.AbilityAnimation != animation ||
		actor.EntrancePhase == EntranceInactive || actor.EntrancePhase >= phase {
		return false
	}
	actor.EntrancePhase = phase
	actor.FollowRevision = e.nextFollowRevision()
	e.storeCinematicActor(actor, true)
	return true
}
