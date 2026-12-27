package game

import (
	"context"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/darkspinnet/darkspin/server/sporenet"
)

type ClientPresence interface {
	ClientPresenceLevel(userID int64) uint64
}

func (e *API) searchSocialAccounts(writer http.ResponseWriter, request *http.Request, actor *sporenet.User, values url.Values) {
	directory, isAvailable := e.userManager.(interface {
		SocialAccounts(context.Context, *sporenet.User) ([]sporenet.SocialAccount, error)
	})
	if actor == nil || !isAvailable {
		writeXML(writer, http.StatusOK, xmlResponse(false))
		return
	}
	accounts, err := directory.SocialAccounts(request.Context(), actor)
	if err != nil {
		if e.logger != nil {
			e.logger.Printf("Account search directory failed user=%d: %v", actor.AccountID(), err)
		}
		writeXML(writer, http.StatusOK, xmlResponse(false))
		return
	}
	actorID := actor.AccountID()
	terms := strings.ToLower(strings.TrimSpace(values.Get("terms")))
	matches := make([]sporenet.SocialAccount, 0)
	presenceLevels := make(map[int64]uint64)
	for _, account := range accounts {
		if account.ID == actorID || !strings.Contains(strings.ToLower(account.DisplayName), terms) {
			continue
		}
		matches = append(matches, account)
		if account.IsOnline {
			presenceLevels[account.ID] = 2
			if e.clientPresence != nil {
				presenceLevel := e.clientPresence.ClientPresenceLevel(account.ID)
				if presenceLevel >= 2 && presenceLevel <= 7 {
					presenceLevels[account.ID] = presenceLevel
				}
			}
		}
	}
	isPresenceSorted := strings.EqualFold(values.Get("sort"), "presence_level")
	sort.Slice(matches, func(left, right int) bool {
		if isPresenceSorted {
			leftPresence := presenceLevels[matches[left].ID]
			rightPresence := presenceLevels[matches[right].ID]
			if leftPresence != rightPresence {
				return leftPresence > rightPresence
			}
		}
		leftName := strings.ToLower(matches[left].DisplayName)
		rightName := strings.ToLower(matches[right].DisplayName)
		if leftName == rightName {
			return matches[left].ID < matches[right].ID
		}
		return leftName < rightName
	})
	start := 0
	parsedStart, startErr := strconv.Atoi(values.Get("start"))
	if startErr == nil && parsedStart > 0 {
		start = min(parsedStart, len(matches))
	}
	count := 10
	parsedCount, countErr := strconv.Atoi(values.Get("count"))
	if countErr == nil && parsedCount > 0 {
		count = parsedCount
	}
	end := start + min(count, len(matches)-start)
	nodes := make([]string, 0, end-start)
	for _, account := range matches[start:end] {
		accountID := strconv.FormatInt(account.ID, 10)
		nodes = append(nodes, xmlNode("account",
			xmlText("blaze_id", accountID),
			xmlText("account_id", accountID),
			xmlText("name", account.DisplayName),
			xmlText("avatar_id", number(account.AvatarID)),
			xmlText("level", number(account.Level)),
			xmlText("presence_level", number(presenceLevels[account.ID])),
		))
	}
	writeXML(writer, http.StatusOK, xmlResponse(true,
		xmlText("total", strconv.Itoa(len(matches))),
		xmlNode("accounts", nodes...),
	))
}
