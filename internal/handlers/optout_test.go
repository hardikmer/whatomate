package handlers

import (
	"testing"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/config"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// =============================================================================
// marketingKeyword — the whole message must be the keyword
// =============================================================================

func TestMarketingKeyword_OptOut(t *testing.T) {
	for _, text := range []string{"STOP", "stop", " Stop. ", "stop!", "STOP ALL", "stopall", "Unsubscribe", "opt out", "Opt-out", "OPTOUT", "Stop promotions"} {
		optOut, matched := marketingKeyword(text)
		assert.True(t, matched, "should match: %q", text)
		assert.True(t, optOut, "should opt out: %q", text)
	}
}

func TestMarketingKeyword_OptIn(t *testing.T) {
	for _, text := range []string{"START", "start", "Unstop", " subscribe "} {
		optOut, matched := marketingKeyword(text)
		assert.True(t, matched, "should match: %q", text)
		assert.False(t, optOut, "should opt in: %q", text)
	}
}

func TestMarketingKeyword_SentencesDoNotMatch(t *testing.T) {
	for _, text := range []string{
		"please stop the class at 5",
		"when does the batch start",
		"Start date?",
		"stop sending me the link, I already have it",
		"can we start on Monday",
		"I want to subscribe to the weekend batch",
		"non stop fun",
		"",
		"ok",
		"stop stop stop stop stop stop stop stop stop stop", // longer than a keyword message
	} {
		_, matched := marketingKeyword(text)
		assert.False(t, matched, "should not match: %q", text)
	}
}

// =============================================================================
// applyMarketingKeyword / applyAIOptActions — stored on the contact
// =============================================================================

func optOutOf(t *testing.T, app *App, id uuid.UUID) bool {
	t.Helper()
	var c models.Contact
	require.NoError(t, app.DB.First(&c, "id = ?", id).Error)
	return c.MarketingOptOut
}

func TestApplyMarketingKeyword_StopThenStart(t *testing.T) {
	app := newProcessorTestApp(t)
	org, _ := createProcessorTestOrg(t, app)
	contact := testutil.CreateTestContact(t, app.DB, org.ID)

	app.applyMarketingKeyword(contact, "text", "please stop the class at 5")
	assert.False(t, optOutOf(t, app, contact.ID), "a sentence is not an opt-out")

	app.applyMarketingKeyword(contact, "image", "STOP")
	assert.False(t, optOutOf(t, app, contact.ID), "a caption on a photo is not an opt-out")

	app.applyMarketingKeyword(contact, "text", "STOP")
	assert.True(t, optOutOf(t, app, contact.ID))
	assert.True(t, contact.MarketingOptOut, "the in-memory contact follows")

	app.applyMarketingKeyword(contact, "button_reply", "Start")
	assert.False(t, optOutOf(t, app, contact.ID), "START opts back in")
}

func TestApplyAIOptActions(t *testing.T) {
	app := newProcessorTestApp(t)
	org, _ := createProcessorTestOrg(t, app)
	contact := testutil.CreateTestContact(t, app.DB, org.ID)

	app.applyAIOptActions(contact, []map[string]any{{"type": "demo_booked"}, {"type": "add_tag", "tag": "x"}})
	assert.False(t, optOutOf(t, app, contact.ID), "other actions leave it alone")

	app.applyAIOptActions(contact, []map[string]any{{"type": "opt_out"}})
	assert.True(t, optOutOf(t, app, contact.ID))

	app.applyAIOptActions(contact, []map[string]any{{"type": "opt_in"}})
	assert.False(t, optOutOf(t, app, contact.ID))
}

// The real inbound path: a contact who types STOP is opted out even though no
// chatbot is configured for the account (the message still reaches the team).
func TestProcessIncomingMessageFull_StopOptsOut(t *testing.T) {
	app := newProcessorTestApp(t)
	if app.Redis == nil {
		t.Skip("TEST_REDIS_URL not set, skipping inbound path test")
	}
	app.Config = &config.Config{}
	org, account := createProcessorTestOrg(t, app)
	phone := "9199" + uuid.New().String()[:8]
	phone = normalizeDigits(phone)

	send := func(body string) {
		msg := IncomingTextMessage{From: phone, ID: "wamid.test_" + uuid.New().String()[:12], Type: "text"}
		msg.Text = &struct {
			Body string `json:"body"`
		}{Body: body}
		app.processIncomingMessageFull(account.PhoneID, msg, "Parent")
	}
	find := func() models.Contact {
		var c models.Contact
		require.NoError(t, app.DB.Where("organization_id = ? AND phone_number LIKE ?", org.ID, "%"+phone).First(&c).Error)
		return c
	}

	send("Hi, is the demo on Sunday?")
	assert.False(t, find().MarketingOptOut)

	send("Stop")
	assert.True(t, find().MarketingOptOut, "STOP on the real inbound path opts the contact out")

	send("thanks")
	assert.True(t, find().MarketingOptOut, "an ordinary message does not opt back in")

	send("START")
	assert.False(t, find().MarketingOptOut)

	var saved int64
	require.NoError(t, app.DB.Model(&models.Message{}).Where("contact_id = ?", find().ID).Count(&saved).Error)
	assert.Equal(t, int64(4), saved, "every message is still saved for the team")
}

// normalizeDigits keeps digits only (uuid fragments contain letters).
func normalizeDigits(s string) string {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		if r >= '0' && r <= '9' {
			out = append(out, r)
		} else {
			out = append(out, rune('0'+(r%10)))
		}
	}
	return string(out)
}
