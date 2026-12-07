package party

// CloseInvitation resolves a pending invitation between these two members.
func (e *Service) CloseInvitation(inviterID, inviteeID int64) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	group := e.parties[e.partyIDByUser[inviterID]]
	if group == nil {
		return false
	}
	invite, isFound := group.invites[inviteeID]
	if !isFound || invite.inviterID != inviterID || !e.now().Before(invite.expiresAt) {
		return false
	}
	delete(group.invites, inviteeID)
	return true
}

func (e *Service) SharesParty(firstID, secondID int64) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	firstPartyID := e.partyIDByUser[firstID]
	return firstPartyID != 0 && firstPartyID == e.partyIDByUser[secondID]
}
