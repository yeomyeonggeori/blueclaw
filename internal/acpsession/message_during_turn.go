package acpsession

import (
	"context"
	"encoding/json"

	acp "github.com/coder/acp-go-sdk"
)

const MessageDuringTurnExtensionMethod = "_kim.intern/messageDuringTurn"

type MessageDuringTurn struct {
	SessionID string             `json:"sessionId"`
	Prompt    []acp.ContentBlock `json:"prompt"`
	Meta      map[string]any     `json:"_meta,omitempty"`
}

type MessageDuringTurnAnswer struct {
	IsSettled bool `json:"isSettled"`
}

func (agent *Agent) settleMessageDuringTurn(ctx context.Context, params json.RawMessage) (any, error) {
	message := MessageDuringTurn{}
	if errorValue := json.Unmarshal(params, &message); errorValue != nil {
		return nil, errorValue
	}
	sessionID := acp.SessionId(message.SessionID)
	session, isOpen := agent.session(sessionID)
	if !isOpen {
		return nil, errSessionIsNotOpen
	}
	prompt := promptText(message.Prompt)
	if prompt == "" {
		return nil, errPromptCarriesNothingToAnswer
	}
	messageContext := MessageContextFromMeta(message.Meta)
	launchRequest := agent.taskLaunchRequestFor(session, sessionID, prompt, messageContext)
	delivery := Delivery{DeliveryID: newRandomIdentifier(), ReplyTargetID: launchRequest.ReplyTargetID}
	defer agent.tellDeliveryEnded(ctx, delivery)
	sessionTurn := agent.sessionTurns.OpenSessionTurn(ctx, inboundEventOf(messageContext, launchRequest), launchRequest.RequesterPersonID, agent.replySenderForDelivery(sessionID, delivery.DeliveryID))
	isSettled, errorValue := sessionTurn.SettleBesideTheTurnInFlight(ctx)
	if errorValue != nil {
		return nil, errorValue
	}
	return MessageDuringTurnAnswer{IsSettled: isSettled}, nil
}
