package connectors

import (
	"context"
	"log/slog"
	"slices"

	"github.com/yeomyeonggeori/blueclaw/internal/agentruntime"
	"github.com/yeomyeonggeori/blueclaw/internal/inboundengagement"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func (connectorRuntime *ConnectorRuntime) activeTaskRunsForPerson(personID string) []task.TaskRun {
	taskRuns := []task.TaskRun{}
	for _, taskRun := range connectorRuntime.taskRunService.ListTaskRunByPersonID(personID) {
		if connectorRuntime.interruptInactiveRuntimeTaskIfNeeded(taskRun) {
			continue
		}
		if isTaskControlActiveStatus(taskRun.Status) {
			taskRuns = append(taskRuns, taskRun)
		}
	}
	return taskRuns
}

func (connectorRuntime *ConnectorRuntime) interruptInactiveRuntimeTaskIfNeeded(taskRun task.TaskRun) bool {
	if taskRun.Status != task.TaskStatusRunning && taskRun.Status != task.TaskStatusPlanned {
		return false
	}
	if connectorRuntime.taskRunService.IsTaskRunActuallyRunning(taskRun) {
		return false
	}
	_, isInterrupted := connectorRuntime.taskRunService.InterruptInactiveTaskRun(taskRun.TaskRunID, agentcontract.TaskInterruptReasonUnownedExecution)
	return isInterrupted
}

func (connectorRuntime *ConnectorRuntime) taskRunWasCancelled(taskRunID string) bool {
	taskRun, isFound := connectorRuntime.taskRunService.FindTaskRun(taskRunID)
	return isFound && taskRun.Status == task.TaskStatusCancelled
}

func (connectorRuntime *ConnectorRuntime) taskRunWasStoppedInItsThread(taskRunID string) bool {
	return slices.ContainsFunc(connectorRuntime.taskRunService.ListTaskEvent(taskRunID), isStopInItsThread)
}

func isStopInItsThread(taskEvent task.TaskEvent) bool {
	return taskEvent.Name == agentcontract.TaskEventTaskCancelled && taskEvent.Body == task.CancelReasonStoppedInItsThread
}

func (connectorRuntime *ConnectorRuntime) stopTheWork(runningTask task.TaskRun, event PlatformInboundEvent) {
	connectorRuntime.taskRunService.AppendTaskEvent(runningTask.TaskRunID, agentcontract.TaskEventTaskStopRequested, agentruntime.MarshalBody(map[string]string{"messageID": event.MessageID}))
	if _, errorValue := connectorRuntime.taskRunService.CancelTaskRunWithReason(runningTask.TaskRunID, runningTask.RequesterPersonID, task.CancelReasonStoppedInItsThread); errorValue != nil {
		connectorRuntime.logger.Warn("connector."+event.Platform+".stop.ended_before_it", slog.String("messageID", event.MessageID), slog.String("taskRunID", runningTask.TaskRunID), slog.String("error", errorValue.Error()))
	}
}

func (connectorRuntime *ConnectorRuntime) shouldProcessBeforeConversationLock(ctx context.Context, adapter PlatformAdapter, event PlatformInboundEvent) bool {
	if _, isFound := connectorRuntime.identityService.ResolvePersonIDByPlatformAccount(adapter.Name(), event.SenderID); !isFound {
		return false
	}
	return connectorRuntime.isAboutTheOpenTask(ctx, connectorRuntime.inboundTurnFor(ctx, adapter, event))
}

func (connectorRuntime *ConnectorRuntime) isAboutTheOpenTask(ctx context.Context, turn *inboundTurn) bool {
	open := connectorRuntime.readOpenInteractions(turn)
	if open.isEmpty() {
		connectorRuntime.reuseTheDecisionAboutTheRunThatEnded(turn.event)
		return false
	}
	return connectorRuntime.isWrittenToTheOpenTask(ctx, turn, open.taskRunID())
}

func (connectorRuntime *ConnectorRuntime) reuseTheDecisionAboutTheRunThatEnded(event PlatformInboundEvent) {
	if judgment, isDecided := connectorRuntime.heldDecisions.decidedJudgment(event); isDecided {
		seedInboundDecision(event, []inboundengagement.Judgment{judgment}, nil)
	}
}

func (connectorRuntime *ConnectorRuntime) decideOnceAboutTheOpenTask(ctx context.Context, turn *inboundTurn, taskRunID string) (inboundengagement.Judgment, bool) {
	event := turn.event
	held := connectorRuntime.heldDecisions.about(event, taskRunID)
	if held.isDecided {
		seedInboundDecision(event, []inboundengagement.Judgment{held.judgment}, nil)
		return held.judgment, true
	}
	if held.hasStoppedDeciding() {
		return inboundengagement.Judgment{}, false
	}
	judgment, errorValue := connectorRuntime.judgeTurn(ctx, turn)
	held = held.settledBy(judgment, errorValue)
	connectorRuntime.heldDecisions.keep(event, held)
	if errorValue != nil {
		connectorRuntime.logHeldUndecided(turn.adapter, event, held, errorValue)
	}
	return judgment, errorValue == nil
}

func (connectorRuntime *ConnectorRuntime) logHeldUndecided(adapter PlatformAdapter, event PlatformInboundEvent, held heldMessageDecision, errorValue error) {
	connectorRuntime.logger.Warn("connector."+adapter.Name()+".busy_message.held_undecided",
		slog.String("messageID", event.MessageID),
		slog.String("taskRunID", held.taskRunID),
		slog.Int("attempt", held.failureCount),
		slog.Bool("waitsForTheRunUndecided", held.hasStoppedDeciding()),
		slog.String("error", errorValue.Error()))
}

func isTaskControlActiveStatus(status task.TaskStatus) bool {
	return agentcontract.IsTaskRunRequesterControllable(status)
}
