package game

// SetPlayerPlaygroupKey records the client's party key for a joined player.
// Party membership and shared-playgroup admission use their own authorities.
func (e *Instance) SetPlayerPlaygroupKey(playerID int64, key string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.players[playerID] == nil {
		return false
	}
	if e.partyKeysByPlayerID == nil {
		e.partyKeysByPlayerID = make(map[int64]string)
	}
	e.partyKeysByPlayerID[playerID] = key
	return true
}

func (e *Instance) PlayerPlaygroupKey(playerID int64) (string, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	key, isFound := e.partyKeysByPlayerID[playerID]
	return key, isFound
}
