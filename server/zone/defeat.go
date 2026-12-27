package zone

// CanResumeDefeatedMember preserves a fallen player's place while another
// connected player can still recover the party.
func (e *Registry) CanResumeDefeatedMember(gameID uint32, userID uint64) bool {
	current, isFound := e.Get(uint64(gameID))
	if !isFound || (current.Boss() != nil && current.Boss().IsBeamOutCommitted()) {
		return false
	}
	current.mu.RLock()
	defer current.mu.RUnlock()
	fallenSquad, isFound := current.checkpointSquads[userID]
	if !isFound || !fallenSquad.State.IsGameOver {
		return false
	}
	for allyID, ally := range current.members {
		if allyID == userID || !ally.IsConnected || ally.IsServerBot {
			continue
		}
		allySquad, isFound := current.checkpointSquads[allyID]
		if isFound && !allySquad.State.IsGameOver {
			return true
		}
	}
	return false
}

// IsPartyDefeated checks connected human squads, including reserves. Bots
// cannot collect resurrection capsules to recover a defeated party.
func (e *Zone) IsPartyDefeated() bool {
	if e == nil {
		return false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	isHumanFound := false
	for userID, member := range e.members {
		if !member.IsConnected || member.IsServerBot {
			continue
		}
		isHumanFound = true
		memberSquad, isFound := e.checkpointSquads[userID]
		if !isFound || !memberSquad.State.IsGameOver {
			return false
		}
	}
	return isHumanFound
}
