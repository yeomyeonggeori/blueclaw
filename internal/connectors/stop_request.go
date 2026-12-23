package connectors

import (
	"context"
	"errors"
	"log/slog"

	"github.com/yeomyeonggeori/blueclaw/internal/stoprequest"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

var errNoStopRequestReader = errors.New("connector runtime has no stop request reader configured")

func (connectorRuntime *ConnectorRuntime) UseStopRequestReader(stopRequestReader stoprequest.Reader) {
	connectorRuntime.stopRequestReader = stopRequestReader
}

func (connectorRuntime *ConnectorRuntime) stopTheWorkIfAsked(ctx context.Context, event PlatformInboundEvent, runningTask task.TaskRun) {
	asksToStop, errorValue := connectorRuntime.asksToStop(ctx, event, runningTask)
	if errorValue == nil && asksToStop {
		_, errorValue = connectorRuntime.taskRunService.CancelTaskRunWithReason(runningTask.TaskRunID, runningTask.RequesterPersonID, task.CancelReasonStoppedInItsThread)
	}
	if errorValue != nil {
		connectorRuntime.logger.Warn("connector."+event.Platform+".stop_request.left_to_the_turn", slog.String("messageID", event.MessageID), slog.String("taskRunID", runningTask.TaskRunID), slog.String("error", errorValue.Error()))
	}
}

func (connectorRuntime *ConnectorRuntime) asksToStop(ctx context.Context, event PlatformInboundEvent, runningTask task.TaskRun) (bool, error) {
	if connectorRuntime.stopRequestReader == nil {
		return false, errNoStopRequestReader
	}
	return connectorRuntime.stopRequestReader.AsksToStop(ctx, runningTask.Prompt, event.Prompt, func(callRecord agentcontract.LLMCallRecord) {
		connectorRuntime.recordCallsOnTask(runningTask.TaskRunID, []agentcontract.LLMCallRecord{callRecord})
	})
}

func isStopInTheThread(taskEvent task.TaskEvent) bool {
	return taskEvent.Name == agentcontract.TaskEventTaskCancelled && taskEvent.Body == task.CancelReasonStoppedInItsThread
}
