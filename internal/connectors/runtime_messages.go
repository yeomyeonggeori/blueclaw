package connectors

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

type PlatformInboundEvent struct {
	Platform         string                    `json:"-"`
	Source           string                    `json:"-"`
	ConversationID   string                    `json:"conversationID"`
	MessageID        string                    `json:"messageID"`
	EventID          string                    `json:"eventID,omitempty"`
	SenderID         string                    `json:"senderID"`
	ReplyTargetID    string                    `json:"replyTargetID"`
	IsThread         *bool                     `json:"isThread,omitempty"`
	PreviousMessages []PendingRequestMessage   `json:"previousMessages,omitempty"`
	Prompt           string                    `json:"prompt"`
	InputParts       []agentcontract.AgentPart `json:"inputParts,omitempty"`
	ResponseLanguage string                    `json:"responseLanguage,omitempty"`
	Context          VisibleContext            `json:"context"`
	RawReceivedAt    time.Time                 `json:"-"`
	TaskRetry        *TaskRetryReference       `json:"taskRetry,omitempty"`
	AnsweredChoice   *AnsweredChoice           `json:"answeredChoice,omitempty"`

	gatewayDecision *gatewayDecision
}

type AnsweredChoice struct {
	InteractionID string          `json:"interactionID"`
	Key           string          `json:"key"`
	Values        json.RawMessage `json:"values,omitempty"`
}

type TaskRetryReference struct {
	SourceTaskRunID string `json:"sourceTaskRunID"`
	TaskRunID       string `json:"taskRunID"`
}

type ReplyTarget struct {
	ConversationID     string `json:"conversationID"`
	ReplyTargetID      string `json:"replyTargetID"`
	AnsweringMessageID string `json:"answeringMessageID,omitempty"`
	DedupeKey          string `json:"dedupeKey"`
}

type ReactionTarget struct {
	Platform       string `json:"platform"`
	ConversationID string `json:"conversationID"`
	MessageID      string `json:"messageID"`
	EmojiName      string `json:"emojiName"`
	Reason         string `json:"reason"`
}

type OutboundReply struct {
	Message         string                        `json:"message"`
	TaskRunID       string                        `json:"taskRunID,omitempty"`
	ReplyKind       string                        `json:"replyKind,omitempty"`
	RawEventID      string                        `json:"rawEventID,omitempty"`
	OutboxID        string                        `json:"outboxID,omitempty"`
	Attachments     []toolcontract.FileAttachment `json:"attachments,omitempty"`
	RecoveryActions []toolcontract.RecoveryAction `json:"recoveryActions,omitempty"`
	FailureNotice   agentcontract.FailureNotice   `json:"failureNotice,omitempty"`
	Interaction     *AskInteraction               `json:"interaction,omitempty"`

	AnsweredMessageIDs []string `json:"answeredMessageIDs,omitempty"`
}

type plainOutboundReply OutboundReply

type outboundReplyDocument struct {
	plainOutboundReply
	Attachments []outboundReplyAttachment `json:"attachments,omitempty"`
}

type outboundReplyAttachment struct {
	DevicePath    string `json:"devicePath"`
	Filename      string `json:"filename,omitempty"`
	ContentType   string `json:"contentType,omitempty"`
	SizeBytes     int64  `json:"sizeBytes,omitempty"`
	Title         string `json:"title,omitempty"`
	ContentBase64 string `json:"contentBase64,omitempty"`
}

type AskInteraction struct {
	InteractionID        string            `json:"interactionID"`
	TaskRunID            string            `json:"taskRunID"`
	Kind                 string            `json:"kind"`
	Message              string            `json:"message,omitempty"`
	Question             string            `json:"question,omitempty"`
	Options              []AskChoiceOption `json:"options,omitempty"`
	RecommendedOptionKey string            `json:"recommendedOptionKey,omitempty"`
	SelectionMode        string            `json:"selectionMode,omitempty"`
	ResponseLanguage     string            `json:"responseLanguage,omitempty"`
	TargetPlatformUserID string            `json:"targetPlatformUserID,omitempty"`
	Card                 string            `json:"card,omitempty"`
}

type AskChoiceOption struct {
	Key        string `json:"key"`
	Label      string `json:"label"`
	ShortLabel string `json:"shortLabel,omitempty"`
	Value      string `json:"value,omitempty"`
}

func (reply OutboundReply) MarshalJSON() ([]byte, error) {
	return json.Marshal(outboundReplyDocument{plainOutboundReply: plainOutboundReply(reply), Attachments: outboundReplyAttachments(reply.Attachments)})
}

func (reply *OutboundReply) UnmarshalJSON(documentBytes []byte) error {
	var document outboundReplyDocument
	if errorValue := json.Unmarshal(documentBytes, &document); errorValue != nil {
		return errorValue
	}
	*reply = OutboundReply(document.plainOutboundReply)
	reply.Attachments = fileAttachmentsFromOutboundReplyAttachments(document.Attachments)
	reply.RecoveryActions = append([]toolcontract.RecoveryAction{}, document.RecoveryActions...)
	return nil
}

