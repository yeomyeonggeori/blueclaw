package connectors

import (
	"context"
	"strings"

	"github.com/yeomyeonggeori/blueclaw/internal/agentruntime"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

type taskReplyDecisionKind string

const (
	taskReplyDecisionSuppressCancelled  taskReplyDecisionKind = "suppress_cancelled"
	taskReplyDecisionSuppressSuperseded taskReplyDecisionKind = "suppress_superseded"
	taskReplyDecisionSuppressRequested  taskReplyDecisionKind = "suppress_requested"
	taskReplyDecisionSuppressDelivered  taskReplyDecisionKind = "suppress_already_delivered"
	taskReplyDecisionSuppressParked     taskReplyDecisionKind = "suppress_parked_on_a_question"
	taskReplyDecisionSendUserNotice     taskReplyDecisionKind = "send_user_notice"
	taskReplyDecisionSendStopped        taskReplyDecisionKind = "send_stopped"
	taskReplyDecisionSendFinal          taskReplyDecisionKind = "send_final"
)

type taskReplyDecision struct {
	Kind   taskReplyDecisionKind
	Reason string
}

func decideTaskReply(turnResult agentcontract.AgentTurnResult, isCancelledBeforeSend bool, hasAgentDeliveredReply bool, isParkedOnAQuestion bool) taskReplyDecision {
	if isParkedOnAQuestion && turnResult.TaskRun.Status == task.TaskStatusWaitingApproval {
		return taskReplyDecision{Kind: taskReplyDecisionSuppressParked, Reason: "the_question_this_run_is_parked_on_is_its_reply"}
	}
	if strings.TrimSpace(turnResult.ReplySuppressionReason) != "" &&
		turnResult.TaskRun.Status != task.TaskStatusWaitingApproval &&
		turnResult.TaskRun.Status != task.TaskStatusWaitingUserInput {
		return taskReplyDecision{Kind: taskReplyDecisionSuppressRequested, Reason: strings.TrimSpace(turnResult.ReplySuppressionReason)}
	}
	if turnResult.TaskRun.Status == task.TaskStatusCancelled || isCancelledBeforeSend {
		return taskReplyDecision{Kind: taskReplyDecisionSuppressCancelled, Reason: "task_cancelled"}
	}
	if turnResult.TaskRun.Status == task.TaskStatusInterrupted && strings.TrimSpace(turnResult.TaskRun.FailureReason) == "superseded_by_new_message" {
		return taskReplyDecision{Kind: taskReplyDecisionSuppressSuperseded, Reason: "superseded_by_new_message"}
	}
	if turnResult.TaskRun.Status != task.TaskStatusCompleted {
		return taskReplyDecision{Kind: taskReplyDecisionSendUserNotice, Reason: "task_not_completed"}
	}
	if hasAgentDeliveredReply {
		return taskReplyDecision{Kind: taskReplyDecisionSuppressDelivered, Reason: "agent_already_replied_to_this_conversation"}
	}
	return taskReplyDecision{Kind: taskReplyDecisionSendFinal}
}

func (connectorRuntime *ConnectorRuntime) dispatchTaskReply(
	ctx context.Context,
	platform string,
	adapter PlatformAdapter,
	event PlatformInboundEvent,
	replyTarget ReplyTarget,
	turnResult agentcontract.AgentTurnResult,
	engagedAckEmojiName string,
	sendReply func(context.Context, ReplyTarget, OutboundReply) (string, error),
) (ConnectorRuntimeResult, error) {
	taskRunID := turnResult.TaskRun.TaskRunID
	decision := decideTaskReply(turnResult, connectorRuntime.taskRunWasCancelled(taskRunID), connectorRuntime.agentAlreadyReplied(taskRunID, event), connectorRuntime.hasPendingHold(taskRunID))
	if decision.Kind == taskReplyDecisionSuppressCancelled && (connectorRuntime.taskRunWasStoppedInItsThread(taskRunID) || !isMultiPersonConversation(event)) {
		decision = taskReplyDecision{Kind: taskReplyDecisionSendStopped, Reason: task.CancelReasonStoppedInItsThread}
	}
	result := connectorRuntime.carryOutTaskReply(ctx, platform, event, replyTarget, turnResult, decision, sendReply)
	result.isAnsweredElsewhere = decision.isAnsweredElsewhere(turnResult)
	if decision.leavesTheRequesterAnswered(turnResult, result) {
		connectorRuntime.clearEngagedAckReaction(ctx, platform, adapter, event, engagedAckEmojiName)
	}
	return result, nil
}

func (decision taskReplyDecision) isAnsweredElsewhere(turnResult agentcontract.AgentTurnResult) bool {
	switch decision.Kind {
	case taskReplyDecisionSuppressDelivered, taskReplyDecisionSuppressSuperseded, taskReplyDecisionSuppressParked:
		return true
	case taskReplyDecisionSuppressRequested:
		return hasWithheldAWrittenReply(turnResult)
	}
	return false
}

func (decision taskReplyDecision) leavesTheRequesterAnswered(turnResult agentcontract.AgentTurnResult, result ConnectorRuntimeResult) bool {
	switch decision.Kind {
	case taskReplyDecisionSuppressDelivered, taskReplyDecisionSuppressSuperseded, taskReplyDecisionSuppressRequested:
		return hasWithheldAWrittenReply(turnResult)
	case taskReplyDecisionSendUserNotice, taskReplyDecisionSendStopped, taskReplyDecisionSendFinal:
		return result.ReplyDispatchID != ""
	}
	return false
}

func hasWithheldAWrittenReply(turnResult agentcontract.AgentTurnResult) bool {
	switch turnResult.TaskRun.Status {
	case task.TaskStatusCompleted:
		return true
	case task.TaskStatusBlocked:
		return strings.TrimSpace(turnResult.UserNotice) != ""
	}
	return false
}

func (connectorRuntime *ConnectorRuntime) carryOutTaskReply(
	ctx context.Context,
	platform string,
	event PlatformInboundEvent,
	replyTarget ReplyTarget,
	turnResult agentcontract.AgentTurnResult,
	decision taskReplyDecision,
	sendReply func(context.Context, ReplyTarget, OutboundReply) (string, error),
) ConnectorRuntimeResult {
	taskRunID := turnResult.TaskRun.TaskRunID
	switch decision.Kind {
	case taskReplyDecisionSuppressDelivered:
		connectorRuntime.taskRunService.AppendTaskEvent(taskRunID, agentcontract.TaskEventReplySuppressedDuplicate, agentruntime.MarshalBody(map[string]string{
			"conversationID": event.ConversationID,
			"reason":         decision.Reason,
		}))
		return ConnectorRuntimeResult{Handled: true, Platform: platform, TaskRunID: taskRunID, Reason: decision.Reason}
	case taskReplyDecisionSuppressCancelled:
		connectorRuntime.taskRunService.AppendTaskEvent(taskRunID, task.TaskEventConnectorStopOutboxSuppressed, agentruntime.MarshalBody(map[string]string{
			"messageID": event.MessageID,
			"reason":    "task was cancelled before final reply send",
		}))
		return ConnectorRuntimeResult{Handled: true, Platform: platform, TaskRunID: taskRunID, Reason: decision.Reason}
	case taskReplyDecisionSuppressParked:
		questionMessageID := PostedApprovalQuestionMessageID(connectorRuntime.taskRunService.ListTaskEvent(taskRunID))
		return ConnectorRuntimeResult{Handled: true, Platform: platform, TaskRunID: taskRunID, Reason: decision.Reason, ReplyDispatchID: questionMessageID}
	case taskReplyDecisionSuppressSuperseded, taskReplyDecisionSuppressRequested:
		connectorRuntime.taskRunService.AppendTaskEvent(taskRunID, agentcontract.TaskEventConnectorReplySuppressed, agentruntime.MarshalBody(map[string]string{
			"messageID": event.MessageID,
			"reason":    decision.Reason,
		}))
		return ConnectorRuntimeResult{Handled: true, Platform: platform, TaskRunID: taskRunID, Reason: decision.Reason}
	case taskReplyDecisionSendUserNotice:
		dispatchID, isSent := connectorRuntime.sendUserNoticeReply(ctx, platform, event, taskRunID, replyTarget, turnResult, sendReply)
		if !isSent {
			return ConnectorRuntimeResult{Handled: true, Platform: platform, TaskRunID: taskRunID, Reason: decision.Reason}
		}
		return ConnectorRuntimeResult{Handled: true, Platform: platform, TaskRunID: taskRunID, Reason: decision.Reason, ReplyDispatchID: dispatchID}
	case taskReplyDecisionSendStopped:
		return connectorRuntime.sendStoppedReply(ctx, platform, event, taskRunID, replyTarget, sendReply)
	default:
		return connectorRuntime.sendCompletedTaskReply(ctx, platform, event, taskRunID, replyTarget, turnResult, sendReply)
	}
}

func (connectorRuntime *ConnectorRuntime) sendStoppedReply(
	ctx context.Context,
	platform string,
	event PlatformInboundEvent,
	taskRunID string,
	replyTarget ReplyTarget,
	sendReply func(context.Context, ReplyTarget, OutboundReply) (string, error),
) ConnectorRuntimeResult {
	reply := OutboundReply{Message: stoppedReplyFor(responseLanguageForEvent(event)), TaskRunID: taskRunID, ReplyKind: connectorReplyKindUserNotice}
	dispatchID, errorValue := sendReply(ctx, replyTarget, reply)
	if errorValue != nil {
		connectorRuntime.logger.Error("connector."+platform+".outbound.failed", "messageID", event.MessageID, "taskRunID", taskRunID, "error", errorValue.Error())
	}
	return ConnectorRuntimeResult{Handled: true, Platform: platform, TaskRunID: taskRunID, Reason: task.CancelReasonStoppedInItsThread, ReplyDispatchID: dispatchID}
}

func (connectorRuntime *ConnectorRuntime) sendCompletedTaskReply(
	ctx context.Context,
	platform string,
	event PlatformInboundEvent,
	taskRunID string,
	replyTarget ReplyTarget,
	turnResult agentcontract.AgentTurnResult,
	sendReply func(context.Context, ReplyTarget, OutboundReply) (string, error),
) ConnectorRuntimeResult {
	dispatchID, errorValue := sendReply(ctx, replyTarget, OutboundReply{
		Message:         turnResult.FinishMessage,
		TaskRunID:       taskRunID,
		ReplyKind:       connectorReplyKindSuccess,
		Attachments:     turnResult.Attachments,
		RecoveryActions: recoveryActionsForEvent(turnResult.RecoveryActions, event),
	})
	if errorValue != nil {
		connectorRuntime.appendConnectorReplyEvent(taskRunID, agentcontract.TaskEventConnectorReplyFailed, connectorReplyEventBody(event, OutboundReply{TaskRunID: taskRunID, ReplyKind: connectorReplyKindSuccess}, "", "", errorValue.Error()))
		connectorRuntime.logger.Error("connector."+platform+".outbound.failed", "messageID", event.MessageID, "taskRunID", taskRunID, "error", errorValue.Error())
		return ConnectorRuntimeResult{Handled: true, Platform: platform, TaskRunID: taskRunID, Reason: "reply_failed"}
	}
	connectorRuntime.logger.Info("connector."+platform+".outbound.sent", "messageID", event.MessageID, "taskRunID", taskRunID, "replyDispatchID", dispatchID)
	return ConnectorRuntimeResult{Handled: true, Platform: platform, TaskRunID: taskRunID, ReplyDispatchID: dispatchID}
}

func (connectorRuntime *ConnectorRuntime) agentAlreadyReplied(taskRunID string, event PlatformInboundEvent) bool {
	if connectorRuntime.taskRunService == nil || strings.TrimSpace(taskRunID) == "" {
		return false
	}
	return agentAnsweredTheConversation(connectorRuntime.taskRunService.ListTaskEvent(taskRunID), event.Context)
}
