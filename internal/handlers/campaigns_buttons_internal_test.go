package handlers

import (
	"reflect"
	"testing"

	"github.com/shridarpatil/whatomate/internal/models"
)

func TestDynamicURLButtonIndexes(t *testing.T) {
	buttons := models.JSONBArray{
		map[string]any{"type": "QUICK_REPLY", "text": "Yes"},
		map[string]any{"type": "URL", "text": "Site", "url": "https://example.com/"},
		map[string]any{"type": "URL", "text": "Visit Location", "url": "https://epsilonclubs.com/{{1}}"},
	}
	if got := dynamicURLButtonIndexes(buttons); !reflect.DeepEqual(got, []string{"2"}) {
		t.Fatalf("got %v, want [2]", got)
	}
	if got := stringsJSONB(map[string]string{"0": " a ", "1": "  "}); len(got) != 1 || got["0"] != "a" {
		t.Fatalf("stringsJSONB trimmed/dropped wrong: %v", got)
	}
}
