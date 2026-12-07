package sporenet

import (
	"errors"
	"fmt"
)

var ErrLobbyCategoryMissing = errors.New("lobby category missing")
var ErrLobbyRoomMissing = errors.New("lobby room missing")
var ErrLobbyFull = errors.New("lobby full")

type RoomJoinRequest struct {
	User       *User
	RoomID     uint32
	CategoryID uint32
}

type RoomJoinResult struct {
	Room     *Room
	Category *RoomCategory
	View     *RoomView
}

// The client sends a zero room ID to request a place in a regional lobby.
// Hold the manager lock through selection and admission so simultaneous
// arrivals can share one expansion and retries find their existing room.
func (e *RoomManager) JoinRoom(req RoomJoinRequest) (RoomJoinResult, error) {
	if req.User == nil {
		return RoomJoinResult{}, errors.New("lobby user missing")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	room := e.rooms[req.RoomID]
	if req.RoomID != 0 && room == nil {
		return RoomJoinResult{}, ErrLobbyRoomMissing
	}
	categoryID := req.CategoryID
	if room != nil {
		room.mu.RLock()
		assignedID := room.CategoryID
		room.mu.RUnlock()
		if assignedID != 0 {
			if categoryID != 0 && categoryID != assignedID {
				return RoomJoinResult{}, ErrLobbyRoomMissing
			}
			categoryID = assignedID
		}
	}
	if categoryID == 0 {
		categoryID = 1
	}
	category := e.categories[categoryID]
	if category == nil {
		return RoomJoinResult{}, ErrLobbyCategoryMissing
	}
	if room == nil {
		room = e.availableLobbyLocked(categoryID, req.User.Account.ID)
	}
	if room == nil || !room.AddUser(req.User) {
		return RoomJoinResult{}, ErrLobbyFull
	}
	room.SetCategory(category)
	if category.ViewID == 0 {
		viewID := nextMapID(e.views)
		e.views[viewID] = &RoomView{ID: viewID, Name: fmt.Sprintf("Lobby View #%d", viewID)}
		category.ViewID = viewID
	}
	return RoomJoinResult{Room: room, Category: e.categorySnapshotLocked(categoryID), View: e.views[category.ViewID]}, nil
}

func (e *RoomManager) availableLobbyLocked(categoryID uint32, accountID int64) *Room {
	var available *Room
	count := 0
	for _, room := range e.rooms {
		room.mu.RLock()
		isCategory := room.CategoryID == categoryID
		isMember := room.users[accountID] != nil
		isAvailable := uint32(len(room.users)) < room.Capacity
		room.mu.RUnlock()
		if !isCategory {
			continue
		}
		if isMember {
			return room
		}
		count++
		if isAvailable && (available == nil || room.ID < available.ID) {
			available = room
		}
	}
	if available != nil || count >= lobbyRoomLimit {
		return available
	}
	id := nextMapID(e.rooms)
	room := &Room{ID: id, CategoryID: categoryID, Name: fmt.Sprintf("Lobby #%d", id),
		Capacity: lobbyRoomCapacity, users: make(map[int64]*User)}
	e.rooms[id] = room
	return room
}
