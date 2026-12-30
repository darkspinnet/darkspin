// Package pvp owns campaign and competitive matchmaking and match rules.
package pvp

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"
)

const (
	CampaignGameType             uint32 = 2
	CampaignExpectedPlayerCount  uint16 = 4
	CampaignTeamSize             uint16 = 0
	ArenaGameType                uint32 = 3
	ArenaTeamCount               uint16 = 2
	ArenaOneVersusOnePlayerCount uint16 = 2
	ArenaOneVersusOneTeamSize    uint16 = 1
	ArenaExpectedPlayerCount     uint16 = 4
	ArenaTeamSize                uint16 = 2
)

var (
	ErrMatchmakingInvalid       = errors.New("matchmaking request invalid")
	ErrMatchmakingUnsupported   = errors.New("matchmaking request unsupported")
	ErrMatchmakingAlreadyQueued = errors.New("matchmaking player already queued")
)

// MatchmakingCriteria is the transport-neutral queue contract.
type MatchmakingCriteria struct {
	GameType                uint32
	ExpectedPlayerCount     uint16
	TeamSize                uint16
	SelectedDifficulty      string
	IsEarlierMissionAllowed bool
	IsRanked                bool
}

type MatchmakingPresentation struct {
	GameName string
	Settings uint64
}

// MatchmakingRequest identifies one authenticated queue entrant.
type MatchmakingRequest struct {
	UserID       int64
	UserIDs      []int64
	PartyID      uint32
	Criteria     MatchmakingCriteria
	Presentation MatchmakingPresentation
	Timeout      *time.Duration
}

// MatchmakingSession is one owned queue reservation.
type MatchmakingSession struct {
	ID           uint64
	OwnerID      int64
	UserID       int64
	PartyID      uint32
	Criteria     MatchmakingCriteria
	Presentation MatchmakingPresentation
	CreatedAt    time.Time
	Deadline     time.Time
	Done         <-chan struct{}
}

// MatchmakingAdmission contains the caller's queue session and, when the
// compatible queue reaches capacity, the atomically consumed match roster.
type MatchmakingAdmission struct {
	Session      MatchmakingSession
	Sessions     []MatchmakingSession
	IsNewSession bool
}

// Matchmaking owns active campaign and PVP queue sessions. Match formation
// remains a separate operation so incomplete Blaze completion cannot consume
// entrants.
type Matchmaking struct {
	mutex          sync.Mutex
	nextID         uint64
	sessions       map[uint64]matchmakingReservation
	sessionByUsers map[int64]uint64
}

type matchmakingReservation struct {
	ID           uint64
	OwnerID      int64
	UserIDs      []int64
	PartyID      uint32
	Criteria     MatchmakingCriteria
	Presentation MatchmakingPresentation
	CreatedAt    time.Time
	Deadline     time.Time
	Done         chan struct{}
}

func NewMatchmaking() *Matchmaking {
	return &Matchmaking{
		nextID: 1, sessions: make(map[uint64]matchmakingReservation),
		sessionByUsers: make(map[int64]uint64),
	}
}

