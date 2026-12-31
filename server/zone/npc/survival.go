package npc

// ChargeSurvival releases the waiting group without retargeting early pulls.
func (e *Session) ChargeSurvival(targetID uint32) []Snapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	var acquired []Snapshot
	for _, id := range e.objectIDs {
		actor := e.npcs[id]
		if !actor.Plan.IsSurvivalWaiting {
			continue
		}
		actor.Plan.IsSurvivalWaiting = false
		if actor.IsPublished && !actor.IsDefeated && actor.HitPoint > 0 &&
			actor.TargetObjectID == 0 && !actor.IsActionStarted {
			actor.TargetObjectID = targetID
			actor.TargetFaction = FactionPlayerAligned
			acquired = append(acquired, actor)
		}
		e.npcs[id] = actor
	}
	return acquired
}
