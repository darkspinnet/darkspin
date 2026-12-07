package blaze

import (
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/blaze/tdf"
	"github.com/darkspinnet/darkspin/server/chat"
	"github.com/darkspinnet/darkspin/server/party"
	"github.com/darkspinnet/darkspin/server/sporenet"
)

func forwardPartyInviteStatus(req *Request, actor *sporenet.User, target chat.Target, partyService *party.Service) (*Response, error) {
	messageType, isTypeFound := tdf.Find(req.Fields, "TYPE")
	address, isAddressFound := tdf.Find(req.Fields, "TARG")
	body, isFound := messagingBody(req.Fields)
	if !isTypeFound || messageType.Type != tdf.Integer || messageType.Integer != 0 ||
		!isAddressFound || address.ObjectID[0] != uint64(UserSessionComponentID) || address.ObjectID[1] != userSessionObjectType ||
		!isFound || len(body) != 1 || body[0] < '0' || body[0] > '6' ||
		target.Scope != chat.ScopeDirect || target.ID == 0 || target.ID > math.MaxInt64 || partyService == nil {
		return &Response{ErrorCode: messagingErrorTargetType}, nil
	}
	actorID, targetID := actor.AccountID(), int64(target.ID)
	if actorID == targetID || req.Session == nil || req.Session.server == nil ||
		len(req.Session.server.sessionsForUser(targetID)) == 0 {
		return &Response{ErrorCode: messagingErrorTargetNotFound}, nil
	}
	var isAuthorized bool
	switch body[0] {
	case '3':
		isAuthorized = partyService.SharesParty(actorID, targetID)
	case '6':
		isAuthorized = partyService.CloseInvitation(actorID, targetID)
	default:
		isAuthorized = partyService.CloseInvitation(targetID, actorID)
	}
	if !isAuthorized {
		return &Response{ErrorCode: messagingErrorTargetNotFound}, nil
	}
	payload := []tdf.Field{
		tdf.FieldNamed("TYPE", tdf.IntegerValue(0)),
		tdf.FieldNamed("TARG", tdf.Value{Type: tdf.ObjectID, ObjectID: [3]uint64{
			uint64(UserSessionComponentID), userSessionObjectType, target.ID,
		}}),
		tdf.FieldNamed("ATTR", tdf.MapValue(tdf.Integer, tdf.String,
			tdf.MapEntry{Key: tdf.IntegerValue(messagingBodyAttribute), Value: tdf.StringValue(body)})),
	}
	notification := []tdf.Field{
		tdf.FieldNamed("FLAG", tdf.IntegerValue(0)),
		tdf.FieldNamed("MGID", tdf.IntegerValue(nextSystemMessageID.Add(1))),
		tdf.FieldNamed("NAME", tdf.StringValue(actor.View().DisplayName)),
		tdf.FieldNamed("PYLD", tdf.StructValue(payload...)),
		tdf.FieldNamed("SRCE", tdf.Value{Type: tdf.ObjectID, ObjectID: [3]uint64{
			uint64(UserSessionComponentID), userSessionObjectType, uint64(actorID),
		}}),
		tdf.FieldNamed("TIME", tdf.IntegerValue(uint64(time.Now().Unix()))),
	}
	err := req.QueueUserNotification(targetID, MessagingComponentID, 0x01, notification)
	if err != nil {
		return nil, fmt.Errorf("inviteStatusNotify: %w", err)
	}
	messageGroup, messageIDs := messagingAttributeIDs(req.Fields)
	return &Response{Fields: []tdf.Field{
		tdf.FieldNamed("MGID", tdf.IntegerValue(messageGroup)),
		tdf.FieldNamed("MIDS", tdf.ListValue(tdf.Integer, messageIDs...)),
	}}, nil
}
