package handlers

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/models"
)

// replyWithAI asks the AI for a reply to messageText (with the chat history)
// and sends it, applying any actions and handoff it asks for. It returns true
// when the message was dealt with (replied, handed off, or deliberately left
// unanswered); false means the caller may send its fallback message.
func (a *App) replyWithAI(account *models.WhatsAppAccount, contact *models.Contact, session *models.ChatbotSession, settings *models.ChatbotSettings, messageText string) bool {
	a.Log.Info("Attempting AI response", "provider", settings.AI.Provider, "model", settings.AI.Model)
	aiResponse, err := a.generateAIResponse(settings, session, messageText)
	if a.teamRepliedFromPhone(contact.ID) {
		// The team replied while the AI was writing; drop its answer.
		a.Log.Info("Team replied from the phone during AI generation, dropping AI reply", "contact", contact.PhoneNumber)
		return true
	}
	aiResponse, actions := extractAIActions(aiResponse)
	aiResponse, handoff, handoffNote := extractAIHandoff(aiResponse)
	if !handoff && aiPromisesHumanPattern.MatchString(aiResponse) {
		// The reply tells the contact a person will follow up but the
		// model left out the marker. Hand off anyway, so the promise
		// reaches a human instead of being silently dropped.
		a.Log.Info("AI reply promises a human without a handoff marker, handing off", "contact", contact.PhoneNumber)
		handoff = true
	}
	if err == nil && aiNoReplyPattern.MatchString(aiResponse) {
		// The prompt decided this message needs no answer (e.g. another
		// business's auto-reply). Send nothing, not even the fallback.
		a.Log.Info("AI chose not to reply", "contact", contact.PhoneNumber)
		return true
	}
	if err != nil {
		a.Log.Error("AI response failed", "error", err, "provider", settings.AI.Provider, "model", settings.AI.Model)
		return false
	}
	if aiResponse = trimEmptyReply(aiResponse); aiResponse == "" && !handoff {
		a.Log.Warn("AI returned empty response")
		return false
	}
	a.Log.Info("AI response generated successfully", "response_length", len(aiResponse), "handoff", handoff)
	if aiResponse != "" {
		if err := a.sendAndSaveTextMessage(account, contact, aiResponse); err != nil {
			a.Log.Error("Failed to send AI response", "error", err, "contact", contact.PhoneNumber)
		}
		a.logSessionMessage(session.ID, models.DirectionOutgoing, aiResponse, "ai_response")
	}
	a.applyAITagActions(contact, actions)
	a.applyAIOptActions(contact, actions)
	if len(actions) > 0 {
		a.DispatchWebhook(account.OrganizationID, models.WebhookEventAIAction, AIActionEventData{
			ContactID:       contact.ID.String(),
			ContactPhone:    contact.PhoneNumber,
			ContactName:     contact.ProfileName,
			WhatsAppAccount: account.Name,
			Action:          actions[0],
			Actions:         actions,
		})
	}
	if handoff {
		a.createTransferToQueueWithNotes(account, contact, models.TransferSourceAI, handoffNote)
	}
	return true
}

// catchUpWindow is how old an unanswered message may be for the catch-up to
// still answer it with a normal text: WhatsApp's customer-service window is
// 24 hours, and we keep a margin.
var catchUpWindow = 22 * time.Hour

// StartTeamQuietCatchUp answers messages the AI skipped because the team was
// replying from the phone (teamQuietPeriod) and then nobody answered. Every
// interval it finds chats whose newest message is a customer message that
// came in during a quiet period that has now ended, and lets the AI reply,
// carrying on from the team's last message.
func (a *App) StartTeamQuietCatchUp(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.runTeamQuietCatchUp(ctx)
		}
	}
}

type catchUpCandidate struct {
	MessageID      uuid.UUID
	ContactID      uuid.UUID
	OrganizationID uuid.UUID
	Account        string
	Content        string
	CreatedAt      time.Time
}

