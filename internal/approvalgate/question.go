package approvalgate

import (
	"context"
	"encoding/json"

	"github.com/yeomyeonggeori/blueclaw/internal/mcpserver"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func OffersChoices(toolDefinition toolcontract.ToolDefinition, toolInput json.RawMessage) bool {
	return len(AskedChoices(toolDefinition.Name, toolInput)) > 0 || AskedCard(toolDefinition.Name, toolInput) != ""
}

func (gate *Gate) questionToAsk(ctx context.Context, approvalRequest mcpserver.ApprovalRequest) (ApprovalTargetResolution, string, bool) {
	if resolution, question, isAsked := serverQuestion(ctx); isAsked {
		return resolution, question, true
	}
	question := AskedQuestion(approvalRequest.ToolInput)
	if card := AskedCard(approvalRequest.ToolName, approvalRequest.ToolInput); card != "" {
		choices, failure := gate.cardChoices(ctx, approvalRequest, card)
		return ApprovalTargetResolution{Choices: choices, Failure: failure}, question, true
	}
	choices := AskedChoices(approvalRequest.ToolName, approvalRequest.ToolInput)
	if len(choices) == 0 {
		return ApprovalTargetResolution{}, "", false
	}
	return ApprovalTargetResolution{Choices: choices}, question, true
}