func outboundReplyAttachments(attachments []toolcontract.FileAttachment) []outboundReplyAttachment {
	replyAttachments := []outboundReplyAttachment{}
	for _, attachment := range attachments {
		replyAttachments = append(replyAttachments, outboundReplyAttachment{
			DevicePath:    attachment.DevicePath,
			Filename:      attachment.Filename,
			ContentType:   attachment.ContentType,
			SizeBytes:     attachment.SizeBytes,
			Title:         attachment.Title,
			ContentBase64: attachment.ContentBase64,
		})
	}
	return replyAttachments
}

func fileAttachmentsFromOutboundReplyAttachments(attachments []outboundReplyAttachment) []toolcontract.FileAttachment {
	fileAttachments := []toolcontract.FileAttachment{}
	for _, attachment := range attachments {
		fileAttachments = append(fileAttachments, toolcontract.FileAttachment{
			DevicePath:    attachment.DevicePath,
			Filename:      attachment.Filename,
			ContentType:   attachment.ContentType,
			SizeBytes:     attachment.SizeBytes,
			Title:         attachment.Title,
			ContentBase64: attachment.ContentBase64,
		})
	}
	return fileAttachments
}

type QueuedConnectorEvent struct {
	Event        PlatformInboundEvent
	AttemptCount int
}

type QueuedConnectorReply struct {
	OutboxID     string
	RawEventID   string
	Platform     string
	ReplyTarget  ReplyTarget
	Reply        OutboundReply
	AttemptCount int
}

type VisibleContext struct {
	Messages                     []VisibleContextMessage `json:"messages"`
	HasMoreBefore                bool                    `json:"hasMoreBefore"`
	HistoryCursor                string                  `json:"historyCursor"`
	ResponseLanguage             string                  `json:"responseLanguage,omitempty"`
	RequesterTimeZone            string                  `json:"requesterTimeZone,omitempty"`
	IsRequestTranscribed         bool                    `json:"isRequestTranscribed,omitempty"`
	Sender                       VisibleContextSender    `json:"sender,omitempty"`
	ConversationType             string                  `json:"conversationType,omitempty"`
	ChannelID                    string                  `json:"channelID,omitempty"`
	ChannelName                  string                  `json:"channelName,omitempty"`
	RoomMemberEmails             []string                `json:"roomMemberEmails,omitempty"`
	Addressing                   AddressingMetadata      `json:"addressing,omitempty"`
	AttachmentsOnly              bool                    `json:"attachmentsOnly,omitempty"`
	MessagesOpenOtherExchanges   bool                    `json:"messagesOpenOtherExchanges,omitempty"`
	MessagesContinueThisExchange bool                    `json:"messagesContinueThisExchange,omitempty"`
	InputAttachments             []InputAttachment       `json:"inputAttachments,omitempty"`
	Materials                    []InputAttachment       `json:"materials,omitempty"`
}

type InputAttachment struct {
	Platform      string `json:"platform,omitempty"`
	FileID        string `json:"fileID,omitempty"`
	URL           string `json:"url,omitempty"`
	MessageID     string `json:"messageID,omitempty"`
	Filename      string `json:"filename,omitempty"`
	ContentType   string `json:"contentType,omitempty"`
	SizeBytes     int64  `json:"sizeBytes,omitempty"`
	Path          string `json:"path,omitempty"`
	ContentBase64 string `json:"contentBase64,omitempty"`
	IsAvailable   bool   `json:"isAvailable,omitempty"`
	ErrorCode     string `json:"errorCode,omitempty"`
	Message       string `json:"message,omitempty"`
}

type AddressingMetadata struct {
	BotMentioned         bool `json:"botMentioned,omitempty"`
	OtherPersonMentioned bool `json:"otherPersonMentioned,omitempty"`
}

type VisibleContextSender struct {
	Platform    string `json:"platform,omitempty"`
	SenderID    string `json:"senderID,omitempty"`
	Handle      string `json:"handle,omitempty"`
	Email       string `json:"email,omitempty"`
	Name        string `json:"name,omitempty"`
	CallingName string `json:"callingName,omitempty"`
}

type VisibleContextMessage struct {
	ID                 string            `json:"id,omitempty"`
	Speaker            string            `json:"speaker"`
	SpeakerCallingName string            `json:"speakerCallingName,omitempty"`
	SpeakerHandle      string            `json:"speakerHandle,omitempty"`
	Text               string            `json:"text"`
	SentAt             time.Time         `json:"sentAt,omitempty"`
	InputAttachments   []InputAttachment `json:"inputAttachments,omitempty"`
	IsFromTheAgent     bool              `json:"isFromTheAgent,omitempty"`
	IsTranscribed      bool              `json:"isTranscribed,omitempty"`
}

type HTTPParseResult struct {
	Event    PlatformInboundEvent
	HasEvent bool
}

