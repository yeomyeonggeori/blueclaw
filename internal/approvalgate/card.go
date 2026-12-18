package approvalgate

import (
	"context"
	"strings"

	"github.com/yeomyeonggeori/blueclaw/internal/mcpserver"
	"github.com/yeomyeonggeori/blueprotocol/holdrecord"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

type CardCompiler interface {
	CompileCard(ctx context.Context, platform string, card string) (CompiledCard, error)
}

type CompiledCard struct {
	Actions []CardAction `json:"actions"`
	Refusal string       `json:"refusal"`
}

type CardAction struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

const cardsAreNotDrawnHere = "this conversation cannot show a card; ask with choices instead"

func (gate *Gate) UseCardCompiler(cardCompiler CardCompiler) {
	gate.cardCompiler = cardCompiler
}

func (gate *Gate) cardChoices(ctx context.Context, approvalRequest mcpserver.ApprovalRequest, card string) ([]holdrecord.Choice, toolcontract.ToolResult) {
	if gate.cardCompiler == nil || strings.TrimSpace(approvalRequest.Platform) == "" {
		return nil, refusedCardResult(cardsAreNotDrawnHere)
	}
	compiled, errorValue := gate.cardCompiler.CompileCard(ctx, approvalRequest.Platform, card)
	if errorValue != nil {
		return nil, toolcontract.ToolFailureResult(toolcontract.FailureExternalService, toolcontract.FailureCodes.OperationFailed, toolcontract.AskInputToolName, "the card could not be checked: "+errorValue.Error())
	}
	if refusal := strings.TrimSpace(compiled.Refusal); refusal != "" {
		return nil, refusedCardResult(refusal)
	}
	if reserved := reservedEventNames(compiled.Actions); len(reserved) > 0 {
		return nil, refusedCardResult("the event names " + strings.Join(reserved, ", ") + " are kept for approvals; name each event for what it does, such as approve_expense")
	}
	return choicesOfCard(compiled.Actions), toolcontract.ToolResult{}
}

func reservedEventNames(actions []CardAction) []string {
	reserved := []string{}
	for _, action := range actions {
		if isSignalKey(strings.TrimSpace(action.Key)) {
			reserved = append(reserved, action.Key)
		}
	}
	return reserved
}

func isSignalKey(key string) bool {
	return answerOfOption(key).ChoiceKey != key
}

func choicesOfCard(actions []CardAction) []holdrecord.Choice {
	choices := []holdrecord.Choice{}
	for _, action := range actions {
		key, label := strings.TrimSpace(action.Key), strings.TrimSpace(action.Label)
		if key == "" {
			continue
		}
		if label == "" {
			label = key
		}
		choices = append(choices, holdrecord.Choice{Key: key, Label: label})
	}
	return choices
}

func refusedCardResult(refusal string) toolcontract.ToolResult {
	return toolcontract.ToolFailureResult(toolcontract.FailureInvalidInput, toolcontract.FailureCodes.InvalidInput, toolcontract.AskInputToolName, "the card was not shown: "+refusal+". Fix the card and ask again.")
}
