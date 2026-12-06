package game

import (
	"net/url"
	"strconv"

	"github.com/darkspinnet/darkspin/server/sporenet"
)

// logEditorRequest allowlists numeric diagnostics rather than logging forms,
// which can carry credentials, screenshots and large creature stat payloads.
func (e *API) logEditorRequest(method, outcome string, user *sporenet.User, fields url.Values) {
	if e.logger == nil {
		return
	}
	userID := int64(0)
	dna := uint32(0)
	if user != nil {
		view := user.View()
		userID, dna = view.Account.ID, view.Account.DNA
	}
	cost, costErr := strconv.ParseInt(fields.Get("cost"), 10, 32)
	isCostValid := costErr == nil
	if costErr != nil {
		// Presence and validity distinguish missing, malformed and zero cost.
		cost = 0
	}
	e.logger.Printf("editor_request method=%s outcome=%s user_id=%d creature_id=%d dna_observed=%d is_cost_present=%t is_cost_valid=%t cost=%d is_large_present=%t is_thumb_present=%t is_parts_present=%t",
		method, outcome, userID, parseUint32(fields.Get("id")), dna,
		fields.Has("cost"), isCostValid, cost, fields.Get("large") != "", fields.Get("thumb") != "", fields.Has("parts"))
}
