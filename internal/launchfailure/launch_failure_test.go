package launchfailure

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/callrecord"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func noticeLanguageFor(t *testing.T, requestLanguage string) string {
	t.Helper()
	completer := NewCompleter(task.NewTaskRunService(task.NewTaskEventService()), nil)
	completer.UseCompanyLocaleProvider(func() string { return "ko" })
	turnResult := completer.CompleteLaunchFailure(context.Background(), agentcontract.AgentTurnRequest{
		RequesterIdentity: agentcontract.RequesterIdentity{RequesterPersonID: "person-1"},
		Prompt:            "주간 보고 써줘",
		ResponseLanguage:  requestLanguage,
	}, "launch", "task_retry", errors.New("the agent could not be reached"))
	return turnResult.FailureNotice.Language
}

func TestARawFailureNoticeSaysWhyTheModelFailed(t *testing.T) {
	completer := NewCompleter(task.NewTaskRunService(task.NewTaskEventService()), nil)
	modelFailure := fmt.Errorf("turn router: %w", model.EndpointError{StatusCode: http.StatusPaymentRequired, Reason: errors.New("decisions endpoint answered 402 Payment Required")})

	turnResult := completer.CompleteLaunchFailure(context.Background(), agentcontract.AgentTurnRequest{
		RequesterIdentity: agentcontract.RequesterIdentity{RequesterPersonID: "person-1"},
		Prompt:            "주간 보고 써줘",
	}, "launch", "agent_turn", modelFailure)

	if turnResult.FailureNotice.Cause != agentcontract.FailureCauseAdministrator {
		t.Fatalf("expected the notice to say an administrator has to act, got %+v", turnResult.FailureNotice)
	}
}

func TestAFailureNoticeSaysTheMemberReachedTheirCreditLimit(t *testing.T) {
	completer := NewCompleter(task.NewTaskRunService(task.NewTaskEventService()), nil)
	refusal := model.AnsweredEndpointError(http.StatusPaymentRequired, []byte(`{"error":"usage_limit"}`), errors.New(`decisions endpoint answered 402 Payment Required: {"error":"usage_limit"}`))

	turnResult := completer.CompleteLaunchFailure(context.Background(), agentcontract.AgentTurnRequest{
		RequesterIdentity: agentcontract.RequesterIdentity{RequesterPersonID: "person-1"},
		Prompt:            "주간 보고 써줘",
	}, "launch", "agent_turn", fmt.Errorf("turn router: %w", refusal))

	if turnResult.FailureNotice.Cause != agentcontract.FailureCauseUsageLimit {
		t.Fatalf("expected the notice to say the member's usage limit was reached, got %+v", turnResult.FailureNotice)
	}
}

func TestAFailureNoticeWithNoLanguageOfItsOwnIsWrittenInTheCompanysLanguage(t *testing.T) {
	if language := noticeLanguageFor(t, ""); language != "ko" {
		t.Fatalf("expected the company's language, got %q", language)
	}
}

func TestAFailureNoticeKeepsTheLanguageItWasAskedIn(t *testing.T) {
	if language := noticeLanguageFor(t, "en"); language != "en" {
		t.Fatalf("expected the request's own language, got %q", language)
	}
}

func TestAFailureReportCarriesWhatTheRunHadAlreadyDone(t *testing.T) {
	taskRunService := task.NewTaskRunService(task.NewTaskEventService())
	taskRun := taskRunService.CreateTaskRun("person-1", "conversation-1", "플러그인 깔아줘")
	callrecord.Start(taskRunService, taskRun.TaskRunID, toolcontract.ToolDescriptor{Name: "plugin_add", SideEffectClass: toolcontract.ToolSideEffectWorkspaceWrite}, nil).Finish(toolcontract.ToolSuccess("google-workspace 0.1.0"), nil)

	NewCompleter(taskRunService, nil).CompleteLaunchFailure(context.Background(), agentcontract.AgentTurnRequest{
		ExistingTaskRunID: taskRun.TaskRunID,
		Prompt:            taskRun.Prompt,
	}, "launch", "auto_resume", errors.New("waited a day for the answer"))

	for _, event := range taskRunService.ListTaskEvent(taskRun.TaskRunID) {
		if event.Name == task.TaskEventLaunchFailureReport && strings.Contains(event.Body, `"completedSummary":"plugin_add succeeded: google-workspace 0.1.0"`) {
			return
		}
	}
	t.Fatal("the notice was worded without knowing the plugin was installed, so it would say it was not")
}
