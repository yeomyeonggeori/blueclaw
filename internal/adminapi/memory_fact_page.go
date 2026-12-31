package adminapi

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/yeomyeonggeori/bluememo"

	"github.com/yeomyeonggeori/blueclaw/internal/memory"
)

var errMemoryFactCursor = errors.New("cursor is not one a previous list of facts gave")

type readableFact struct {
	bluememo.Memory
	scope memory.Scope
	store *bluememo.Store
}

type memoryFactPosition struct {
	CreatedAt time.Time `json:"createdAt"`
	FactID    string    `json:"factID"`
}

type memoryFactPage struct {
	facts      []readableFact
	nextCursor string
}

func (fact readableFact) position() memoryFactPosition {
	return memoryFactPosition{CreatedAt: fact.CreatedAt.Round(0), FactID: fact.MemoryID}
}

func compareNewestFactFirst(left memoryFactPosition, right memoryFactPosition) int {
	return cmp.Or(right.CreatedAt.Compare(left.CreatedAt), cmp.Compare(left.FactID, right.FactID))
}

func pageOfFacts(facts []readableFact, cursor string, limitValue string) (memoryFactPage, error) {
	remaining, errorValue := factsAfterCursor(facts, cursor)
	if errorValue != nil {
		return memoryFactPage{}, errorValue
	}
	limit := parseNonNegativeInteger(limitValue)
	if limit == 0 || len(remaining) <= limit {
		return memoryFactPage{facts: remaining}, nil
	}
	document, _ := json.Marshal(remaining[limit-1].position())
	return memoryFactPage{facts: remaining[:limit], nextCursor: base64.RawURLEncoding.EncodeToString(document)}, nil
}

func factsAfterCursor(facts []readableFact, cursor string) ([]readableFact, error) {
	if strings.TrimSpace(cursor) == "" {
		return facts, nil
	}
	after, errorValue := memoryFactPositionOf(cursor)
	if errorValue != nil {
		return nil, errorValue
	}
	start := slices.IndexFunc(facts, func(fact readableFact) bool {
		return compareNewestFactFirst(after, fact.position()) < 0
	})
	if start < 0 {
		return []readableFact{}, nil
	}
	return facts[start:], nil
}

func memoryFactPositionOf(cursor string) (memoryFactPosition, error) {
	document, errorValue := base64.RawURLEncoding.DecodeString(strings.TrimSpace(cursor))
	if errorValue != nil {
		return memoryFactPosition{}, errMemoryFactCursor
	}
	var position memoryFactPosition
	if json.Unmarshal(document, &position) != nil || position.FactID == "" || position.CreatedAt.IsZero() {
		return memoryFactPosition{}, errMemoryFactCursor
	}
	return position, nil
}
