package handlers

import (
	"strings"
	"unicode"

	"github.com/shridarpatil/whatomate/internal/models"
)

// Opt-out keywords. Templates tell contacts "Reply STOP to opt out", so a
// message that is exactly one of these (ignoring case, spaces and punctuation)
// must set the contact's marketing opt-out without waiting for Meta's
// user_preferences webhook, which only fires for Meta's own "Stop promotions"
// button. A longer sentence that merely contains the word ("please stop the
// class at 5") is not an opt-out; the AI prompt can flag those with an
// opt_out action instead.
var (
	optOutKeywords = map[string]bool{
		"stop": true, "stopall": true, "unsubscribe": true, "optout": true, "stoppromotions": true,
	}
	optInKeywords = map[string]bool{
		"start": true, "unstop": true, "subscribe": true,
	}
)

// normalizeKeyword lowercases the text and keeps only letters and digits, so
// "STOP.", " stop all " and "Opt-out" compare equal to their keyword.
func normalizeKeyword(text string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(text) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// marketingKeyword reports whether the whole message is an opt-out or opt-in
// keyword. matched is false for anything else.
func marketingKeyword(text string) (optOut bool, matched bool) {
	if len(text) > 40 {
		return false, false
	}
	k := normalizeKeyword(text)
	if optOutKeywords[k] {
		return true, true
	}
	if optInKeywords[k] {
		return false, true
	}
	return false, false
}

// setMarketingOptOut stores the contact's opt-out state when it changes.
func (a *App) setMarketingOptOut(contact *models.Contact, optOut bool, source string) {
	if contact == nil || contact.MarketingOptOut == optOut {
		return
	}
	if err := a.DB.Model(contact).Update("marketing_opt_out", optOut).Error; err != nil {
		a.Log.Error("Failed to update marketing opt-out", "error", err, "contact_id", contact.ID, "opt_out", optOut, "source", source)
		return
	}
	contact.MarketingOptOut = optOut
	a.Log.Info("Marketing preference updated", "contact_id", contact.ID, "opt_out", optOut, "source", source)
}

// applyMarketingKeyword opts a contact out (STOP) or back in (START) when a
// typed message or a tapped reply button is exactly one of the keywords.
func (a *App) applyMarketingKeyword(contact *models.Contact, messageType, text string) {
	if messageType != "text" && messageType != "button_reply" {
		return
	}
	optOut, matched := marketingKeyword(text)
	if !matched {
		return
	}
	a.setMarketingOptOut(contact, optOut, "keyword")
}

// applyAIOptActions applies [[ACTION {"type":"opt_out"}]] and
// [[ACTION {"type":"opt_in"}]] markers, so the AI can honour a request made in
// a sentence ("please don't message me again"). The last one wins.
func (a *App) applyAIOptActions(contact *models.Contact, actions []map[string]any) {
	for _, act := range actions {
		switch act["type"] {
		case "opt_out":
			a.setMarketingOptOut(contact, true, "ai_action")
		case "opt_in":
			a.setMarketingOptOut(contact, false, "ai_action")
		}
	}
}
