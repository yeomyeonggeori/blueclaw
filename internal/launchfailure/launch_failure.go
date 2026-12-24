package launchfailure

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/yeomyeonggeori/blueclaw/internal/callrecord"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/taskstate"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

type Completer struct {
	taskRunService        taskstate.TaskRunStore
	languageModel         model.LanguageModelProvider
	companyLocaleProvider func() string
}

func NewCompleter(taskRunService taskstate.TaskRunStore, languageModel model.LanguageModelProvider) *Completer {
	return &Completer{taskRunService: taskRunService, languageModel: languageModel}
}

func (completer *Completer) UseCompanyLocaleProvider(companyLocaleProvider func() string) {
	completer.companyLocaleProvider = companyLocaleProvider
}

func (completer *Completer) responseLanguage(request agentcontract.AgentTurnRequest) string {
	if completer.companyLocaleProvider == nil {
		return request.ResponseLanguage
	}
	return toolcontract.ResolveResponseLanguage(request.ResponseLanguage, completer.companyLocaleProvider())
}

func (completer *Completer) CompleteLaunchFailure(responseContext context.Context, request agentcontract.AgentTurnRequest, phase string, stepName string, errorValue error) agentcontract.AgentTurnResult {
	taskRun, createError := completer.taskRunForLaunchFailure(request)
	reason := firstNonEmptyString(errorText(errorValue), errorText(createError))
	if createError != nil {
		reason = strings.TrimSpace(reason + "; task_run_create=" + createError.Error())
	}
	failedTaskRun, failError := completer.taskRunService.FailTaskRun(taskRun.TaskRunID, reason)
	if failError != nil {
		taskRun.Status = agentcontract.TaskStatusFailed
		taskRun.FailureReason = firstNonEmptyString(reason, failError.Error())
		failedTaskRun = taskRun
	}
	launchFailureReport := agentcontract.FailureReport{
		Phase:              phase,
		StepName:           stepName,
		StopReason:         reason,
		SafeFailureSummary: reason,
		RawError:           reason,
		CompletedSummary:   callrecord.SucceededChanges(completer.taskRunService.ListTaskEvent(taskRun.TaskRunID)),
		OriginalRequest:    request.Prompt,
		ResponseLanguage:   completer.responseLanguage(request),
		DiagnosticEventID:  agentcontract.DiagnosticEventID(request, taskRun.TaskRunID, phase),
		Cause:              agentcontract.FailureCauseOf(errorValue),
	}
	failureNotice, noticeStatus := (agentcontract.FailureNoticeGenerator{LanguageModel: completer.languageModel}).Generate(responseContext, launchFailureReport)
	completer.taskRunService.AppendTaskEvent(taskRun.TaskRunID, task.TaskEventLaunchFailureReply, marshalEventBody(noticeStatus))
	completer.taskRunService.AppendTaskEvent(taskRun.TaskRunID, task.TaskEventLaunchFailureReport, marshalEventBody(map[string]any{
		"phase":      phase,
		"report":     launchFailureReport,
		"generation": noticeStatus,
	}))
	failedTaskRun = persistTaskRunResult(completer.taskRunService, failedTaskRun, failureNotice.SendableMessage())
	return agentcontract.AgentTurnResult{
		TaskRun:       failedTaskRun,
		UserNotice:    failedTaskRun.Result,
		FailureNotice: failureNotice,
		ToolNames:     toolNamesForEvent(request.ToolSet),
	}
}

func (completer *Completer) taskRunForLaunchFailure(request agentcontract.AgentTurnRequest) (agentcontract.TaskRun, error) {
	if taskRunID := strings.TrimSpace(request.ExistingTaskRunID); taskRunID != "" {
		if taskRun, isFound := completer.taskRunService.FindTaskRun(taskRunID); isFound {
			return taskRun, nil
		}
	}
	return completer.taskRunService.CreateTaskRunWithOriginAndError(request.RequesterPersonID, taskstate.TaskRunOrigin{
		ConversationID: request.ConversationID,
		ReplyTargetID:  request.OriginReplyTargetID,
		IsThread:       request.OriginIsThread,
	}, request.Prompt)
}

func persistTaskRunResult(taskRunService taskstate.TaskRunStore, taskRun agentcontract.TaskRun, result string) agentcontract.TaskRun {
	persistedTaskRun, errorValue := taskRunService.RecordTaskRunResult(taskRun.TaskRunID, result)
	if errorValue != nil {
		taskRun.Result = result
		return taskRun
	}
	return persistedTaskRun
}

func toolNamesForEvent(toolSet *toolcontract.ToolSet) []string {
	if toolSet == nil {
		return nil
	}
	return toolSet.ListToolNames()
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if trimmedValue := strings.TrimSpace(value); trimmedValue != "" {
			return trimmedValue
		}
	}
	return ""
}

func errorText(errorValue error) string {
	if errorValue == nil {
		return ""
	}
	return errorValue.Error()
}

func marshalEventBody(value any) string {
	body, errorValue := json.Marshal(value)
	if errorValue != nil {
		return ""
	}
	return string(body)
}
