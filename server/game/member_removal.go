package game

import "strconv"

// RemoveWaitingCampaignMember releases a departed human's place in a new
// campaign without shrinking checkpoint or live mission rosters.
func (e *Manager) RemoveWaitingCampaignMember(gameID uint32, userID int64) *Instance {
	if e == nil || gameID == 0 || userID <= 0 {
		return nil
	}
	e.mu.RLock()
	instance := e.games[gameID]
	observer := e.memberRemovalObserver
	e.mu.RUnlock()
	if instance == nil {
		return nil
	}
	instance.mu.Lock()
	if instance.Info.Mode != ModeChain || instance.Info.State != StatePreGame ||
		instance.isCheckpointRestore || len(instance.players) < 2 || instance.players[userID] == nil {
		instance.mu.Unlock()
		return nil
	}
	user := instance.removePlayerLocked(userID)
	if instance.Info.ExpectedPlayerCount > uint16(len(instance.players)) {
		instance.Info.ExpectedPlayerCount--
		if instance.Info.Attributes != nil {
			instance.Info.Attributes["ExpectedPlayerCount"] = strconv.Itoa(int(instance.Info.ExpectedPlayerCount))
		}
	}
	instance.mu.Unlock()
	user.ReleaseGame(gameID)
	if observer != nil {
		observer(gameID, uint64(userID))
	}
	return instance
}

// UseMemberRemovalObserver connects individual departures to live mission cleanup.
func (e *Manager) UseMemberRemovalObserver(observer func(uint32, uint64)) {
	e.mu.Lock()
	e.memberRemovalObserver = observer
	e.mu.Unlock()
}

// RemoveMember retires both the roster entry and its live gameplay presence.
// Invoke the observer without game locks because cleanup can consult the roster.
func (e *Manager) RemoveMember(gameID uint32, userID int64) {
	if e == nil || userID <= 0 {
		return
	}
	e.mu.RLock()
	instance := e.games[gameID]
	observer := e.memberRemovalObserver
	e.mu.RUnlock()
	if instance == nil {
		return
	}
	instance.RemovePlayer(userID)
	if observer != nil {
		observer(gameID, uint64(userID))
	}
}
