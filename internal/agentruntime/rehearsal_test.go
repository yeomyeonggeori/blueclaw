package agentruntime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/launchfailure"
	"github.com/yeomyeonggeori/blueclaw/internal/learning"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func TestHeldEffectGateRunsReadsAndHoldsEveryOtherCall(t *testing.T) {
	ran := map[string]bool{}
	classes := []string{toolcontract.ToolSideEffectRead, toolcontract.ToolSideEffectNone, toolcontract.ToolSideEffectComputation, toolcontract.ToolSideEffectExternalSend, toolcontract.ToolSideEffectStateChange, ""}
	names := []string{}
	for _, sideEffectClass := range classes {
		names = append(names, "tool_"+firstNonEmptyString(sideEffectClass, "undeclared"))
	}
	toolSet := toolcontract.NewToolSet(names)
	for index, sideEffectClass := range classes {
		name := names[index]
		if errorValue := toolSet.RegisterTool(toolcontract.ToolDefinition{Name: name, Description: name, InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false}`), InputIntentSchema: json.RawMessage(`{"type":"object","additionalProperties":false}`), Visibility: toolcontract.ToolVisibilityModel, ResultContract: &toolcontract.ToolResultContract{}, SideEffectClass: sideEffectClass}, func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
			ran[name] = true
			return toolcontract.ToolSuccess("ran"), nil
		}); errorValue != nil {
			t.Fatal(errorValue)
		}
	}
	toolSet.UseToolCallGate(heldEffectGate{})
	results := map[string]toolcontract.ToolResult{}

	for _, name := range names {
		result, errorValue := toolSet.Invoke(context.Background(), toolcontract.ToolInvocation{ToolName: name, Input: json.RawMessage(`{}`)})
		if errorValue != nil {
			t.Fatal(errorValue)
		}
		results[name] = result
	}

	runs := map[string]bool{"tool_read": true, "tool_none": true, "tool_computation": true}
	for _, name := range names {
		if ran[name] != runs[name] {
			t.Errorf("%s ran = %v, want %v", name, ran[name], runs[name])
		}
		if !runs[name] && !strings.Contains(results[name].Output.Content, "Rehearsal") {
			t.Errorf("%s was neither run nor held: %+v", name, results[name])
		}
	}
}

type rehearsedTurnHarness struct {
	skillNames      []string
	hostInstruction string
	askResult       toolcontract.ToolResult
}

func (harness *rehearsedTurnHarness) RunTurn(ctx context.Context, request agentcontract.AgentTurnRequest) (agentcontract.AgentTurnResult, error) {
	for _, skill := range request.AvailableSkills {
		harness.skillNames = append(harness.skillNames, skill.Name)
	}
	harness.hostInstruction = request.HostInstruction
	result, errorValue := request.ToolSet.Invoke(toolcontract.WithTaskRunID(ctx, request.ExistingTaskRunID), toolcontract.ToolInvocation{ToolName: toolcontract.AskInputToolName, Input: json.RawMessage(`{"question":"which folder?"}`)})
	harness.askResult = result
	return agentcontract.AgentTurnResult{TaskRun: agentcontract.TaskRun{TaskRunID: request.ExistingTaskRunID, Status: agentcontract.TaskStatusCompleted}, FinishMessage: "filed"}, errorValue
}

type unreachableModelHarness struct {
	failuresLeft int
}

func (harness *unreachableModelHarness) RunTurn(_ context.Context, request agentcontract.AgentTurnRequest) (agentcontract.AgentTurnResult, error) {
	if harness.failuresLeft > 0 {
		harness.failuresLeft--
		return agentcontract.AgentTurnResult{}, errors.New("model endpoint returned 400")
	}
	return agentcontract.AgentTurnResult{TaskRun: agentcontract.TaskRun{TaskRunID: request.ExistingTaskRunID, Status: agentcontract.TaskStatusCompleted}, FinishMessage: "filed"}, nil
}

func rehearserOver(harness agentcontract.Harness) *Rehearser {
	builder := NewToolCatalogBuilder()
	realRuns := task.NewTaskRunService(task.NewTaskEventService())
	builder.UseTaskRunService(realRuns)
	return NewRehearser(NewTaskLauncher(harness, realRuns, builder), func() RehearsalStage {
		stageRuns, modelCalls := NewRehearsalTaskRuns()
		return RehearsalStage{Harness: harness, TaskRunService: stageRuns, LaunchFailureCompleter: launchfailure.NewCompleter(stageRuns, nil), ModelCalls: modelCalls}
	})
}

func TestARehearsalThatNeverRunsIsNotAnOutcome(t *testing.T) {
	outcome, errorValue := rehearserOver(&unreachableModelHarness{failuresLeft: 1}).Rehearse(context.Background(), learning.Experience{TaskID: "task-1", Audience: "person:person-1", Request: "회의록 정리해줘"}, nil)

	if errorValue == nil {
		t.Fatalf("a turn that never ran was handed to the judge as an outcome: %+v", outcome)
	}
}

func TestARehearsalHandsBackEveryModelCallItsLedgerHeard(t *testing.T) {
	stageRuns, modelCalls := NewRehearsalTaskRuns()
	taskRun := stageRuns.CreateTaskRunWithOrigin("person-1", task.TaskRunOrigin{}, "회의록 정리해줘")
	stageRuns.AppendLLMCall(taskRun.TaskRunID, agentcontract.LLMCallRecord{Kind: "structured", Exchange: &model.WireExchange{}})
	stageRuns.AppendLLMCall(taskRun.TaskRunID, agentcontract.LLMCallRecord{Kind: "chat"})

	records := modelCalls.recordsOf(stageRuns.ListTaskEvent(taskRun.TaskRunID))

	if len(records) != 2 || records[0].Exchange == nil || records[1].Kind != "chat" {
		t.Fatalf("records = %+v", records)
	}
}

func TestLearnedSkillsReachedAreReadFromTheLedger(t *testing.T) {
	events := []agentcontract.TaskEvent{
		{Name: agentcontract.TaskEventAgentInstructionsLoaded, Body: `{"activeGoal":{"selectedSkillNames":["learned/meeting-notes","calendar"]}}`},
		{Name: agentcontract.ToolTaskEventName(toolcontract.SkillSearchToolName, agentcontract.ToolTaskEventRequestedSuffix), Body: `{"input":{"name":"learned/followups"}}`},
	}

	reached := learnedSkillsReached(events)

	if strings.Join(reached, ",") != "meeting-notes,followups" {
		t.Fatalf("reached = %v", reached)
	}
}

func TestRehearsalRunsOnItsOwnLedgerWithTheSkillsItWasGiven(t *testing.T) {
	realRuns := task.NewTaskRunService(task.NewTaskEventService())
	builder := NewToolCatalogBuilder()
	builder.UseTaskRunService(realRuns)
	builder.UseLearnedSkillLoader(func(string) []learning.Skill {
		t.Fatal("a rehearsal read the learned skills in use instead of the ones it was given")
		return nil
	})
	launcher := NewTaskLauncher(&rehearsedTurnHarness{}, realRuns, builder)
	stageRuns, modelCalls := NewRehearsalTaskRuns()
	harness := &rehearsedTurnHarness{}
	rehearser := NewRehearser(launcher, func() RehearsalStage {
		return RehearsalStage{Harness: harness, TaskRunService: stageRuns, LaunchFailureCompleter: launchfailure.NewCompleter(stageRuns, nil), ModelCalls: modelCalls}
	})
	skills := []learning.Skill{
		{ID: "meeting-notes", Audience: "person:person-1", Description: "Where meeting notes go", Instruction: "---\nname: meeting-notes\ndescription: Where meeting notes go\n---\nFile them under meetings.", Status: "active", Verification: learning.VerificationRehearsed},
		{ID: "unrehearsed", Audience: "person:person-1", Description: "Old", Instruction: "---\nname: unrehearsed\ndescription: Old\n---\nOld steps.", Status: "active", Verification: "evidence-reviewed"},
	}

	outcome, errorValue := rehearser.Rehearse(context.Background(), learning.Experience{TaskID: "task-1", Audience: "person:person-1", Request: "회의록 정리해줘"}, skills)
	if errorValue != nil {
		t.Fatal(errorValue)
	}

	if len(realRuns.ListTaskRun()) != 0 {
		t.Fatalf("a rehearsal wrote %d task runs into the real ledger", len(realRuns.ListTaskRun()))
	}
	if !strings.Contains(harness.askResult.Output.Content, "Rehearsal") {
		t.Fatalf("asking the person was not held: %+v", harness.askResult)
	}
	if strings.Join(harness.skillNames, ",") != "learned/meeting-notes" {
		t.Fatalf("the agent could choose %v, want only the rehearsed learned skill", harness.skillNames)
	}
	if !strings.Contains(string(outcome.Outcome), "filed") {
		t.Fatalf("the rehearsal outcome lost the reply: %+v", outcome)
	}
}
