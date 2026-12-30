package connectors

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/agentruntime"
	"github.com/yeomyeonggeori/blueclaw/internal/inboundengagement"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

const (
	readByTheOpenTurnReason    = "read_by_the_open_turn"
	continuedTheOpenTaskReason = "continued_the_open_task"
)

func (connectorRuntime *ConnectorRuntime) settleOpenTask(ctx context.Context, turn *inboundTurn, openTask task.TaskRun) (ConnectorRuntimeResult, bool, error) {
	if !connectorRuntime.isWrittenToTheOpenTask(ctx, turn, openTask.TaskRunID) {
		return ConnectorRuntimeResult{}, false, nil
	}
	isAlreadyRead := connectorRuntime.wasReadByTheTask(openTask.TaskRunID, turn.event.MessageID)
	if !isAlreadyRead && !connectorRuntime.taskRunService.IsTaskRunActuallyRunning(openTask) {
		return connectorRuntime.continueOpenTask(ctx, turn, openTask)
	}
	if !isAlreadyRead && !connectorRuntime.isReadByTheRunningTurn(ctx, turn, openTask) {
		return ConnectorRuntimeResult{}, false, ctx.Err()
	}
	return ConnectorRuntimeResult{Handled: true, Platform: turn.platform, TaskRunID: openTask.TaskRunID, Reason: readByTheOpenTurnReason, isAnsweredElsewhere: true}, true, nil
}

func (connectorRuntime *ConnectorRuntime) isWrittenToTheOpenTask(ctx context.Context, turn *inboundTurn, taskRunID string) bool {
	if !isMultiPersonConversation(turn.event) {
		return true
	}
	judgment, isDecided := connectorRuntime.decideOnceAboutTheOpenTask(ctx, turn, taskRunID)
	return isDecided && inboundengagement.IsWrittenToTheAgent(engagementRequestForEvent(turn.event), judgment)
}

func (connectorRuntime *ConnectorRuntime) isToldToStop(ctx context.Context, turn *inboundTurn, taskRunID string) bool {
	judgment, isDecided := connectorRuntime.decideOnceAboutTheOpenTask(ctx, turn, taskRunID)
	return isDecided && judgment.AsksToStop
}

func (connectorRuntime *ConnectorRuntime) isReadByTheRunningTurn(ctx context.Context, turn *inboundTurn, runningTask task.TaskRun) bool {
	turnEnded := connectorRuntime.taskRunService.LiveTurnEnded(runningTask.TaskRunID)
	event := connectorRuntime.withAttachmentMaterials(ctx, turn.adapter, turn.event, runningTask.RequesterPersonID)
	connectorRuntime.writeIntoTheTurn(runningTask.TaskRunID, event)
	if connectorRuntime.isToldToStop(ctx, turn, runningTask.TaskRunID) {
		connectorRuntime.stopTheWork(runningTask, event)
	}
	select {
	case <-turnEnded:
	case <-ctx.Done():
	}
	return connectorRuntime.wasReadByTheTask(runningTask.TaskRunID, event.MessageID)
}

func (connectorRuntime *ConnectorRuntime) wasReadByTheTask(taskRunID string, messageID string) bool {
	return slices.Contains(messagesReadIn(connectorRuntime.taskRunService.ListTaskEvent(taskRunID)), messageID)
}

func (connectorRuntime *ConnectorRuntime) writeIntoTheTurn(taskRunID string, event PlatformInboundEvent) {
	if connectorRuntime.wasWrittenIntoTheTurn(taskRunID, event.MessageID) {
		return
	}
	connectorRuntime.taskRunService.AppendTaskEvent(taskRunID, agentcontract.TaskEventTaskSteerRequested, agentruntime.MarshalBody(map[string]string{
		"messageID":   event.MessageID,
		"instruction": steeringInstructionOf(event),
	}))
}

