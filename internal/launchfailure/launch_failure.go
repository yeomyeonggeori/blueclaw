package launchfailure

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/yeomyeonggeori/blueclaw/internal/callrecord"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueclaw/internal/wordsonly"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/taskstate"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

type Completer struct {
	taskRunService        taskstate.TaskRunStore
	languageModel         model.LanguageModelProvider
	companyLocaleProvider func() string
	wordsOnlyAnswerer     WordsOnlyAnswerer
}

type WordsOnlyAnswerer interface {
	Answer(context.Context, agentcontract.AgentTurnRequest) wordsonly.Outcome
}

func NewCompleter(taskRunService taskstate.TaskRunStore, languageModel model.LanguageModelProvider) *Completer {
	return &Completer{taskRunService: taskRunService, languageModel: languageModel}
}

func (completer *Completer) UseCompanyLocaleProvider(companyLocaleProvider func() string) {
	completer.companyLocaleProvider = companyLocaleProvider
}

func (completer *Completer) UseWordsOnlyAnswerer(wordsOnlyAnswerer WordsOnlyAnswerer) {
	completer.wordsOnlyAnswerer = wordsOnlyAnswerer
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
	wordsOnlyOutcome := completer.answerInWords(responseContext, request, launchFailureReport)
	failureNotice, noticeStatus := completer.noticeOf(responseContext, launchFailureReport, wordsOnlyOutcome)
	completer.taskRunService.AppendTaskEvent(taskRun.TaskRunID, task.TaskEventLaunchFailureReply, marshalEventBody(noticeStatus))
	completer.taskRunService.AppendTaskEvent(taskRun.TaskRunID, task.TaskEventLaunchFailureReport, marshalEventBody(launchFailureEvent{
		Phase:      phase,
		Report:     launchFailureReport,
		Generation: noticeStatus,
		WordsOnly:  wordsOnlyOutcome,
	}))
	failedTaskRun = persistTaskRunResult(completer.taskRunService, failedTaskRun, failureNotice.SendableMessage())
	return agentcontract.AgentTurnResult{
		TaskRun:       failedTaskRun,
		UserNotice:    failedTaskRun.Result,
		FailureNotice: failureNotice,
		ToolNames:     toolNamesForEvent(request.ToolSet),
	}
}

type launchFailureEvent struct {
	Phase      string                                      `json:"phase"`
	Report     agentcontract.FailureReport                 `json:"report"`
	Generation agentcontract.FailureNoticeGenerationStatus `json:"generation"`
	WordsOnly  *wordsonly.Outcome                          `json:"wordsOnly,omitempty"`
}

func (completer *Completer) answerInWords(ctx context.Context, request agentcontract.AgentTurnRequest, report agentcontract.FailureReport) *wordsonly.Outcome {
	if completer.wordsOnlyAnswerer == nil || report.Cause != agentcontract.FailureCauseUsageLimit {
		return nil
	}
	if report.CompletedSummary != "" || !wordsonly.Takes(request) {
		return nil
	}
	outcome := completer.wordsOnlyAnswerer.Answer(ctx, request)
	return &outcome
}

func (completer *Completer) noticeOf(ctx context.Context, report agentcontract.FailureReport, wordsOnlyOutcome *wordsonly.Outcome) (agentcontract.FailureNotice, agentcontract.FailureNoticeGenerationStatus) {
	if wordsOnlyOutcome != nil && wordsOnlyOutcome.Answer != "" {
		notice := wordsonly.Notice(wordsOnlyOutcome.Answer, report)
		return notice, agentcontract.FailureNoticeGenerationStatus{Source: notice.Source}
	}
	return (agentcontract.FailureNoticeGenerator{LanguageModel: completer.languageModel}).Generate(ctx, report)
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
