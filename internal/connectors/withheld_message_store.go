package connectors

import (
	"context"
	"strings"
	"sync"
	"time"
)

type WithheldMessage struct {
	Platform       string
	ConversationID string
	MessageID      string
	RuleNames      []string
	WithheldAt     time.Time
}

type WithheldMessageStore interface {
	RecordWithheldMessage(ctx context.Context, message WithheldMessage) error
	WithheldMessageIDs(ctx context.Context, platform string, messageIDs []string) ([]string, error)
}

type memoryWithheldMessageStore struct {
	mutex      sync.Mutex
	messageIDs map[string]bool
}

func newMemoryWithheldMessageStore() *memoryWithheldMessageStore {
	return &memoryWithheldMessageStore{messageIDs: map[string]bool{}}
}

func withheldMessageKey(platform string, messageID string) string {
	return strings.TrimSpace(platform) + ":" + strings.TrimSpace(messageID)
}

func (store *memoryWithheldMessageStore) RecordWithheldMessage(_ context.Context, message WithheldMessage) error {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	store.messageIDs[withheldMessageKey(message.Platform, message.MessageID)] = true
	return nil
}

func (store *memoryWithheldMessageStore) WithheldMessageIDs(_ context.Context, platform string, messageIDs []string) ([]string, error) {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	withheldMessageIDs := []string{}
	for _, messageID := range messageIDs {
		if store.messageIDs[withheldMessageKey(platform, messageID)] {
			withheldMessageIDs = append(withheldMessageIDs, messageID)
		}
	}
	return withheldMessageIDs, nil
}
