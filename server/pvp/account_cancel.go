package pvp

// CancelForMember is trusted administrative removal. A party reservation is one
// queue admission, so losing any participant cancels it for every participant.
// The returned snapshots let the transport notify the affected peers.
func (e *Matchmaking) CancelForMember(userID int64) []MatchmakingSession {
	if e == nil || userID <= 0 {
		return nil
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	sessionID, isFound := e.sessionByUsers[userID]
	if !isFound {
		return nil
	}
	reservation, isFound := e.sessions[sessionID]
	if !isFound {
		delete(e.sessionByUsers, userID)
		return nil
	}
	sessions := reservation.sessions()
	e.removeReservation(reservation)
	return sessions
}

func (e matchmakingReservation) sessions() []MatchmakingSession {
	sessions := make([]MatchmakingSession, 0, len(e.UserIDs))
	for _, participantID := range e.UserIDs {
		sessions = append(sessions, e.session(participantID))
	}
	return sessions
}