type ConnectorRuntimeResult struct {
	Handled         bool   `json:"handled"`
	Platform        string `json:"platform"`
	Duplicate       bool   `json:"duplicate"`
	Ignored         bool   `json:"ignored"`
	Reason          string `json:"reason,omitempty"`
	TaskRunID       string `json:"taskRunID,omitempty"`
	ReplyDispatchID string `json:"replyDispatchID,omitempty"`

	isAnsweredElsewhere bool
}

func (event PlatformInboundEvent) DedupeKey() string {
	conversationID := strings.TrimSpace(event.ConversationID)
	return event.Platform + ":" + conversationID + ":" + event.ExternalEventID()
}

func (event PlatformInboundEvent) ExternalEventID() string {
	return firstNonEmptyString(strings.TrimSpace(event.EventID), strings.TrimSpace(event.MessageID))
}

func (visibleContext VisibleContext) ToAgentVisibleContext() agentcontract.VisibleContext {
	messages := make([]agentcontract.VisibleContextMessage, 0, len(visibleContext.Messages))
	for _, message := range visibleContext.Messages {
		messages = append(messages, agentcontract.VisibleContextMessage{
			Speaker:            message.Speaker,
			SpeakerCallingName: message.SpeakerCallingName,
			SpeakerHandle:      message.SpeakerHandle,
			Text:               message.Text,
			SentAt:             message.SentAt,
			Materials:          agentVisibleContextMaterials(message.InputAttachments),
			IsFromTheAgent:     message.IsFromTheAgent,
			IsTranscribed:      message.IsTranscribed,
		})
	}

	currentMaterials := agentVisibleContextMaterials(visibleContext.InputAttachments)
	return agentcontract.VisibleContext{
		Messages:                     messages,
		MessagesOpenOtherExchanges:   visibleContext.MessagesOpenOtherExchanges,
		MessagesContinueThisExchange: visibleContext.MessagesContinueThisExchange,
		CurrentMaterials:             currentMaterials,
		Materials:                    agentPreviousVisibleContextMaterials(visibleContext.Materials, currentMaterials),
		HasMoreBefore:                visibleContext.HasMoreBefore,
		HistoryCursor:                visibleContext.HistoryCursor,
		ResponseLanguage:             visibleContext.ResponseLanguage,
		RequesterTimeZone:            visibleContext.RequesterTimeZone,
		IsRequestTranscribed:         visibleContext.IsRequestTranscribed,
	}
}

func agentPreviousVisibleContextMaterials(attachments []InputAttachment, currentMaterials []agentcontract.VisibleContextMaterial) []agentcontract.VisibleContextMaterial {
	currentMaterialIDs := map[string]bool{}
	for _, material := range currentMaterials {
		currentMaterialID := strings.TrimSpace(material.MaterialID)
		if currentMaterialID != "" {
			currentMaterialIDs[currentMaterialID] = true
		}
	}
	materials := []agentcontract.VisibleContextMaterial{}
	for _, material := range agentVisibleContextMaterials(attachments) {
		if currentMaterialIDs[strings.TrimSpace(material.MaterialID)] {
			continue
		}
		materials = append(materials, material)
	}
	return materials
}

func agentVisibleContextMaterials(attachments []InputAttachment) []agentcontract.VisibleContextMaterial {
	materials := make([]agentcontract.VisibleContextMaterial, 0, len(attachments))
	for _, attachment := range attachments {
		if strings.TrimSpace(attachment.FileID) == "" && strings.TrimSpace(attachment.Path) == "" &&
			strings.TrimSpace(attachment.URL) == "" {
			continue
		}
		materials = append(materials, agentcontract.VisibleContextMaterial{
			MaterialID:  attachmentMaterialID(attachment),
			URL:         strings.TrimSpace(attachment.URL),
			FileID:      strings.TrimSpace(attachment.FileID),
			Platform:    attachment.Platform,
			MessageID:   attachment.MessageID,
			Filename:    attachment.Filename,
			ContentType: attachment.ContentType,
			SizeBytes:   attachment.SizeBytes,
			Path:        attachment.Path,
			IsAvailable: attachment.IsAvailable,
			ErrorCode:   attachment.ErrorCode,
			Message:     attachment.Message,
		})
	}
	return materials
}

func attachmentMaterialID(attachment InputAttachment) string {
	fileID := strings.TrimSpace(attachment.FileID)
	if fileID != "" {
		return firstNonEmptyString(strings.TrimSpace(attachment.Platform), "attachment") + ":" + fileID
	}
	return firstNonEmptyString(strings.TrimSpace(attachment.Platform), "attachment") + ":" + connectorSafePathSegment(firstNonEmptyString(attachment.Path, attachment.Filename, attachment.URL))
}

func responseLanguageForEvent(event PlatformInboundEvent) string {
	return toolcontract.ResolveResponseLanguage(event.ResponseLanguage, event.Context.ResponseLanguage)
}
