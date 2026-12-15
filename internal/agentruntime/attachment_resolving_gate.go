package agentruntime

import (
	"context"

	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

type attachmentResolvingGate struct {
	gate               toolcontract.ToolCallGate
	toolCatalogBuilder *ToolCatalogBuilder
	request            ToolCatalogRequest
}

func (toolCatalogBuilder *ToolCatalogBuilder) gateResolvingAttachments(request ToolCatalogRequest) toolcontract.ToolCallGate {
	if request.ToolCallGate == nil {
		return nil
	}
	return attachmentResolvingGate{gate: request.ToolCallGate, toolCatalogBuilder: toolCatalogBuilder, request: request}
}

func (resolvingGate attachmentResolvingGate) ReviewToolCall(ctx context.Context, toolInvocation toolcontract.ToolInvocation, toolDefinition toolcontract.ToolDefinition) (toolcontract.ToolCallReview, error) {
	if !resolvingGate.toolCatalogBuilder.capabilityToolSendsAttachments(toolInvocation.ToolName) {
		return resolvingGate.gate.ReviewToolCall(ctx, toolInvocation, toolDefinition)
	}
	input, errorValue := resolvingGate.toolCatalogBuilder.inputNamingAttachmentsWhereTheyAre(resolvingGate.request, toolInvocation.Input)
	if errorValue != nil {
		return toolcontract.ToolCallReview{}, errorValue
	}
	toolInvocation.Input = input
	return resolvingGate.gate.ReviewToolCall(ctx, toolInvocation, toolDefinition)
}
