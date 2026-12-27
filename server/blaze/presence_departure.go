package blaze

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/blaze/tdf"
	"github.com/darkspinnet/darkspin/server/databuffer"
)

type presenceNotification struct {
	userID  int64
	command uint16
	flags   uint64
}

func summarizePresenceNotification(frame Frame) presenceNotification {
	if frame.Type != Notification || frame.Component != UserSessionComponentID {
		return presenceNotification{}
	}
	switch frame.Command {
	case userSessionUserAdded, userSessionUserUpdated, userSessionUserRemoved, userSessionExtendedData:
	default:
		return presenceNotification{}
	}
	fields, err := tdf.Decode(databuffer.FromBytes(frame.Payload))
	if err != nil {
		return presenceNotification{}
	}
	presence := presenceNotification{command: frame.Command}
	switch frame.Command {
	case userSessionUserAdded:
		user, isFound := tdf.Find(fields, "USER")
		if isFound && user.Type == tdf.Struct {
			presence.userID = int64(fieldInteger(user.Fields, "ID"))
		}
	case userSessionUserUpdated:
		presence.userID = int64(fieldInteger(fields, "ID"))
		presence.flags = fieldInteger(fields, "FLGS")
	case userSessionUserRemoved:
		presence.userID = int64(fieldInteger(fields, "BUID"))
	case userSessionExtendedData:
		presence.userID = int64(fieldInteger(fields, "USID"))
	}
	return presence
}

func (e *Server) presenceServers() []*Server {
	e.registry.mu.RLock()
	owner := e.registry.roomDisconnect
	e.registry.mu.RUnlock()
	if owner == nil {
		return []*Server{e}
	}
	return owner.servers
}

func (e *Server) isPresenceUserOnline(userID int64) bool {
	servers := e.presenceServers()
	e.registry.presenceMutex.Lock()
	defer e.registry.presenceMutex.Unlock()
	for _, server := range servers {
		server.mu.Lock()
		isPresent := len(server.sessionsByUser[userID]) != 0
		server.mu.Unlock()
		if isPresent {
			return true
		}
	}
	return false
}

func (e *Session) hasSavedPresenceSubscription(userID int64) bool {
	user := requestUser(&Request{Session: e})
	return user != nil && user.HasAssociationMember(userID)
}

// Check queued presence work inside the recipient's ordered write fence.
// A departed peer cannot become visible again from a stale snapshot.
func (e *Session) canSendPresenceNotification(presence presenceNotification) bool {
	if presence.userID <= 0 || e.server == nil {
		return true
	}
	isOnline := e.server.isPresenceUserOnline(presence.userID)
	switch presence.command {
	case userSessionUserAdded:
		return isOnline || e.hasSavedPresenceSubscription(presence.userID)
	case userSessionUserUpdated:
		// Build 103 announces each friend update even when its flags are identical.
		flags, isKnown := e.presenceFlagsByUser[presence.userID]
		if isKnown && flags == presence.flags {
			return false
		}
		if presence.flags&2 != 0 {
			return isOnline
		}
		_, isSubscribed := e.presenceSubscriptions[presence.userID]
		return !isOnline && isSubscribed
	case userSessionUserRemoved:
		_, isSubscribed := e.presenceSubscriptions[presence.userID]
		return !isOnline && isSubscribed && !e.hasSavedPresenceSubscription(presence.userID)
	case userSessionExtendedData:
		return isOnline
	default:
		return true
	}
}

func (e *Session) recordPresenceNotification(presence presenceNotification) {
	if presence.userID <= 0 || e.server == nil {
		return
	}
	if presence.command == userSessionUserAdded {
		if e.presenceSubscriptions == nil {
			e.presenceSubscriptions = make(map[int64]struct{})
		}
		e.presenceSubscriptions[presence.userID] = struct{}{}
	}
	if presence.command == userSessionUserRemoved {
		delete(e.presenceSubscriptions, presence.userID)
		delete(e.presenceFlagsByUser, presence.userID)
	}
	if presence.command == userSessionUserUpdated {
		if e.presenceFlagsByUser == nil {
			e.presenceFlagsByUser = make(map[int64]uint64)
		}
		e.presenceFlagsByUser[presence.userID] = presence.flags
	}
}

func (e *Server) publishPresenceDeparture(userID int64) {
	notifications, err := e.presenceDepartureNotifications(userID)
	if err != nil {
		e.logger.Printf("Blaze presence departure projection failed user=%d: %v", userID, err)
		return
	}
	for _, notification := range notifications {
		target := notification.session
		target.traceFrame("out", notification.frame)
		err := target.send(notification.frame)
		if err != nil {
			target.server.logger.Printf("Blaze presence departure failed user=%d recipient_session=%d: %v", userID, target.ID, err)
		}
	}
}

func (e *Server) presenceDepartureNotifications(userID int64) ([]targetedNotification, error) {
	if e.isPresenceUserOnline(userID) {
		return nil, nil
	}
	offline, err := encodeNotification(UserSessionComponentID, userSessionUserUpdated, userOfflineNotificationFields(userID))
	if err != nil {
		return nil, fmt.Errorf("presenceOffline: %w", err)
	}
	removed, err := encodeNotification(UserSessionComponentID, userSessionUserRemoved, []tdf.Field{
		tdf.FieldNamed("BUID", tdf.IntegerValue(uint64(userID))),
	})
	if err != nil {
		return nil, fmt.Errorf("presenceRemoved: %w", err)
	}
	var notifications []targetedNotification
	for _, server := range e.presenceServers() {
		server.mu.Lock()
		for _, session := range server.sessions {
			if session.userID != 0 && session.userID != userID {
				notifications = append(notifications,
					targetedNotification{session: session, frame: offline},
					targetedNotification{session: session, frame: removed},
				)
			}
		}
		server.mu.Unlock()
	}
	return notifications, nil
}
