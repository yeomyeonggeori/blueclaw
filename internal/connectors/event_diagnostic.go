package connectors

import (
	"encoding/json"
	"time"
)

type EventDiagnosticFilter struct {
	Platform       string
	ConversationID string
	MessageID      string
	Limit          int
}

type EventDiagnostic struct {
	RawEventID        string          `json:"rawEventID"`
	Platform          string          `json:"platform"`
	ConversationID    string          `json:"conversationID"`
	ExternalMessageID string          `json:"externalMessageID"`
	ConnectorStatus   string          `json:"connectorStatus"`
	AttemptCount      int             `json:"attemptCount"`
	ConnectorError    string          `json:"connectorError,omitempty"`
	Result            json.RawMessage `json:"result,omitempty"`
	IngestedAt        time.Time       `json:"ingestedAt"`
	StartedAt         *time.Time      `json:"startedAt,omitempty"`
	CompletedAt       *time.Time      `json:"completedAt,omitempty"`
	SenderID          string          `json:"-"`
	SenderName        string          `json:"senderName,omitempty"`
	IsContentWithheld bool            `json:"isContentWithheld,omitempty"`
	PromptPreview     string          `json:"promptPreview,omitempty"`
	DecisionCallID    string          `json:"decisionCallID,omitempty"`
	Decision          json.RawMessage `json:"decision,omitempty"`
}

func (diagnostic EventDiagnostic) WithoutContent() EventDiagnostic {
	return EventDiagnostic{
		RawEventID:        diagnostic.RawEventID,
		Platform:          diagnostic.Platform,
		ConversationID:    diagnostic.ConversationID,
		ExternalMessageID: diagnostic.ExternalMessageID,
		ConnectorStatus:   diagnostic.ConnectorStatus,
		AttemptCount:      diagnostic.AttemptCount,
		Result:            diagnostic.Result,
		IngestedAt:        diagnostic.IngestedAt,
		StartedAt:         diagnostic.StartedAt,
		CompletedAt:       diagnostic.CompletedAt,
		IsContentWithheld: true,
	}
}
