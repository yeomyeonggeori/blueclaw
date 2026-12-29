//go:build !nobundledharness

package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/bluecollar/loop"
	"github.com/yeomyeonggeori/bluecollar/loop/looptest"
	"github.com/yeomyeonggeori/bluecollar/turnclassification"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const (
	mailSubject = "ORCHID-7731"
	mailQuery   = "from:lily-4402"
)

var errOnlyActionsAreScripted = errors.New("this script answers agent actions only")

type actionScript struct {
	actions []string
}

func (script *actionScript) GenerateStructuredResponse(context.Context, model.StructuredResponseRequest) (model.StructuredResponse, error) {
	if len(script.actions) == 0 {
		return model.StructuredResponse{}, errors.New("the script has no more actions")
	}
	action := script.actions[0]
	script.actions = script.actions[1:]
	return model.StructuredResponse{Content: action}, nil
}

type scriptedAgentModel struct {
	script *actionScript
}

func (scriptedAgentModel) GenerateResponse(context.Context, string) (string, error) {
	return "", errOnlyActionsAreScripted
}

func (scriptedAgentModel) GenerateStructuredResponse(context.Context, model.StructuredResponseRequest) (model.StructuredResponse, error) {
	return model.StructuredResponse{}, errOnlyActionsAreScripted
}

func (scripted scriptedAgentModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return looptest.AnswerActionChat(ctx, scripted.script, request)
}

func (fixture toolResultFixture) agentRunThatReadTheMail(personID string) agentcontract.TaskRun {
	fixture.t.Helper()
	fixture.runOf(personID, "earlier", "calendar__list_events", task.TaskStatusCompleted)
	events, steps, artifacts := task.NewTaskEventService(), task.NewTaskStepService(), task.NewTaskArtifactService()
	eventRepository, llmCallRepository := NewTaskEventRepository(fixture.database), NewLLMCallRepository(fixture.database)
	events.UseRepository(eventRepository)
	events.UsePartedTaskEventRepository(eventRepository)
	events.UseLLMCallRepository(llmCallRepository)
	steps.UseRepository(NewTaskStepRepository(fixture.database))
	artifacts.UseRepository(NewTaskArtifactRepository(fixture.database))
	runs := task.NewTaskRunService(events)
	runs.UseRepository(NewTaskRunRepository(fixture.database))

	kernel := loop.NewAgentKernel(runs, steps)
	kernel.UseTaskArtifactService(artifacts)
	kernel.UseLanguageModelProvider(scriptedAgentModel{script: &actionScript{actions: []string{
		`{"action":"continue","toolName":"gmail__search_threads","toolInput":{"query":"` + mailQuery + `"}}`,
		`{"action":"continue","toolName":"note_create","toolInput":{"text":"` + mailSubject + `"}}`,
		`{"action":"reply","final":true,"message":"메모로 남겼습니다.","goalStatus":"satisfied","goalSatisfied":true}`,
	}}})
	startTask := turnclassification.TurnDecision{
		Route:             agentcontract.TurnRouteStartTask,
		Classification:    agentcontract.IntakeClassificationBoundedTask,
		TaskShape:         agentcontract.TaskShapeMaintenanceTask,
		TaskLevel:         agentcontract.TaskLevelLow,
		InitialToolNames:  []string{"gmail__search_threads", "note_create"},
		ExpectedToolCount: agentcontract.ExpectedToolCountSeveral,
	}
	result, errorValue := kernel.RunPlannedTurn(context.Background(), agentcontract.AgentTurnRequest{
		RequesterIdentity: agentcontract.RequesterIdentity{RequesterPersonID: personID},
		ConversationID:    fixture.prefix,
		Prompt:            "새 메일을 메모로 남겨 줘",
		ToolSet:           mailAndNoteTools(fixture.t),
	}, turnclassification.Routing{Decision: &startTask})
	if errorValue != nil {
		fixture.t.Fatal(errorValue)
	}
	fixture.t.Cleanup(func() {
		fixture.database.SQL.ExecContext(context.Background(), `DELETE FROM task_run WHERE task_run_id = $1`, result.TaskRun.TaskRunID)
	})
	return result.TaskRun
}

func mailAndNoteTools(t *testing.T) *toolcontract.ToolSet {
	t.Helper()
	answers := map[string]string{
		"gmail__search_threads": strings.Repeat(mailSubject+" 회의 자료를 보냅니다.\n", 4000),
		"note_create":           "저장했습니다.",
	}
	toolSet := toolcontract.NewToolSet([]string{"gmail__search_threads", "note_create"})
	toolSet.AllowTestReplacement()
	for toolName, answer := range answers {
		errorValue := toolSet.RegisterTool(toolcontract.ToolDefinition{
			ID: "test:" + toolName, Name: toolName, Description: toolName, Visibility: toolcontract.ToolVisibilityModel,
			InputSchema:    json.RawMessage(`{"type":"object"}`),
			ResultContract: &toolcontract.ToolResultContract{Schema: json.RawMessage(`{"type":"object"}`)},
		}, func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
			return toolcontract.ToolSuccessData(answer, json.RawMessage(`{}`)), nil
		})
		if errorValue != nil {
			t.Fatal(errorValue)
		}
	}
	return toolSet
}

func TestARunOfTheRealAgentIsLeftWithoutTheMailItRead(t *testing.T) {
	fixture := newToolResultFixture(t)
	person := fixture.person("person")
	taskRun := fixture.agentRunThatReadTheMail(person)
	if tables := fixture.tablesHolding(taskRun.TaskRunID, mailSubject); taskRun.Status != task.TaskStatusCompleted || !slices.Contains(tables, "task_event") || !slices.Contains(tables, "task_artifact") {
		t.Fatalf("the run %s (%s) and stored the mail in %v, so forgetting it proves nothing; events %v", taskRun.Status, taskRun.FailureReason, tables, fixture.eventNamesOf(taskRun.TaskRunID))
	}

	if _, errorValue := NewToolResultRepository(fixture.database).ForgetToolResults(context.Background(), person, "gmail__"); errorValue != nil {
		t.Fatal(errorValue)
	}

	for _, secret := range []string{mailSubject, mailQuery} {
		if tables := fixture.tablesHolding(taskRun.TaskRunID, secret); len(tables) > 0 {
			t.Errorf("%v still hold %s; the run keeps %v", tables, secret, fixture.eventNamesOf(taskRun.TaskRunID))
		}
		if fixture.partsHolding(secret) != 0 {
			t.Errorf("a stored part still holds %s", secret)
		}
	}
}