// Enter validates and reserves one supported queue session. Repeated entry by
// the same user is idempotent while the original session remains active.
func (e *Matchmaking) Enter(req MatchmakingRequest) (MatchmakingAdmission, error) {
	if e == nil || req.UserID <= 0 || req.Timeout != nil && *req.Timeout < 0 {
		return MatchmakingAdmission{}, ErrMatchmakingInvalid
	}
	userIDs, err := matchmakingUserIDs(req)
	if err != nil {
		return MatchmakingAdmission{}, err
	}
	isCampaign := req.Criteria.GameType == CampaignGameType &&
		req.Criteria.ExpectedPlayerCount == CampaignExpectedPlayerCount &&
		req.Criteria.TeamSize == CampaignTeamSize &&
		!req.Criteria.IsRanked && req.Criteria.SelectedDifficulty != ""
	isArena := isArenaCriteria(req.Criteria)
	if !isCampaign && !isArena {
		return MatchmakingAdmission{}, ErrMatchmakingUnsupported
	}
	if isCampaign && (len(userIDs) > int(CampaignExpectedPlayerCount) || len(userIDs) > 1 && req.PartyID == 0) {
		return MatchmakingAdmission{}, ErrMatchmakingInvalid
	}
	if isArena && !IsArenaPartySizeAllowed(req.Criteria, req.PartyID, len(userIDs)) {
		return MatchmakingAdmission{}, ErrMatchmakingInvalid
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	if sessionID, isFound := e.sessionByUsers[req.UserID]; isFound {
		reservation := e.sessions[sessionID]
		if reservation.Criteria != req.Criteria {
			return MatchmakingAdmission{}, fmt.Errorf("queueCriteria: %w: %w", ErrMatchmakingInvalid, ErrMatchmakingAlreadyQueued)
		}
		return MatchmakingAdmission{Session: reservation.session(req.UserID)}, nil
	}
	for _, userID := range userIDs {
		if _, isFound := e.sessionByUsers[userID]; isFound {
			return MatchmakingAdmission{}, fmt.Errorf("queueMember: %w: %w", ErrMatchmakingInvalid, ErrMatchmakingAlreadyQueued)
		}
	}
	now := time.Now()
	reservation := matchmakingReservation{
		ID: e.nextID, OwnerID: req.UserID, UserIDs: userIDs,
		PartyID: req.PartyID, Criteria: req.Criteria, CreatedAt: now, Done: make(chan struct{}),
		Presentation: req.Presentation,
	}
	if req.Timeout != nil {
		reservation.Deadline = now.Add(*req.Timeout)
	}
	e.nextID++
	e.sessions[reservation.ID] = reservation
	for _, userID := range reservation.UserIDs {
		e.sessionByUsers[userID] = reservation.ID
	}
	sessions := e.compatibleSessions(req.Criteria, now, reservation.ID)
	if len(sessions) != int(req.Criteria.ExpectedPlayerCount) || !includesMatchmakingSession(sessions, reservation.ID) {
		return MatchmakingAdmission{Session: reservation.session(req.UserID), IsNewSession: true}, nil
	}
	e.removeRoster(sessions)
	return MatchmakingAdmission{Session: reservation.session(req.UserID), Sessions: sessions, IsNewSession: true}, nil
}

// PartialSessions snapshots compatible reservations without consuming them.
// The caller can discard unavailable reservations before claiming the roster.
func (e *Matchmaking) PartialSessions(sessionID uint64) []MatchmakingSession {
	if e == nil {
		return nil
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	reservation, isFound := e.sessions[sessionID]
	if !isFound {
		return nil
	}
	return e.compatibleSessions(reservation.Criteria, time.Now(), sessionID)
}

// PendingCampaignPartyMembers snapshots members of queued campaign parties so
// the caller can cancel reservations whose members are no longer available.
func (e *Matchmaking) PendingCampaignPartyMembers() []MatchmakingSession {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	var sessions []MatchmakingSession
	for _, reservation := range e.sessions {
		if reservation.Criteria.GameType != CampaignGameType || reservation.PartyID == 0 {
			continue
		}
		for _, userID := range reservation.UserIDs {
			sessions = append(sessions, reservation.session(userID))
		}
	}
	return sessions
}

// ClaimFull rechecks waiting players when a campaign search widens.
func (e *Matchmaking) ClaimFull(sessionID uint64) []MatchmakingSession {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	reservation, isFound := e.sessions[sessionID]
	now := time.Now()
	if !isFound || reservation.isExpiredAt(now) {
		return nil
	}
	sessions := e.compatibleSessions(reservation.Criteria, now, sessionID)
	if len(sessions) != int(reservation.Criteria.ExpectedPlayerCount) || !includesMatchmakingSession(sessions, sessionID) {
		return nil
	}
	e.removeRoster(sessions)
	return sessions
}

// ClaimPartial atomically consumes a compatible roster only while the anchor
// reservation still exists and has waited at least minAge. A bot fill due at
// the anchor's deadline wins that tie, even when the callback runs late.
// Other expired reservations cannot enter the roster.
func (e *Matchmaking) ClaimPartial(sessionID uint64, minAge time.Duration) []MatchmakingSession {
	if e == nil {
		return nil
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	reservation, isFound := e.sessions[sessionID]
	now := time.Now()
	fillAt := reservation.CreatedAt.Add(minAge)
	if !isFound || now.Before(fillAt) || !reservation.Deadline.IsZero() && fillAt.After(reservation.Deadline) {
		return nil
	}
	sessions := e.compatibleSessions(reservation.Criteria, now, sessionID)
	if !includesMatchmakingSession(sessions, sessionID) {
		return nil
	}
	e.removeRoster(sessions)
	return sessions
}

func includesMatchmakingSession(sessions []MatchmakingSession, sessionID uint64) bool {
	for _, session := range sessions {
		if session.ID == sessionID {
			return true
		}
	}
	return false
}

// compatibleSessions requires the matchmaking mutex to be held.
func (e *Matchmaking) compatibleSessions(criteria MatchmakingCriteria, at time.Time, anchorID uint64) []MatchmakingSession {
	if criteria.GameType != CampaignGameType {
		return e.arenaRoster(criteria, at, anchorID)
	}
	// Prefer more humans, then the highest mission everyone accepted.
	var best []MatchmakingSession
	for e.sessions[anchorID].accepts(criteria, at) {
		sessions := e.rosterForSelection(criteria, at, anchorID)
		if len(sessions) > len(best) && includesMatchmakingSession(sessions, anchorID) {
			best = sessions
		}
		if len(best) == int(criteria.ExpectedPlayerCount) || !criteria.previousMission() {
			break
		}
	}
	return best
}

func (e *Matchmaking) arenaRoster(criteria MatchmakingCriteria, at time.Time, anchorID uint64) []MatchmakingSession {
	anchor, isFound := e.sessions[anchorID]
	capacity := int(criteria.ExpectedPlayerCount)
	anchorSize := len(anchor.UserIDs)
	if !isFound || capacity > int(ArenaExpectedPlayerCount) || anchorSize > capacity {
		return nil
	}
	// Keep the first complete set at each size so an older solo search
	// cannot prevent two whole teams from filling a 2v2 roster.
	var bySize [ArenaExpectedPlayerCount + 1][]matchmakingReservation
	bySize[anchorSize] = []matchmakingReservation{anchor}
	for sessionID := uint64(1); sessionID < e.nextID && bySize[capacity] == nil; sessionID++ {
		reservation, isFound := e.sessions[sessionID]
		if sessionID == anchorID || !isFound || reservation.isExpiredAt(at) ||
			!reservation.accepts(criteria, at) {
			continue
		}
		memberCount := len(reservation.UserIDs)
		for size := capacity; size >= anchorSize+memberCount; size-- {
			previous := bySize[size-memberCount]
			if bySize[size] == nil && previous != nil {
				bySize[size] = slices.Concat(previous, []matchmakingReservation{reservation})
			}
		}
	}
	for size := capacity; size >= anchorSize; size-- {
		reservations := bySize[size]
		if reservations == nil {
			continue
		}
		slices.SortFunc(reservations, func(left, right matchmakingReservation) int {
			return cmp.Compare(left.ID, right.ID)
		})
		sessions := make([]MatchmakingSession, 0, size)
		for _, reservation := range reservations {
			sessions = append(sessions, reservation.sessions()...)
		}
		return sessions
	}
	return nil
}

func (e *MatchmakingCriteria) previousMission() bool {
	if !e.IsEarlierMissionAllowed || e.GameType != CampaignGameType {
		return false
	}
	level, err := strconv.ParseUint(e.SelectedDifficulty, 10, 32)
	if err != nil || level == 0 || (level-1)%4 == 0 {
		return false
	}
	e.SelectedDifficulty = strconv.FormatUint(level-1, 10)
	return true
}

const missionExpansionInterval = 7500 * time.Millisecond

// ExpansionTimes lists the times when another minor threat becomes eligible.
func (e MatchmakingSession) ExpansionTimes() []time.Time {
	var times []time.Time
	at := e.CreatedAt
	for e.Criteria.previousMission() {
		at = at.Add(missionExpansionInterval)
		if !e.Deadline.IsZero() && !at.Before(e.Deadline) {
			break
		}
		times = append(times, at)
	}
	return times
}

func (e matchmakingReservation) accepts(selection MatchmakingCriteria, at time.Time) bool {
	criteria := e.Criteria
	age := at.Sub(e.CreatedAt)
	for criteria.SelectedDifficulty != selection.SelectedDifficulty {
		if age < missionExpansionInterval || !criteria.previousMission() {
			return false
		}
		age -= missionExpansionInterval
	}
	criteria.IsEarlierMissionAllowed = selection.IsEarlierMissionAllowed
	return criteria == selection
}

func (e *Matchmaking) rosterForSelection(criteria MatchmakingCriteria, at time.Time, anchorID uint64) []MatchmakingSession {
	sessions := make([]MatchmakingSession, 0, criteria.ExpectedPlayerCount)
	reserved := 0
	if criteria.GameType == CampaignGameType {
		reserved = len(e.sessions[anchorID].UserIDs)
	}
	for sessionID := uint64(1); sessionID < e.nextID; sessionID++ {
		reservation, isFound := e.sessions[sessionID]
		if sessionID == anchorID {
			reserved = 0
		}
		if !isFound || !reservation.accepts(criteria, at) ||
			sessionID != anchorID && reservation.isExpiredAt(at) ||
			len(sessions)+len(reservation.UserIDs)+reserved > int(criteria.ExpectedPlayerCount) {
			continue
		}
		for _, userID := range reservation.UserIDs {
			member := reservation.session(userID)
			member.Criteria.SelectedDifficulty = criteria.SelectedDifficulty
			sessions = append(sessions, member)
		}
	}
	return sessions
}

func (e matchmakingReservation) session(userID int64) MatchmakingSession {
	return MatchmakingSession{ID: e.ID, OwnerID: e.OwnerID, UserID: userID, PartyID: e.PartyID,
		Criteria: e.Criteria, Presentation: e.Presentation, CreatedAt: e.CreatedAt, Deadline: e.Deadline, Done: e.Done}
}

func (e matchmakingReservation) isExpiredAt(at time.Time) bool {
	return !e.Deadline.IsZero() && !at.Before(e.Deadline)
}

func (e *Matchmaking) removeRoster(sessions []MatchmakingSession) {
	for _, session := range sessions {
		reservation, isFound := e.sessions[session.ID]
		if isFound {
			e.removeReservation(reservation)
		}
	}
}

func (e *Matchmaking) removeReservation(reservation matchmakingReservation) {
	delete(e.sessions, reservation.ID)
	for _, userID := range reservation.UserIDs {
		delete(e.sessionByUsers, userID)
	}
	close(reservation.Done)
}

// IsArenaPartySizeAllowed includes build 103's native Unranked 1v1 start:
// its two-member party supplies opposing players, rather than one allied team.
// Other queues retain their single-team party limit.
func IsArenaPartySizeAllowed(criteria MatchmakingCriteria, partyID uint32, memberCount int) bool {
	if !isArenaCriteria(criteria) || memberCount < 1 {
		return false
	}
	if memberCount <= int(criteria.TeamSize) {
		return true
	}
	return partyID != 0 && !criteria.IsRanked &&
		criteria.ExpectedPlayerCount == ArenaOneVersusOnePlayerCount &&
		criteria.TeamSize == ArenaOneVersusOneTeamSize &&
		memberCount == int(ArenaOneVersusOnePlayerCount)
}

// IsArenaCriteria reports whether the requested competitive roster shape is
// one of the two modes exposed by the shipped Map Room.
func IsArenaCriteria(criteria MatchmakingCriteria) bool {
	return isArenaCriteria(criteria)
}

func isArenaCriteria(criteria MatchmakingCriteria) bool {
	if criteria.GameType != ArenaGameType {
		return false
	}
	isOneVersusOne := criteria.ExpectedPlayerCount == ArenaOneVersusOnePlayerCount &&
		criteria.TeamSize == ArenaOneVersusOneTeamSize
	isTwoVersusTwo := criteria.ExpectedPlayerCount == ArenaExpectedPlayerCount &&
		criteria.TeamSize == ArenaTeamSize
	return isOneVersusOne || isTwoVersusTwo
}

func matchmakingUserIDs(req MatchmakingRequest) ([]int64, error) {
	userIDs := req.UserIDs
	if len(userIDs) == 0 {
		userIDs = []int64{req.UserID}
	}
	uniqueUserIDs := make(map[int64]struct{}, len(userIDs))
	isOwnerFound := false
	for _, userID := range userIDs {
		if userID <= 0 {
			return nil, ErrMatchmakingInvalid
		}
		if _, isFound := uniqueUserIDs[userID]; isFound {
			return nil, ErrMatchmakingInvalid
		}
		uniqueUserIDs[userID] = struct{}{}
		if userID == req.UserID {
			isOwnerFound = true
		}
	}
	if !isOwnerFound {
		return nil, ErrMatchmakingInvalid
	}
	return append([]int64(nil), userIDs...), nil
}

// Cancel removes a session only when it belongs to the authenticated user.
// Missing and already-cancelled sessions are harmless.
func (e *Matchmaking) Cancel(userID int64, sessionID uint64) bool {
	return len(e.CancelReservation(userID, sessionID)) != 0
}

// CancelReservation returns only participants in the owned search being removed.
func (e *Matchmaking) CancelReservation(userID int64, sessionID uint64) []MatchmakingSession {
	if e == nil || userID <= 0 || sessionID == 0 {
		return nil
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	reservation, isFound := e.sessions[sessionID]
	if !isFound || reservation.OwnerID != userID {
		return nil
	}
	sessions := reservation.sessions()
	e.removeReservation(reservation)
	return sessions
}

// Expire consumes exactly the named reservation if its original deadline has
// elapsed. Matched, canceled and replacement searches cannot be expired twice.
func (e *Matchmaking) Expire(sessionID uint64) (MatchmakingSession, bool) {
	if e == nil || sessionID == 0 {
		return MatchmakingSession{}, false
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	reservation, isFound := e.sessions[sessionID]
	if !isFound || !reservation.isExpiredAt(time.Now()) {
		return MatchmakingSession{}, false
	}
	e.removeReservation(reservation)
	return reservation.session(reservation.OwnerID), true
}

// IsQueued reports whether a user participates in an active reservation.
func (e *Matchmaking) IsQueued(userID int64) bool {
	if e == nil || userID <= 0 {
		return false
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	_, isFound := e.sessionByUsers[userID]
	return isFound
}
