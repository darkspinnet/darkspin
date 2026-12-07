package blaze

import (
	"context"
	"fmt"

	"github.com/darkspinnet/darkspin/server/blaze/tdf"
	"github.com/darkspinnet/darkspin/server/game"
)

func gamePlayerAttributeHandler(manager *game.Manager) Handler {
	return func(_ context.Context, req *Request) (*Response, error) {
		actor := requestUser(req)
		if actor == nil {
			return &Response{ErrorCode: authInvalidUser}, nil
		}
		gameID := actor.CurrentGameID()
		if gameID == 0 || fieldInteger(req.Fields, "GID") != uint64(gameID) ||
			fieldInteger(req.Fields, "PID") != uint64(actor.Account.ID) {
			return &Response{ErrorCode: gameManagerErrorPermissionDenied}, nil
		}
		instance := manager.Game(gameID)
		attributes, isFound := tdf.Find(req.Fields, "ATTR")
		if instance == nil || !isFound || attributes.Type != tdf.Map ||
			attributes.KeyType != tdf.String || attributes.ValueType != tdf.String {
			return &Response{ErrorCode: gameManagerErrorPermissionDenied}, nil
		}
		for _, attribute := range attributes.Entries {
			if attribute.Key.String != "PlaygroupKey" {
				continue
			}
			key := attribute.Value.String
			if !instance.SetPlayerPlaygroupKey(actor.Account.ID, key) {
				return &Response{ErrorCode: gameManagerErrorPermissionDenied}, nil
			}
			err := queueGameNotification(req, instance.Players(), 0x5a, []tdf.Field{
				tdf.FieldNamed("ATTR", stringMapValue(map[string]string{"PlaygroupKey": key})),
				tdf.FieldNamed("GID", tdf.IntegerValue(uint64(gameID))),
				tdf.FieldNamed("PID", tdf.IntegerValue(uint64(actor.Account.ID))),
			})
			if err != nil {
				return nil, fmt.Errorf("playerAttributeNotify: %w", err)
			}
			break
		}
		return &Response{}, nil
	}
}
