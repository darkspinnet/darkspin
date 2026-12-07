package game

// MarkCampaignCashOut excludes the participant from further gameplay
// admissions while retaining the game membership needed by the ship return.
func (e *GameplayJoin) MarkCampaignCashOut(binding GameplayBinding) {
	if e == nil || e.gameManager == nil || binding.Mode != ModeChain {
		return
	}
	instance := e.gameManager.Game(binding.GameID)
	if instance == nil {
		return
	}
	instance.mu.Lock()
	defer instance.mu.Unlock()
	slot, isFound := instance.slots[int64(binding.UserID)]
	if isFound && slot == binding.Slot && instance.RunSeed == binding.RunSeed {
		instance.campaignCashOutMask |= uint32(1) << slot
	}
}

// IsCampaignCashOut identifies a member leaving via the completed result.
func (e *Instance) IsCampaignCashOut(userID int64) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	slot, isFound := e.slots[userID]
	return isFound && e.campaignCashOutMask&(uint32(1)<<slot) != 0
}

// CampaignPlayerMask includes continuing humans still admitted to the game.
func (e *GameplayJoin) CampaignPlayerMask(gameID uint32) uint32 {
	instance := e.gameManager.Game(gameID)
	if instance == nil {
		return 0
	}
	return instance.PlayerMask()
}
