package handlers

import (
	"strings"
	"testing"
	"time"

	"github.com/shridarpatil/whatomate/internal/models"
)

func TestLateReplyNoteIsStrippedWhenMatchingHistory(t *testing.T) {
	received := time.Date(2026, 12, 5, 7, 35, 0, 0, time.UTC)
	msg := "Tome" + lateReplyNote(received, received.Add(7*time.Hour))
	if !strings.Contains(msg, "5 Dec 13:05") || !strings.Contains(msg, "sorry for the late reply") {
		t.Fatalf("note missing details: %q", msg)
	}
	history := []models.ChatbotSessionMessage{
		{Direction: models.DirectionOutgoing, Message: "We have free demo class today"},
		{Direction: models.DirectionIncoming, Message: "Tome"},
	}
	got := trimCurrentMessage(history, msg, 10)
	if len(got) != 1 || got[0].Message != "We have free demo class today" {
		t.Fatalf("current message not trimmed from history: %+v", got)
	}
}
