package postgres

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/connectors"
)

func TestAWithheldMessageIsFoundAgainByItsPlatformAndID(t *testing.T) {
	database := openLLMCallTestDatabase(t)
	repository := NewWithheldMessageRepository(database)
	t.Cleanup(func() {
		database.SQL.ExecContext(context.Background(), `DELETE FROM withheld_message WHERE message_id LIKE 'withheld-test-%'`)
	})
	withheld := connectors.WithheldMessage{Platform: "buzz", ConversationID: "conversation-1", MessageID: "withheld-test-1", RuleNames: []string{"계약 금액"}, WithheldAt: time.Now()}
	if errorValue := repository.RecordWithheldMessage(context.Background(), withheld); errorValue != nil {
		t.Fatal(errorValue)
	}
	if errorValue := repository.RecordWithheldMessage(context.Background(), withheld); errorValue != nil {
		t.Fatalf("recording the same message twice failed: %v", errorValue)
	}

	found, errorValue := repository.WithheldMessageIDs(context.Background(), "buzz", []string{"withheld-test-1", "withheld-test-2"})
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if !slices.Equal(found, []string{"withheld-test-1"}) {
		t.Fatalf("expected only the withheld message, got %v", found)
	}
	elsewhere, errorValue := repository.WithheldMessageIDs(context.Background(), "slack", []string{"withheld-test-1"})
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if len(elsewhere) != 0 {
		t.Fatalf("a message withheld on one platform was found on another: %v", elsewhere)
	}
}
