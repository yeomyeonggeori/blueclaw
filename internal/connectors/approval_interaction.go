package connectors

import (
	"slices"
	"strings"

	"github.com/yeomyeonggeori/blueclaw/internal/approvalgate"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/holdrecord"
)

const approvalInteractionKind = "approval"

func heldCallInteraction(hold holdrecord.Hold) *AskInteraction {
	holdID := strings.TrimSpace(hold.ID)
	if holdID == "" {
		return nil
	}
	if approvalgate.TakesOwnWords(hold.Choices) {
		return &AskInteraction{InteractionID: holdID, Kind: agentcontract.AskKindInput, Question: approvalgate.AskedQuestion(hold.Call.ToolInput), Options: answerOptionsOf(hold.Choices), Card: approvalgate.CardOf(hold.Call.ToolInput)}
	}
	if len(hold.Choices) > 0 {
		return nil
	}
	return &AskInteraction{InteractionID: holdID, Kind: approvalInteractionKind, Options: approvalOptionsOf(hold.Call)}
}

func approvalOptionsOf(heldCall agentcontract.HeldCall) []AskChoiceOption {
	decline := AskChoiceOption{Key: approvalgate.RejectOptionKey}
	if strings.TrimSpace(heldCall.HandoffID) != "" {
		return []AskChoiceOption{decline}
	}
	return []AskChoiceOption{{Key: approvalgate.ApproveOptionKey}, decline}
}

func answerOptionsOf(choices []holdrecord.Choice) []AskChoiceOption {
	options := []AskChoiceOption{}
	for _, choice := range choices {
		options = append(options, AskChoiceOption{Key: strings.TrimSpace(choice.Key), Label: strings.TrimSpace(choice.Label)})
	}
	return options
}

func (connectorRuntime *ConnectorRuntime) addressedInteraction(interaction *AskInteraction, taskRunID string, requesterPersonID string, turn *inboundTurn) *AskInteraction {
	if interaction == nil {
		return nil
	}
	addressed := *interaction
	addressed.TaskRunID = taskRunID
	addressed.TargetPlatformUserID = connectorRuntime.requesterAccountOn(turn, requesterPersonID)
	return &addressed
}

func (connectorRuntime *ConnectorRuntime) requesterAccountOn(turn *inboundTurn, requesterPersonID string) string {
	accounts := connectorRuntime.identityService.PlatformAccountsOfPerson(turn.platform, requesterPersonID)
	senderID := strings.TrimSpace(turn.event.SenderID)
	if slices.Contains(accounts, senderID) {
		return senderID
	}
	if len(accounts) == 1 {
		return accounts[0]
	}
	return ""
}
