//go:build scenario

package tcp

import (
	"context"
	"fmt"

	"github.com/darkspinnet/darkspin/server/scenario"
)

func (e *SharedServer) DebugCommand(ctx context.Context, userID int64, identity, body string) error {
	if e == nil || e.blaze == nil {
		return scenario.ErrPartySessionMissing
	}
	err := e.blaze.DebugCommand(ctx, userID, identity, body)
	if err != nil {
		return fmt.Errorf("sharedCommand: %w", err)
	}
	return nil
}
