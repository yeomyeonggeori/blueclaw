package agentruntime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/yeomyeonggeori/blueclaw/internal/approvalgate"
	"github.com/yeomyeonggeori/blueclaw/internal/capability"
	"github.com/yeomyeonggeori/blueclaw/internal/mcp"
	"github.com/yeomyeonggeori/blueclaw/internal/serverquestion"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

var errNobodyToAsk = errors.New("there is nobody to ask")

type callsUnderHold struct {
	inputUnderApproval func(context.Context, json.RawMessage) json.RawMessage
	answerToServer     func(context.Context) (mcp.Answer, error)
}

func (toolCatalogBuilder *ToolCatalogBuilder) callsUnderHold() callsUnderHold {
	return callsUnderHold{inputUnderApproval: toolCatalogBuilder.inputUnderApproval, answerToServer: toolCatalogBuilder.answerToServer}
}

func (toolCatalogBuilder *ToolCatalogBuilder) answerToServer(toolContext context.Context) (mcp.Answer, error) {
	holdID := toolcontract.HoldIDFromContext(toolContext)
	taskRunID := toolcontract.TaskRunIDFromContext(toolContext)
	if holdID == "" || taskRunID == "" || toolCatalogBuilder.taskRunService == nil {
		return mcp.Answer{}, nil
	}
	return approvalgate.AnswerToServer(toolCatalogBuilder.taskRunService.ListTaskEvent(taskRunID), holdID)
}

type catalogTool struct {
	descriptor capability.ToolDescriptor
	providerID string
	serverName string
	client     CatalogClient
	request    ToolCatalogRequest
	read       func(context.Context, json.RawMessage, mcp.ToolResult) (toolcontract.ToolResult, error)
	callsUnderHold
}

func (tool catalogTool) bound() toolcontract.BoundTool {
	return boundToolFromDescriptor(
		tool.descriptor,
		tool.providerID+"/"+strings.TrimSpace(tool.descriptor.CanonicalName),
		tool.providerID,
		toolcontract.ToolAvailability{Status: toolcontract.ToolAvailabilityAvailable},
		tool.invoke,
	)
}

func (tool catalogTool) invoke(toolContext context.Context, invocation toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
	if !requesterMayCall(tool.request, tool.descriptor) {
		return toolcontract.ToolFailureResult(
			toolcontract.FailurePermissionDenied,
			toolcontract.FailureCodes.AccessDenied,
			"capability_access",
			"current account cannot execute this tool",
		), nil
	}
	input, toolFailure := inputToCarryOut(tool.inputUnderApproval(toolContext, invocation.Input))
	if toolFailure != nil {
		return *toolFailure, nil
	}
	answer, errorValue := tool.answerToServer(toolContext)
	if errorValue != nil {
		return tool.unansweredResult(errorValue), nil
	}
	result, errorValue := tool.client.CallTool(toolcontract.WithResponseLanguage(toolContext, tool.request.ResponseLanguage), mcp.ToolCall{
		RequesterEmail: tool.request.RequesterEmail,
		ToolName:       modelNameOf(tool.descriptor),
		Input:          input,
		Answer:         answer,
	})
	if errorValue != nil {
		return toolcontract.ToolResult{}, errorValue
	}
	if result.Question != nil {
		return tool.askTheRequester(toolContext, input, *result.Question)
	}
	return tool.read(toolContext, input, result)
}

func (tool catalogTool) askTheRequester(toolContext context.Context, input json.RawMessage, question agentcontract.ServerQuestion) (toolcontract.ToolResult, error) {
	form, errorValue := serverquestion.Read(question)
	if errorValue != nil {
		return tool.unansweredResult(errorValue), nil
	}
	if tool.request.ToolCallGate == nil {
		return tool.unansweredResult(errNobodyToAsk), nil
	}
	toolName := modelNameOf(tool.descriptor)
	review, errorValue := tool.request.ToolCallGate.ReviewToolCall(
		approvalgate.WithServerQuestion(toolContext, tool.serverName, form),
		toolcontract.ToolInvocation{ToolName: toolName, Input: input},
		toolcontract.ToolDefinition{
			Name:             toolName,
			ProviderID:       tool.providerID,
			RequiresApproval: true,
			SideEffectClass:  tool.descriptor.SideEffectClass,
		},
	)
	return review.Result, errorValue
}

func (tool catalogTool) unansweredResult(reason error) toolcontract.ToolResult {
	return toolcontract.ToolFailureResult(
		toolcontract.FailureExternalService,
		toolcontract.FailureCodes.OperationFailed,
		"external_tool",
		tool.serverName+" asked the requester a question before carrying this out, and it was not carried out: "+reason.Error(),
	)
}
