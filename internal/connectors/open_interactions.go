package connectors

import (
	"context"
	"strings"

	"github.com/yeomyeonggeori/blueclaw/internal/agentruntime"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

type openInteractions struct {
	ask            AskInteraction
	askTaskRun     task.TaskRun
	hasAsk         bool
	runningTask    task.TaskRun
	hasRunningTask bool
}

func (open openInteractions) isEmpty() bool {
	return !open.hasAsk && !open.hasRunningTask
}

func (open openInteractions) taskRunID() string {
	if open.hasRunningTask {
		return open.runningTask.TaskRunID
	}
	return open.ask.TaskRunID
}

func (connectorRuntime *ConnectorRuntime) readOpenInteractions(turn *inboundTurn) openInteractions {
	open := openInteractions{}
	open.ask, open.hasAsk = connectorRuntime.findPendingAskInteraction(turn.personID, turn.event)
	if open.hasAsk {
		open.askTaskRun, _ = connectorRuntime.taskRunService.FindTaskRun(open.ask.TaskRunID)
	}
	open.runningTask, open.hasRunningTask = connectorRuntime.latestRunningConversationTask(turn.personID, turn.event)
	return open
}

const askReplyReason = "a reply in the thread the run asked its question in"

func (connectorRuntime *ConnectorRuntime) recordAskReplyClassified(turn *inboundTurn, ask AskInteraction) {
	connectorRuntime.taskRunService.AppendTaskEvent(ask.TaskRunID, agentcontract.TaskEventAskReplyClassified, agentruntime.MarshalBody(map[string]any{
		"messageID": turn.event.MessageID,
		"choices":   []string{},
		"route":     agentcontract.TurnRouteContinueTask,
		"reason":    askReplyReason,
	}))
}

func (connectorRuntime *ConnectorRuntime) recordConfirmationReplyClassified(taskRunID string, event PlatformInboundEvent, optionKey string) {
	decision := answeredDecision(optionKey)
	connectorRuntime.taskRunService.AppendTaskEvent(taskRunID, agentcontract.TaskEventConfirmationReplyClassified, agentruntime.MarshalBody(map[string]any{
		"messageID":   event.MessageID,
		"route":       agentcontract.TurnRouteContinueTask,
		"approval":    decision.Approval,
		"choices":     decision.Choices,
		"reason":      askReplyReason,
		"replyPrompt": strings.TrimSpace(event.Prompt),
	}))
}

func (connectorRuntime *ConnectorRuntime) settleOpenInteractions(ctx context.Context, turn *inboundTurn) (ConnectorRuntimeResult, bool, error) {
	open := connectorRuntime.readOpenInteractions(turn)
	if open.isEmpty() {
		return ConnectorRuntimeResult{}, false, nil
	}
	if !open.hasAsk && isIgnoredWithoutDeciding(turn.event) {
		return ConnectorRuntimeResult{}, false, nil
	}
	if open.hasAsk {
		connectorRuntime.settleAsk(turn, open.ask)
	}
	if open.hasRunningTask && !turn.hasPendingAskInteraction && len(turn.event.PreviousMessages) == 0 {
		return connectorRuntime.settleOpenTask(ctx, turn, open.runningTask)
	}
	return ConnectorRuntimeResult{}, false, nil
}

func (connectorRuntime *ConnectorRuntime) settleAsk(turn *inboundTurn, ask AskInteraction) {
	connectorRuntime.recordAskReplyClassified(turn, ask)
	connectorRuntime.appendAskResolvedEvent(ask, turn.event)
	turn.pendingAskInteraction = ask
	turn.hasPendingAskInteraction = true
}
