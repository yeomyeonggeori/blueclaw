package approvalgate

import (
	"github.com/yeomyeonggeori/blueclaw/internal/mcpserver"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/holdrecord"
)

const (
	scheduleApprovalSource             = "schedule"
	answeredConversationApprovalSource = "answered_conversation"
	requesterOnlyApprovalSource        = "requester_only"
)

func (gate *Gate) approvedBy(source string, taskRunID string, heldCall agentcontract.HeldCall) mcpserver.ApprovalOutcome {
	if taskRunID == "" {
		return mcpserver.ApprovalOutcome{Decision: mcpserver.ApprovalDecisionApproved}
	}
	gate.openDecidedHold(source, taskRunID, heldCall)
	return gate.approvedOutcome(taskRunID, mcpserver.ApprovalRequest{ToolName: heldCall.ToolName, ToolInput: heldCall.ToolInput})
}

func (gate *Gate) openDecidedHold(source string, taskRunID string, heldCall agentcontract.HeldCall) {
	hold := holdrecord.Open(gate.taskRunService, taskRunID, heldCall, nil)
	holdrecord.Decide(gate.taskRunService, taskRunID, hold.ID, holdrecord.DecisionApprove, source)
}

func approvedCallOf(approvalRequest mcpserver.ApprovalRequest, resolution ApprovalTargetResolution) agentcontract.HeldCall {
	return agentcontract.HeldCall{
		ToolName:          approvalRequest.ToolName,
		ToolInput:         approvalRequest.ToolInput,
		ApprovedToolInput: narrowedToolInput(approvalRequest.ToolInput, resolution.Target),
		HarnessSession:    approvalRequest.HarnessSession,
	}
}
