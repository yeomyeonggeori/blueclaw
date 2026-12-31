//go:build !nobundledharness

package approvalgate

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/callrecord"
	"github.com/yeomyeonggeori/blueclaw/internal/mcpserver"
	"github.com/yeomyeonggeori/bluecollar/approval"
	"github.com/yeomyeonggeori/blueprotocol/holdrecord"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func TestTheWordingIsHandedOnlyTheInputsTheToolDeclares(t *testing.T) {
	gate, _, taskRun := gateFixture(t)
	languageModel := &wordingLanguageModel{question: "명령을 실행할까요?"}
	gate.UseQuestionWorder(approval.NewWorder(languageModel))
	request := approvalRequestFixture(taskRun.TaskRunID)
	request.ToolName = "bash"
	request.ToolInput = json.RawMessage(`{"command":"rm -r build","approvalReason":"빌드를 다시 하기 위해"}`)
	request.ApprovalInputFields = []string{"command"}

	gate.AwaitApproval(context.Background(), request)

	wordingContext := marshalRequestMessages(languageModel.lastRequest)
	if strings.Contains(wordingContext, "approvalReason") || !strings.Contains(wordingContext, "rm -r build") {
		t.Fatalf("expected the declared input to reach the wording and the reason to stay out, got %s", wordingContext)
	}
}

func TestTheTurnGateHandsTheToolsApprovalFactsToTheWording(t *testing.T) {
	gate, _, taskRun := gateFixture(t)
	languageModel := &wordingLanguageModel{question: "삭제할까요?"}
	gate.UseQuestionWorder(approval.NewWorder(languageModel))
	toolSet := toolcontract.NewToolSet([]string{"file_delete"})
	toolSet.AllowTestReplacement()
	registerDeletingTool(t, toolSet)
	toolSet.UseToolCallGate(gate.TurnGate(TurnContext{RequesterPersonID: "person-1"}))

	toolSet.Invoke(toolcontract.WithTaskRunID(context.Background(), taskRun.TaskRunID), toolcontract.ToolInvocation{ToolName: "file_delete", Input: json.RawMessage(`{"path":"~/a.md","note":"x"}`)})

	wordingContext := marshalRequestMessages(languageModel.lastRequest)
	for _, expectedFragment := range []string{`"operation":"file_delete"`, `"quotedBelow":"path"`} {
		if !strings.Contains(wordingContext, expectedFragment) {
			t.Fatalf("expected %q in %s", expectedFragment, wordingContext)
		}
	}
	if strings.Contains(wordingContext, `"note"`) || strings.Contains(wordingContext, "~/a.md") {
		t.Fatalf("an undeclared input is not what the action does, and a quoted one is the runtime's to show, got %s", wordingContext)
	}
}

func TestTheTurnGateAsksInTheVoiceTheLauncherGives(t *testing.T) {
	gate, _, taskRun := gateFixture(t)
	languageModel := &wordingLanguageModel{question: "삭제할까요?"}
	gate.UseQuestionWorder(approval.NewWorder(languageModel))
	toolSet := toolcontract.NewToolSet([]string{"file_delete"})
	toolSet.AllowTestReplacement()
	registerDeletingTool(t, toolSet)
	voice := "- Your name is 샘플봇.\n- Call them 박예시 님."
	toolSet.UseToolCallGate(gate.TurnGate(TurnContext{RequesterPersonID: "person-1", Voice: voice}))

	toolSet.Invoke(toolcontract.WithTaskRunID(context.Background(), taskRun.TaskRunID), toolcontract.ToolInvocation{ToolName: "file_delete", Input: json.RawMessage(`{"path":"~/a.md"}`)})

	if wordingContext := marshalRequestMessages(languageModel.lastRequest); !strings.Contains(wordingContext, "Call them 박예시 님.") {
		t.Fatalf("the question is asked in the voice the agent speaks to this requester in, got %s", wordingContext)
	}
}

func TestAQuestionIsHandedWhatTheRunDidSinceItLastSpoke(t *testing.T) {
	gate, taskRunService, taskRun := gateFixture(t)
	languageModel := &wordingLanguageModel{question: "이렇게 보낼까요?"}
	gate.UseQuestionWorder(approval.NewWorder(languageModel))
	channelAdd := toolcontract.ToolDescriptor{Name: "channel_add", SideEffectClass: toolcontract.ToolSideEffectExternalWrite}
	callrecord.Start(taskRunService, taskRun.TaskRunID, channelAdd, json.RawMessage(`{}`)).Finish(toolcontract.ToolSuccess("예시사업 정리"), nil)

	gate.AwaitApproval(context.Background(), approvalRequestFixture(taskRun.TaskRunID))
	if wordingContext := marshalRequestMessages(languageModel.lastRequest); !strings.Contains(wordingContext, "channel_add succeeded: 예시사업 정리") {
		t.Fatalf("a channel made on the way to the question is told with it, got %s", wordingContext)
	}

	recordDecision(taskRunService, taskRun.TaskRunID, holdrecord.DecisionReject)
	taskRunService.AdvanceTaskRun(taskRun.TaskRunID, "default")
	secondRequest := approvalRequestFixture(taskRun.TaskRunID)
	secondRequest.ToolInput = json.RawMessage(`{"eventID":"event-2"}`)
	gate.AwaitApproval(context.Background(), secondRequest)
	if wordingContext := marshalRequestMessages(languageModel.lastRequest); !strings.Contains(wordingContext, "event-2") || strings.Contains(wordingContext, "channel_add") {
		t.Fatalf("the next question does not repeat what the last one told, got %s", wordingContext)
	}
}

