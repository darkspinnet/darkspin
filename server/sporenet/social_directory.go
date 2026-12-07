package sporenet

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// SocialAccount is the directory projection for authenticated social requests.
type SocialAccount struct {
	ID          int64
	DisplayName string
	AvatarID    uint32
	Level       uint32
	IsOnline    bool
}

func (e *UserManager) SocialAccounts(ctx context.Context, actor *User) ([]SocialAccount, error) {
	err := contextError(ctx)
	if err != nil {
		return nil, fmt.Errorf("socialContext: %w", err)
	}
	if e == nil || actor == nil || e.UserByID(actor.AccountID()) != actor {
		return nil, fmt.Errorf("socialActor: %w", ErrInvalidUser)
	}
	directory, isAvailable := e.repository.(UserIdentityRepository)
	if !isAvailable {
		return nil, errors.New("profile directory unavailable")
	}
	identities, err := directory.ListIdentities(ctx)
	if err != nil {
		return nil, fmt.Errorf("socialDirectory: %w", err)
	}
	accounts := make([]SocialAccount, 0, len(identities))
	for _, identity := range identities {
		account := SocialAccount{ID: identity.ID, DisplayName: identity.DisplayName,
			AvatarID: identity.AvatarID, Level: identity.Level}
		active := e.UserByID(identity.ID)
		if active != nil {
			active.mu.RLock()
			account.DisplayName = active.DisplayName
			account.AvatarID = active.Account.AvatarID
			account.Level = active.Account.Level
			account.IsOnline = true
			active.mu.RUnlock()
		}
		// The shipped social UI inserts persona names into innerHTML. Exclude
		// legacy names that can introduce markup in search and friend rows.
		if account.ID <= 0 || strings.TrimSpace(account.DisplayName) == "" || strings.Contains(account.DisplayName, "<") {
			continue
		}
		accounts = append(accounts, account)
	}
	return accounts, nil
}
