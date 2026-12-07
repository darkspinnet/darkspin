package sporenet

import "errors"

var ErrRoomLeaveActorInvalid = errors.New("room leave actor invalid")
var ErrRoomLeaveNotFound = errors.New("room leave room not found")

type RoomLeaveRequest struct {
	User   *User
	RoomID uint32
}

type RoomLeaveResult struct {
	RoomID          uint32
	CategoryID      uint32
	MemberID        int64
	RecipientIDs    []int64
	IsMemberRemoved bool
}

// LeaveRoom removes only the authenticated profile instance from the named
// lobby. Repeated leaves succeed without notifying members a second time.
func (e *RoomManager) LeaveRoom(req RoomLeaveRequest) (RoomLeaveResult, error) {
	if req.User == nil {
		return RoomLeaveResult{}, ErrRoomLeaveActorInvalid
	}
	room := e.Room(req.RoomID)
	if room == nil {
		return RoomLeaveResult{}, ErrRoomLeaveNotFound
	}
	return room.leave(req.User), nil
}

// LeaveRooms clears every membership of the exact profile instance and
// returns the members who still need its departure in each room.
func (e *RoomManager) LeaveRooms(user *User) []RoomLeaveResult {
	if user == nil {
		return nil
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	var departures []RoomLeaveResult
	for _, room := range e.rooms {
		departure := room.leave(user)
		if departure.IsMemberRemoved {
			departures = append(departures, departure)
		}
	}
	return departures
}

func (e *Room) leave(user *User) RoomLeaveResult {
	e.mu.Lock()
	defer e.mu.Unlock()
	result := RoomLeaveResult{
		RoomID: e.ID, CategoryID: e.CategoryID,
		MemberID: user.Account.ID,
	}
	if e.users[result.MemberID] != user {
		return result
	}
	result.RecipientIDs = make([]int64, 0, len(e.users))
	for memberID := range e.users {
		result.RecipientIDs = append(result.RecipientIDs, memberID)
	}
	delete(e.users, result.MemberID)
	result.IsMemberRemoved = true
	user.mu.Lock()
	if user.RoomID == e.ID {
		user.RoomID = 0
	}
	user.mu.Unlock()
	return result
}
