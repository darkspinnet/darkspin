//go:build scenario

package runtime

import (
	"context"
	"errors"
	"fmt"

	"github.com/darkspinnet/darkspin/server/scenario"
)

type debugCommandProvider interface {
	DebugCommand(context.Context, int64, string, string) error
}

func (e *Server) DebugCommand(ctx context.Context, userID int64, identity, body string) error {
	actor, err := e.ScenarioObservation(ctx, userID, scenario.Authenticated)
	if err != nil {
		return fmt.Errorf("commandAuth: %w", err)
	}
	if actor.Outcome != scenario.Passed || actor.SessionID != identity || identity == "" {
		return errors.New("scenario command requires the current owned login")
	}
	providers := make([]debugCommandProvider, 0, len(e.blazeServers)+len(e.sharedTCPServers))
	for _, provider := range e.blazeServers {
		providers = append(providers, provider)
	}
	for _, provider := range e.sharedTCPServers {
		providers = append(providers, provider)
	}
	for _, provider := range providers {
		err = provider.DebugCommand(ctx, userID, identity, body)
		if errors.Is(err, scenario.ErrPartySessionMissing) {
			continue
		}
		if err != nil {
			return fmt.Errorf("commandSend: %w", err)
		}
		return nil
	}
	return errors.New("scenario command login unavailable")
}
