package game

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"html"
	"sort"
	"strconv"
	"strings"

	"github.com/darkspinnet/darkspin/server/sporenet"
)

const accountFeedLimit = 100

type accountFeedEntry struct {
	accountID   int64
	displayName string
	event       sporenet.UserEvent
}

func (e *API) accountFeedNode(view sporenet.UserView, isPublic bool, friendViews ...sporenet.UserView) string {
	entries := make([]accountFeedEntry, 0, len(view.Events))
	for _, event := range view.Events {
		if isPublic && !event.IsPublic {
			continue
		}
		entries = append(entries, accountFeedEntry{
			accountID: view.Account.ID, displayName: view.DisplayName, event: event,
		})
	}
	for _, friendView := range friendViews {
		for _, event := range friendView.Events {
			if !event.IsPublic {
				continue
			}
			entries = append(entries, accountFeedEntry{
				accountID: friendView.Account.ID, displayName: friendView.DisplayName, event: event,
			})
		}
	}
	sort.SliceStable(entries, func(firstIndex, secondIndex int) bool {
		return entries[firstIndex].event.OccurredAt > entries[secondIndex].event.OccurredAt
	})
	items := make([]string, 0, min(len(entries), accountFeedLimit))
	for _, entry := range entries {
		metadata, displayName := entry.event.Metadata, entry.displayName
		// The shipped profile inserts these fields into HTML text after parsing
		// the XML. Escape at that boundary as well as at the XML boundary.
		switch entry.event.MessageID {
		case sporenet.UserEventMessageFriend:
			metadata = html.EscapeString(metadata)
			displayName = html.EscapeString(displayName)
		case sporenet.UserEventMessageCreature:
			metadata = e.creatureFeedMetadata(metadata)
			if isPublic || entry.accountID != view.Account.ID {
				fields := strings.SplitN(metadata, ";", 4)
				if len(fields) != 4 {
					continue
				}
				id, err := strconv.ParseUint(fields[1], 10, 32)
				if err != nil || id == 0 {
					continue
				}
				fields[1] = profileCreatureLink(uint32(id), entry.accountID)
				metadata = strings.Join(fields, ";")
			}
		case sporenet.UserEventMessageUpgrade:
			displayName = html.EscapeString(displayName)
		}
		accountID := strconv.FormatInt(entry.accountID, 10)
		// The native feed expects a numeric ID. Keep the durable event key private.
		digest := sha256.Sum256([]byte(accountID + "/" + entry.event.Key))
		itemID := binary.LittleEndian.Uint64(digest[:8])
		items = append(items, xmlNode("item",
			xmlText("account_id", accountID), xmlText("id", strconv.FormatUint(itemID, 10)),
			xmlText("message_id", number(entry.event.MessageID)),
			xmlText("metadata", metadata),
			xmlText("name", displayName),
			xmlText("time", strconv.FormatInt(entry.event.OccurredAt, 10)),
		))
		if len(items) == accountFeedLimit {
			break
		}
	}
	return xmlNode("feed", xmlNode("items", items...))
}

func (e *API) creatureFeedMetadata(metadata string) string {
	fields := strings.SplitN(metadata, ";", 4)
	if len(fields) != 4 || fields[2] == "" || strings.Contains(fields[2], "!") || e.template == nil {
		return metadata
	}
	noun, err := strconv.ParseUint(fields[0], 10, 32)
	if err != nil {
		return metadata
	}
	template := e.template.ByNoun(uint32(noun))
	if template == nil || template.LocalizationTableID == 0 {
		return metadata
	}
	// The build-103 Web profile passes this field to retrieveLocaleString.
	// Its default table does not contain creature names.
	fields[2] = fmt.Sprintf("0x%08x!%s", template.LocalizationTableID, fields[2])
	return strings.Join(fields, ";")
}
