package blaze

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/darkspinnet/darkspin/server/blaze/tdf"
	"github.com/darkspinnet/darkspin/server/party"
)

func playgroupAttributeStrings(attributeMap tdf.Value) map[string]string {
	attributes := make(map[string]string, len(attributeMap.Entries))
	for _, entry := range attributeMap.Entries {
		attributes[entry.Key.String] = entry.Value.String
	}
	return attributes
}

func playgroupAttributeHandler(service *party.Service, isMemberUpdate bool) Handler {
	return func(ctx context.Context, req *Request) (*Response, error) {
		actor := requestUser(req)
		if actor == nil {
			return &Response{ErrorCode: authInvalidUser}, nil
		}
		groupID := fieldInteger(req.Fields, "PGID")
		attributeMap := fieldValue(req.Fields, "ATTR")
		if groupID == 0 || groupID > math.MaxUint32 || attributeMap.Type != tdf.Map ||
			attributeMap.KeyType != tdf.String || attributeMap.ValueType != tdf.String {
			return &Response{ErrorCode: playgroupJoinInvalidEntity}, nil
		}
		notification := uint16(0x36)
		memberID := int64(0)
		if isMemberUpdate {
			id := fieldInteger(req.Fields, "EID")
			if id == 0 || id > math.MaxInt64 {
				return &Response{ErrorCode: playgroupJoinInvalidEntity}, nil
			}
			memberID = int64(id)
			notification = 0x4b
		}
		attributes := make(map[string]string)
		for _, entry := range attributeMap.Entries {
			// These are the public runtime keys written by build 103.
			switch {
			case isMemberUpdate && strings.EqualFold(entry.Key.String, "StayInParty"):
				attributes["StayInParty"] = entry.Value.String
			case !isMemberUpdate && strings.EqualFold(entry.Key.String, "MatchmakingStatus"):
				attributes["MatchmakingStatus"] = entry.Value.String
			case !isMemberUpdate && strings.EqualFold(entry.Key.String, "ArenaSkill"):
				attributes["ArenaSkill"] = entry.Value.String
			}
		}
		group, err := service.SetAttributes(ctx, party.AttributeRequest{PartyID: uint32(groupID),
			ActorID: actor.Account.ID, MemberID: memberID, Attributes: attributes})
		if errors.Is(err, party.ErrPartyMissing) {
			return &Response{ErrorCode: playgroupJoinNotFound}, nil
		}
		if errors.Is(err, party.ErrNotAuthorized) {
			return &Response{ErrorCode: playgroupJoinNotAuthorized}, nil
		}
		if err != nil {
			return nil, fmt.Errorf("partyAttributeSet: %w", err)
		}
		if len(attributes) == 0 {
			return &Response{}, nil
		}
		fields := []tdf.Field{tdf.FieldNamed("ATTR", stringMapValue(attributes))}
		if isMemberUpdate {
			fields = append(fields, tdf.FieldNamed("EID", tdf.IntegerValue(uint64(memberID))))
		}
		fields = append(fields, tdf.FieldNamed("PGID", tdf.IntegerValue(groupID)))
		for _, recipient := range group.Members {
			err = req.QueueUserNotification(recipient.ID, PlaygroupsComponentID, notification, fields)
			if err != nil {
				return nil, fmt.Errorf("partyAttributeNotify: %w", err)
			}
		}
		return &Response{}, nil
	}
}
