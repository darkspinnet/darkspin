package blaze

import (
	"context"
	"fmt"

	"github.com/darkspinnet/darkspin/server/sporenet"
)

type roomDepartureLogout interface {
	LogoutWithRoomDepartures(context.Context, *sporenet.User) ([]sporenet.RoomLeaveResult, error)
}

type roomDisconnect struct {
	roomManager *sporenet.RoomManager
	servers     []*Server
}

// UseRoomDisconnect binds room lifetime to authenticated Blaze sessions across
// all configured listeners, including listeners shared with HTTP.
func (e *Registry) UseRoomDisconnect(roomManager *sporenet.RoomManager, servers []*Server) {
	e.mu.Lock()
	e.roomDisconnect = &roomDisconnect{roomManager: roomManager, servers: append([]*Server(nil), servers...)}
	e.mu.Unlock()
}

// PublishRoomDepartures sends account-side logout events to the live lobby.
func (e *Registry) PublishRoomDepartures(departures []sporenet.RoomLeaveResult) {
	e.mu.RLock()
	owner := e.roomDisconnect
	e.mu.RUnlock()
	if owner != nil {
		owner.publish(departures)
	}
}

// The caller holds the same lifecycle gate used by replacement authentication.
func (e *Registry) prepareDisconnectedRoomLeaves(session *Session) (*roomDisconnect, []sporenet.RoomLeaveResult) {
	user := requestUser(&Request{Session: session})
	if user == nil {
		return nil, nil
	}
	e.mu.RLock()
	owner := e.roomDisconnect
	e.mu.RUnlock()
	if owner == nil || owner.roomManager == nil {
		return nil, nil
	}
	for _, server := range owner.servers {
		if len(server.sessionsForUser(user.Account.ID)) != 0 {
			return nil, nil
		}
	}
	return owner, owner.roomManager.LeaveRooms(user)
}

func (e *roomDisconnect) publish(departures []sporenet.RoomLeaveResult) {
	notifications, err := roomDepartureNotifications(departures, e.servers)
	if err != nil && len(e.servers) != 0 {
		e.servers[0].logger.Printf("Room departures projection failed: %v", err)
	}
	for _, notification := range notifications {
		target := notification.session
		target.traceFrame("out", notification.frame)
		sendErr := target.send(notification.frame)
		if sendErr != nil {
			target.server.logger.Printf("Room departure notification failed session=%d: %v", target.ID, sendErr)
		}
	}
}

func queueLogoutRoomDepartures(req *Request, departures []sporenet.RoomLeaveResult) error {
	if len(departures) == 0 || req.Session.server == nil {
		return nil
	}
	registry := req.Session.server.registry
	registry.mu.RLock()
	owner := registry.roomDisconnect
	registry.mu.RUnlock()
	servers := []*Server{req.Session.server}
	if owner != nil {
		servers = owner.servers
	}
	notifications, err := roomDepartureNotifications(departures, servers)
	req.targetedNotifications = append(req.targetedNotifications, notifications...)
	if err != nil {
		return fmt.Errorf("logoutRoomNotify: %w", err)
	}
	return nil
}

func roomDepartureNotifications(departures []sporenet.RoomLeaveResult, servers []*Server) ([]targetedNotification, error) {
	var notifications []targetedNotification
	for _, departure := range departures {
		frame, err := encodeNotification(RoomsComponentID, 0x33, roomMemberLeftFields(departure))
		if err != nil {
			return notifications, fmt.Errorf("roomDeparture[%d]: %w", departure.RoomID, err)
		}
		for _, recipientID := range departure.RecipientIDs {
			if recipientID == departure.MemberID {
				continue
			}
			for _, server := range servers {
				for _, session := range server.sessionsForUser(recipientID) {
					notifications = append(notifications, targetedNotification{session: session, frame: frame})
				}
			}
		}
	}
	return notifications, nil
}