func (connectorRuntime *ConnectorRuntime) wasWrittenIntoTheTurn(taskRunID string, messageID string) bool {
	return slices.ContainsFunc(connectorRuntime.taskRunService.ListTaskEvent(taskRunID), func(taskEvent agentcontract.TaskEvent) bool {
		return taskEvent.Name == agentcontract.TaskEventTaskSteerRequested && messageNamedBy(taskEvent) == messageID
	})
}

func steeringInstructionOf(event PlatformInboundEvent) string {
	if !event.Context.IsRequestTranscribed {
		return textWithAttachments(event)
	}
	return textWithAttachments(event) + "\n\n" + agentcontract.TranscribedRequestGuidance
}

func textWithAttachments(event PlatformInboundEvent) string {
	lines := []string{strings.TrimSpace(event.Prompt)}
	for _, material := range event.Context.ToAgentVisibleContext().CurrentMaterials {
		lines = append(lines, "Attached file: "+firstNonEmptyString(material.Path, material.Filename))
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func (connectorRuntime *ConnectorRuntime) continueOpenTask(ctx context.Context, turn *inboundTurn, openTask task.TaskRun) (ConnectorRuntimeResult, bool, error) {
	taskEvents := connectorRuntime.taskRunService.ListTaskEvent(openTask.TaskRunID)
	launchContext, isFound := interruptedTaskLaunchContextFromEvents(openTask, taskEvents)
	adapter, adapterError := connectorRuntime.findAdapter(firstNonEmptyString(turn.platform, launchContext.Platform))
	if !isFound || adapterError != nil {
		turn.clearsActiveGoal = true
		return ConnectorRuntimeResult{}, false, nil
	}
	event := connectorRuntime.withAttachmentMaterials(ctx, adapter, turn.event, openTask.RequesterPersonID)
	instruction := textWithAttachments(event)
	connectorRuntime.writeIntoTheTurn(openTask.TaskRunID, event)
	launchRequest := connectorRuntime.interruptedTaskLaunchRequest(openTask, taskEvents, launchContext, event, adapter, userSteerTaskProfile(turn.platform, openTask.TaskRunID, instruction), turn.sendReply)
	turnResult := connectorRuntime.launchContinuedTask(ctx, turn.platform, event, openTask, continuedTaskLaunchRequest(launchRequest, event, instruction))
	connectorResult, errorValue := connectorRuntime.dispatchTaskReply(withConnectorEvent(ctx, event), adapter.Name(), adapter, event, turn.replyTarget, turnResult, "", turn.sendReply)
	connectorResult.Reason = firstNonEmptyString(connectorResult.Reason, continuedTheOpenTaskReason)
	return connectorResult, true, errorValue
}

func (connectorRuntime *ConnectorRuntime) launchContinuedTask(ctx context.Context, platform string, event PlatformInboundEvent, activeTaskRun task.TaskRun, launchRequest agentruntime.TaskLaunchRequest) agentcontract.AgentTurnResult {
	launchResult, errorValue := connectorRuntime.currentTaskLauncher().Launch(ctx, launchRequest)
	if errorValue == nil {
		return launchResult.TurnResult
	}
	return connectorRuntime.completeContinuationLaunchFailure(ctx, platform, event, activeTaskRun, errorValue)
}

func (connectorRuntime *ConnectorRuntime) completeContinuationLaunchFailure(ctx context.Context, platform string, event PlatformInboundEvent, activeTaskRun task.TaskRun, errorValue error) agentcontract.AgentTurnResult {
	return connectorRuntime.launchFailureCompleter.CompleteLaunchFailure(ctx, agentcontract.AgentTurnRequest{
		RequesterIdentity: agentcontract.RequesterIdentity{
			RequesterPersonID: activeTaskRun.RequesterPersonID,
		},
		ExistingTaskRunID: activeTaskRun.TaskRunID,
		Platform:          platform,
		ConversationID:    event.ConversationID,
		Prompt:            activeTaskRun.Prompt,
		ResponseLanguage:  event.Context.ResponseLanguage,
	}, "launch", "open_task_continuation", errorValue)
}

func continuedTaskLaunchRequest(launchRequest agentruntime.TaskLaunchRequest, event PlatformInboundEvent, instruction string) agentruntime.TaskLaunchRequest {
	continuedPrompt := firstNonEmptyString(strings.TrimSpace(event.Prompt), instruction)
	if continuedPrompt == "" {
		return launchRequest
	}
	launchRequest.Prompt = continuedPrompt
	launchRequest.IsRuntimeRestartResume = false
	return launchRequest
}

const recentlyFinishedTaskFollowUpWindow = 15 * time.Second

func (connectorRuntime *ConnectorRuntime) latestRecentlyFinishedConversationTask(personID string, event PlatformInboundEvent) (task.TaskRun, bool) {
	var latestTaskRun task.TaskRun
	isFound := false
	cutoff := time.Now().Add(-recentlyFinishedTaskFollowUpWindow)
	for _, taskRun := range connectorRuntime.taskRunService.ListTaskRunByPersonID(personID) {
		if !taskRun.SharesThreadWith(placementOf(event)) {
			continue
		}
		if isTaskControlActiveStatus(taskRun.Status) {
			continue
		}
		if taskRun.UpdatedAt.Before(cutoff) {
			continue
		}
		if !isFound || taskRun.UpdatedAt.After(latestTaskRun.UpdatedAt) {
			latestTaskRun = taskRun
			isFound = true
		}
	}
	return latestTaskRun, isFound
}

func (connectorRuntime *ConnectorRuntime) latestRunningConversationTask(personID string, event PlatformInboundEvent) (task.TaskRun, bool) {
	var latestTaskRun task.TaskRun
	isFound := false
	for _, taskRun := range connectorRuntime.activeTaskRunsForPerson(personID) {
		if !taskRun.SharesThreadWith(placementOf(event)) || taskRun.Status == task.TaskStatusWaitingApproval || taskRun.Status == task.TaskStatusWaitingUserInput {
			continue
		}
		if !isFound || taskRun.UpdatedAt.After(latestTaskRun.UpdatedAt) {
			latestTaskRun = taskRun
			isFound = true
		}
	}
	return latestTaskRun, isFound
}

func (connectorRuntime *ConnectorRuntime) hasRunningConversationTask(event PlatformInboundEvent) bool {
	personID, isFound := connectorRuntime.identityService.ResolvePersonIDByPlatformAccount(event.Platform, event.SenderID)
	if !isFound {
		return false
	}
	return slices.ContainsFunc(connectorRuntime.taskRunService.ListTaskRunByPersonID(personID), func(taskRun task.TaskRun) bool {
		return taskRun.SharesThreadWith(placementOf(event)) && connectorRuntime.taskRunService.IsTaskRunActuallyRunning(taskRun)
	})
}

func (connectorRuntime *ConnectorRuntime) taskFactsOf(taskRun task.TaskRun) inboundengagement.TaskFacts {
	return inboundengagement.TaskFacts{
		Prompt:  taskRun.Prompt,
		Status:  string(taskRun.Status),
		Summary: connectorRuntime.activeTaskEventSummary(taskRun.TaskRunID),
	}
}

var eventsThatReportNoProgress = []string{
	agentcontract.TaskEventTaskCreated,
	agentcontract.TaskEventTaskRunning,
	agentcontract.TaskEventLLMCall,
	agentcontract.TaskEventTaskSteerRequested,
}

func (connectorRuntime *ConnectorRuntime) activeTaskEventSummary(taskRunID string) string {
	events := connectorRuntime.taskRunService.ListTaskEvent(taskRunID)
	summaries := []string{}
	for index := len(events) - 1; index >= 0 && len(summaries) < 6; index-- {
		event := events[index]
		if slices.Contains(eventsThatReportNoProgress, event.Name) {
			continue
		}
		body := strings.TrimSpace(event.Body)
		if len(body) > 240 {
			body = body[:240]
		}
		summaries = append(summaries, strings.TrimSpace(event.Name)+" "+body)
	}
	if len(summaries) == 0 {
		return "No progress events have been recorded yet."
	}
	return strings.Join(summaries, "\n")
}