func (a *App) runTeamQuietCatchUp(ctx context.Context) {
	if teamQuietPeriod <= 0 {
		return
	}
	now := time.Now()
	var rows []catchUpCandidate
	// Newest message in the chat is incoming (nobody answered it), it came in
	// within teamQuietPeriod after a message typed on the phone (so the AI
	// stayed quiet), and no phone message has been sent since the quiet
	// period ended.
	err := a.DB.Raw(`
		SELECT m.id AS message_id, m.contact_id, m.organization_id, m.whats_app_account AS account, m.content, m.created_at
		FROM messages m
		WHERE m.direction = ? AND m.deleted_at IS NULL AND m.content <> ''
		  AND m.created_at BETWEEN ? AND ?
		  AND NOT EXISTS (SELECT 1 FROM messages x WHERE x.contact_id = m.contact_id AND x.deleted_at IS NULL
		                  AND x.created_at > m.created_at)
		  AND EXISTS (SELECT 1 FROM messages p WHERE p.contact_id = m.contact_id AND p.deleted_at IS NULL
		              AND p.direction = ? AND p.metadata->>'source' = ?
		              AND p.created_at <= m.created_at AND p.created_at > m.created_at - ?::interval)
		  AND NOT EXISTS (SELECT 1 FROM messages p WHERE p.contact_id = m.contact_id AND p.deleted_at IS NULL
		                  AND p.direction = ? AND p.metadata->>'source' = ? AND p.created_at > ?)
		LIMIT 20`,
		models.DirectionIncoming, now.Add(-catchUpWindow), now.Add(-5*time.Minute),
		models.DirectionOutgoing, messageSourceBusinessApp, teamQuietPeriod.String(),
		models.DirectionOutgoing, messageSourceBusinessApp, now.Add(-teamQuietPeriod),
	).Scan(&rows).Error
	if err != nil {
		a.Log.Error("Catch-up query failed", "error", err)
		return
	}
	for _, c := range rows {
		// Once per message, even if the reply fails or several servers run.
		key := "chatbot:catchup:" + c.MessageID.String()
		if ok, err := a.Redis.SetNX(ctx, key, "1", 48*time.Hour).Result(); err != nil || !ok {
			continue
		}
		a.catchUpOne(c)
	}
}

func (a *App) catchUpOne(c catchUpCandidate) {
	var contact models.Contact
	if err := a.DB.First(&contact, "id = ?", c.ContactID).Error; err != nil {
		return
	}
	if humanOnlyTag(contact.Tags) != "" || a.hasActiveAgentTransfer(c.OrganizationID, contact.ID) {
		return
	}
	account, err := a.resolveWhatsAppAccount(c.OrganizationID, c.Account)
	if err != nil {
		return
	}
	settings, err := a.getChatbotSettingsCached(c.OrganizationID, account.Name)
	if err != nil || !settings.IsEnabled || !settings.AI.Enabled || settings.AI.Provider == "" || settings.AI.APIKey == "" {
		return
	}
	if settings.BusinessHours.Enabled && len(settings.BusinessHours.Hours) > 0 &&
		!a.isWithinBusinessHours(settings.BusinessHours.Hours) && !settings.BusinessHours.AllowAutomatedOutside {
		return
	}
	session, _ := a.getOrCreateSession(c.OrganizationID, contact.ID, account.Name, contact.PhoneNumber, settings.SessionTimeoutMins)
	if session == nil || session.CurrentFlowID != nil {
		return // a scripted flow owns this chat
	}
	a.Log.Info("Catch-up: answering a message left unanswered after the team's quiet period", "contact", contact.PhoneNumber, "message_id", c.MessageID)
	a.replyWithAI(account, &contact, session, settings, c.Content+lateReplyNote(c.CreatedAt, time.Now()))
}

// lateReplyMarker starts the note appended to a message answered by the
// catch-up, so the AI knows it is replying late (trimCurrentMessage strips it
// when matching the message against the chat history).
const lateReplyMarker = "\n\n[Late reply note for you, not from the customer:"

func lateReplyNote(received, now time.Time) string {
	ist := time.FixedZone("IST", 5*3600+1800)
	return fmt.Sprintf("%s the customer sent this at %s and you are answering it only now, at %s, because nobody replied in between. "+
		"Begin with a short, natural sorry for the late reply. Plans the team mentioned for a time that has now passed (for example a demo 'today') may be over: "+
		"don't treat them as still upcoming. If the message is unclear, ask what they meant instead of guessing.]",
		lateReplyMarker, received.In(ist).Format("2 Jan 15:04"), now.In(ist).Format("2 Jan 15:04"))
}
