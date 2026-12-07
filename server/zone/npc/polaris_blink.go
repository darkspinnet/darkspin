package npc

func (e Snapshot) CanPolarisBlink() bool {
	maximumHitPoint := e.Plan.NPCProfile.HitPoint
	return maximumHitPoint > 0 && e.status.polarisBlinkDamage >= maximumHitPoint*0.1
}

func (e *Session) CompletePolarisBlink(objectID uint32, actionGeneration uint64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[objectID]
	if !isFound || actor.IsDefeated || actor.ActionGeneration != actionGeneration ||
		nounSpecies(actor.Plan.NounName) != "zelemboss" {
		return
	}
	actor.status.polarisBlinkDamage = 0
	e.npcs[objectID] = actor
}