func TestAHeldCallRemembersTheHarnessSessionTheCallCameFrom(t *testing.T) {
	gate, taskRunService, taskRun := gateFixture(t)
	gate.UseQuestionWorder(approval.NewWorder(&wordingLanguageModel{question: "삭제할까요?"}))
	toolSet := toolcontract.NewToolSet([]string{"file_delete"})
	toolSet.AllowTestReplacement()
	registerDeletingTool(t, toolSet)
	toolSet.UseToolCallGate(gate.TurnGate(TurnContext{RequesterPersonID: "person-1"}))
	session := mcpserver.HarnessSession{HarnessName: "claude-code", SessionID: "session-uuid", IsResumable: true}

	toolSet.Invoke(mcpserver.WithHarnessSession(toolcontract.WithTaskRunID(context.Background(), taskRun.TaskRunID), session), toolcontract.ToolInvocation{ToolName: "file_delete", Input: json.RawMessage(`{"path":"~/a.md"}`)})

	holds := holdrecord.Holds(taskRunService.ListTaskEvent(taskRun.TaskRunID))
	if len(holds) != 1 || holds[0].Call.HarnessSession != session {
		t.Fatalf("a held call resumes the harness session it came from, got %+v", holds)
	}
}

func registerDeletingTool(t *testing.T, toolSet *toolcontract.ToolSet) {
	t.Helper()
	errorValue := toolSet.RegisterTool(toolcontract.ToolDefinition{
		ID:                  "test:file_delete",
		Name:                "file_delete",
		Description:         "file_delete",
		Visibility:          toolcontract.ToolVisibilityModel,
		InputSchema:         json.RawMessage(`{"type":"object"}`),
		RequiresApproval:    true,
		ApprovalInputFields: []string{"path"},
		ApprovalQuotedField: "path",
		SideEffectClass:     toolcontract.ToolSideEffectStateChange,
		ResultContract:      &toolcontract.ToolResultContract{Schema: json.RawMessage(`{"type":"object"}`)},
	}, func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
		return toolcontract.ToolSuccessData("done", json.RawMessage(`{}`)), nil
	})
	if errorValue != nil {
		t.Fatalf("expected the tool to register: %v", errorValue)
	}
}

func TestTheChoicesATargetCarriesAreHandedToTheWording(t *testing.T) {
	gate, _, taskRun, _, _ := choiceGate(t)
	languageModel := &wordingLanguageModel{question: "지금 업데이트할까요?"}
	gate.UseQuestionWorder(approval.NewWorder(languageModel))

	gate.AwaitApproval(context.Background(), hostUpdateRequest(taskRun.TaskRunID))

	wordingContext := marshalRequestMessages(languageModel.lastRequest)
	if !strings.Contains(wordingContext, `"key":"offHours"`) || !strings.Contains(wordingContext, laterStartsAt) {
		t.Fatalf("the question offers exactly the choices the host computed, got %s", wordingContext)
	}
}

func TestATargetsStartReachesTheSentenceOnTheRequestersClock(t *testing.T) {
	gate, _, taskRun := gateFixture(t)
	languageModel := &wordingLanguageModel{question: "삭제할까요?"}
	gate.UseQuestionWorder(approval.NewWorder(languageModel))
	gate.UseApprovalTargetResolver(resolvedTargetResolver())
	toolSet := toolcontract.NewToolSet([]string{"file_delete"})
	toolSet.AllowTestReplacement()
	registerDeletingTool(t, toolSet)
	toolSet.UseToolCallGate(gate.TurnGate(TurnContext{RequesterPersonID: "person-1", ResponseLanguage: "ko", RequesterTimeZone: "America/Los_Angeles"}))

	toolSet.Invoke(toolcontract.WithTaskRunID(context.Background(), taskRun.TaskRunID), toolcontract.ToolInvocation{ToolName: "file_delete", Input: json.RawMessage(`{"path":"~/a.md"}`)})

	wordingContext := marshalRequestMessages(languageModel.lastRequest)
	if !strings.Contains(wordingContext, "2026년 8월 17일 (월) 오후 10:00") || strings.Contains(wordingContext, "2026-08-18T14:00:00+09:00") {
		t.Fatalf("the sentence is handed the start on a Los Angeles requester's own clock, got %s", wordingContext)
	}
}
