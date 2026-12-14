//go:build scenario

package blaze

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/darkspinnet/darkspin/server/blaze/tdf"
	"github.com/darkspinnet/darkspin/server/scenario"
	"github.com/darkspinnet/darkspin/server/sporenet"
)

// DebugCommand uses the live loopback login's normal handler and authorization.
// Only a missing session before dispatch permits trying a different listener.
func (e *Server) DebugCommand(ctx context.Context, userID int64, identity, body string) error {
	verb, isCommand := messagingCommandName(body)
	if !isCommand || !strings.HasPrefix(body, "/") || len(body) > 4096 || strings.ContainsAny(body, "\r\n\x00\x1f") {
		return errors.New("expected one slash command")
	}
	actor, err := e.debugPartySession(ctx, userID, identity)
	if err != nil {
		return fmt.Errorf("commandActor: %w", err)
	}
	err = actor.lockOperation(ctx)
	if err != nil {
		return fmt.Errorf("commandLock: %w", err)
	}
	defer actor.operationMutex.Unlock()
	current, err := e.debugPartySession(ctx, userID, identity)
	if err != nil {
		return fmt.Errorf("commandRecheck: %w", err)
	}
	if current != actor {
		return errors.New("command login changed")
	}
	component, isFound := e.registry.Component(MessagingComponentID)
	handler := component.Commands[0x01]
	if !isFound || handler == nil {
		return errors.New("messaging handler unavailable")
	}
	req := &Request{Session: actor, Component: MessagingComponentID, Command: 0x01, Fields: []tdf.Field{
		tdf.FieldNamed("ATTR", tdf.MapValue(tdf.Integer, tdf.String,
			tdf.MapEntry{Key: tdf.IntegerValue(messagingBodyAttribute), Value: tdf.StringValue(body)})),
		tdf.FieldNamed("TARG", tdf.Value{Type: tdf.ObjectID, ObjectID: [3]uint64{
			uint64(UserSessionComponentID), userSessionObjectType, uint64(userID)}}),
		tdf.FieldNamed("TYPE", tdf.IntegerValue(messagingChatType)),
	}}
	req.ownedPartyUsers = map[int64]bool{userID: true}
	response, err := executeDebugPartyHandler(ctx, handler, req)
	if err != nil {
		return fmt.Errorf("commandDispatch: %w", err)
	}
	if response == nil || response.ErrorCode != ErrorNone {
		return fmt.Errorf("messaging rejected %s", verb)
	}
	// Deliver queued notifications without fabricating a client RPC response.
	err = actor.deliverDebugParty(ctx, req, &scenario.PartyResult{})
	if err != nil {
		return fmt.Errorf("commandNotify: %w", err)
	}
	return nil
}

// This is queue evidence, not proof of client receipt or rendered chat text.
// Only scenario binaries retain exact command/reply text in their owned log.
func recordScenarioCommandReply(req *Request, user *sporenet.User, reply string) {
	if req == nil || req.Session == nil || req.Session.server == nil || req.Session.server.logger == nil || user == nil {
		return
	}
	body, isBodyFound := messagingBody(req.Fields)
	if !isBodyFound {
		return
	}
	command, isCommand := messagingCommandName(body)
	if !isCommand {
		return
	}
	fields := strings.Fields(body)
	fields[0] = command
	normalizedBody := strings.Join(fields, " ")
	if len(normalizedBody) > 4096 || len(reply) > 16384 {
		req.Session.server.logger.Printf("Scenario command reply exceeds observation bound")
		return
	}
	event := struct {
		UserID    int64  `json:"user_id"`
		SessionID uint32 `json:"session_id"`
		Command   string `json:"command"`
		Body      string `json:"body"`
		Reply     string `json:"reply"`
	}{user.Account.ID, req.Session.ID, command, normalizedBody, reply}
	payload, err := json.Marshal(event)
	if err != nil {
		req.Session.server.logger.Printf("Scenario command reply marshal failed: %v", err)
		return
	}
	req.Session.server.logger.Printf("ScenarioCommandReply %s", payload)
}
