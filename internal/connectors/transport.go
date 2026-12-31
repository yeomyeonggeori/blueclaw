package connectors

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/wordsonly"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

type capabilityIdentityRequest struct {
	SenderID string `json:"senderID"`
}

type capabilityProgressRequest struct {
	ReplyTargetID      string `json:"replyTargetID"`
	AnsweringMessageID string `json:"answeringMessageID,omitempty"`
}

type capabilityReactionRequest struct {
	ConversationID string `json:"conversationID"`
	MessageID      string `json:"messageID"`
	EmojiName      string `json:"emojiName"`
	Reason         string `json:"reason"`
}

type capabilityReplyRequest struct {
	ReplyTargetID      string                    `json:"replyTargetID"`
	AnsweringMessageID string                    `json:"answeringMessageID,omitempty"`
	Message            string                    `json:"message"`
	Attachments        []outboundReplyAttachment `json:"attachments,omitempty"`
	ReplyFacts
}

type ReplyFacts struct {
	TaskRunID       string                        `json:"taskRunID,omitempty"`
	ReplyKind       string                        `json:"replyKind,omitempty"`
	RawEventID      string                        `json:"rawEventID,omitempty"`
	OutboxID        string                        `json:"outboxID,omitempty"`
	RecoveryActions []toolcontract.RecoveryAction `json:"recoveryActions,omitempty"`
	FailureNotice   agentcontract.FailureNotice   `json:"failureNotice,omitempty"`
	IsRawFailure    bool                          `json:"isRawFailure,omitempty"`
	Interaction     *AskInteraction               `json:"interaction,omitempty"`

	IsWordsOnlyAnswer  bool     `json:"isWordsOnlyAnswer,omitempty"`
	AnsweredMessageIDs []string `json:"answeredMessageIDs,omitempty"`
}

func FactsOfReply(reply OutboundReply) ReplyFacts {
	return ReplyFacts{
		TaskRunID:       reply.TaskRunID,
		ReplyKind:       reply.ReplyKind,
		RawEventID:      reply.RawEventID,
		OutboxID:        reply.OutboxID,
		RecoveryActions: reply.RecoveryActions,
		FailureNotice:   reply.FailureNotice,
		IsRawFailure:    isRawFailureNotice(reply.FailureNotice),
		Interaction:     reply.Interaction,

		IsWordsOnlyAnswer:  wordsonly.IsAnswer(reply.FailureNotice),
		AnsweredMessageIDs: reply.AnsweredMessageIDs,
	}
}

type capabilityHistoryRequest struct {
	HistoryCursor string `json:"historyCursor"`
	Limit         int    `json:"limit"`
	Direction     string `json:"direction"`
}

type capabilityReplyResponse struct {
	DispatchID string `json:"dispatchID"`
}

type capabilityMessageEditRequest struct {
	ReplyTargetID string `json:"replyTargetID"`
	MessageID     string `json:"messageID"`
	Message       string `json:"message"`
}

type capabilityInteractionResolveRequest struct {
	ReplyTargetID string `json:"replyTargetID"`
	MessageID     string `json:"messageID"`
	InteractionID string `json:"interactionID"`
	ChoiceKey     string `json:"choiceKey"`
}

type capabilityMessageDeleteRequest struct {
	ReplyTargetID string `json:"replyTargetID"`
	MessageID     string `json:"messageID"`
}

type normalizedEventEnvelope struct {
	Event PlatformInboundEvent `json:"event"`
}

func ParseNormalizedInboundEvent(payload []byte, platform string, source string) (PlatformInboundEvent, bool, error) {
	if len(strings.TrimSpace(string(payload))) == 0 {
		return PlatformInboundEvent{}, false, nil
	}

	var event PlatformInboundEvent
	errorValue := json.Unmarshal(payload, &event)
	if errorValue != nil {
		return PlatformInboundEvent{}, false, errorValue
	}

	if strings.TrimSpace(event.MessageID) == "" {
		var envelope normalizedEventEnvelope
		errorValue = json.Unmarshal(payload, &envelope)
		if errorValue != nil {
			return PlatformInboundEvent{}, false, errorValue
		}
		event = envelope.Event
	}

	if strings.TrimSpace(event.MessageID) == "" {
		return PlatformInboundEvent{}, false, nil
	}

	event.Platform = platform
	event.PreviousMessages = nil
	if strings.TrimSpace(event.Source) == "" {
		event.Source = source
	}
	if event.RawReceivedAt.IsZero() {
		event.RawReceivedAt = time.Now()
	}

	return event, true, nil
}

var rawFailureNoticeSource = agentcontract.BuildRawErrorFailureNotice(agentcontract.FailureReport{}).Source

func isRawFailureNotice(failureNotice agentcontract.FailureNotice) bool {
	return failureNotice.IsSendable && failureNotice.Source == rawFailureNoticeSource
}
