//go:build !nobundledharness

package modelstandin

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

func aFilePlay(key string) map[string]any {
	return map[string]any{
		"key":          key,
		"addressing":   map[string]any{"target": "bot", "shouldRespond": true},
		"turnDecision": map[string]any{"route": "start_task", "classification": "bounded_task", "initialToolNames": []string{"write"}},
		"answers":      map[string]any{"bluecollar_turn_router": map[string]any{"expectedResults": []any{}}},
		"actions": []map[string]any{
			{"toolName": "write", "arguments": map[string]any{"content": key, "path": "rig-" + key + ".txt"}},
			{"toolName": "reply", "arguments": map[string]any{"final": true, "goalSatisfied": true, "goalStatus": "satisfied", "message": key}},
		},
	}
}

func fileTool() model.ChatCompletionTool {
	return model.ChatCompletionTool{Type: "function", Function: model.ChatCompletionFunction{Name: "write", Parameters: json.RawMessage(`{"type":"object"}`)}}
}

func (running standIn) act(request string, callsMade int) (model.ChatCompletionToolCall, error) {
	messages := []model.ChatCompletionMessage{{Role: "system", Content: "rules"}, {Role: "user", Content: request}}
	for index := range callsMade {
		callID := fmt.Sprintf("observation-%d", index)
		messages = append(messages,
			model.ChatCompletionMessage{Role: "assistant", ToolCalls: []model.ChatCompletionToolCall{{ID: callID, Type: "function", Function: model.ChatCompletionToolCallFunction{Name: "write", Arguments: "{}"}}}},
			model.ChatCompletionMessage{Role: "tool", ToolCallID: callID, Content: "written"},
		)
	}
	messages = append(messages, model.ChatCompletionMessage{Role: "user", Content: fmt.Sprintf("<runtime kind=\"state\">\nTool calls: %d used.\n</runtime>", callsMade)})
	response, errorValue := running.languageModel().GenerateChatCompletion(context.Background(), model.ChatCompletionRequest{
		Messages: messages,
		Tools:    []model.ChatCompletionTool{fileTool(), replyTool()},
	})
	if errorValue != nil {
		return model.ChatCompletionToolCall{}, errorValue
	}
	return response.Message.ToolCalls[0], nil
}

func mustCall(t *testing.T, toolCall model.ChatCompletionToolCall, errorValue error, toolName string, arguments string) {
	t.Helper()
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if toolCall.Function.Name != toolName || toolCall.Function.Arguments != arguments {
		t.Fatalf("expected %s %s, got %+v", toolName, arguments, toolCall)
	}
}

func TestAPlayDecidesAndAnswersEveryCallOfTheRunItsKeyNames(t *testing.T) {
	running := startStandIn(t)
	running.mustScript(t, "/script/play", aFilePlay("k1"))

	decided, errorValue := running.decisionModel().Decide(context.Background(), model.DecisionRequest{
		State: map[string]any{"messages": []map[string]string{{"text": "write the file k1"}}},
		Questions: map[string]model.DecisionQuestion{
			"m1." + agentcontract.IntakeQuestionWork:      model.ChoiceQuestion{Instructions: "work"}.Question(),
			"m1." + agentcontract.IntakeQuestionTaskShape: model.ChoiceQuestion{Instructions: "shape"}.Question(),
		},
	})
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if work := decided.Answers["m1."+agentcontract.IntakeQuestionWork].Choice; work != string(agentcontract.WorkEasy) {
		t.Fatalf("expected the play's turn to read as easy work, got %q", work)
	}
	routed, errorValue := running.languageModel().GenerateStructuredResponse(context.Background(), model.StructuredResponseRequest{
		Messages:               []model.Message{{Role: "user", Content: "write the file k1"}},
		StructuredOutputSchema: model.StructuredOutputSchema{Name: "bluecollar_turn_router", Document: `{"type":"object"}`},
	})
	if errorValue != nil || routed.Content != `{"expectedResults":[]}` {
		t.Fatalf("expected the play's router answer, got %q, %v", routed.Content, errorValue)
	}
	toolCall, errorValue := running.act("write the file k1", 0)
	mustCall(t, toolCall, errorValue, "write", `{"content":"k1","path":"rig-k1.txt"}`)
	toolCall, errorValue = running.act("write the file k1", 1)
	mustCall(t, toolCall, errorValue, "reply", `{"final":true,"goalSatisfied":true,"goalStatus":"satisfied","message":"k1"}`)
	running.mustBeSettled(t)
}

func TestARunResumedOnAnotherBoxIsAnsweredFromWhereItsTranscriptStands(t *testing.T) {
	running := startStandIn(t)
	running.mustScript(t, "/script/play", aFilePlay("k1"))

	for range 2 {
		toolCall, errorValue := running.act("write the file k1", 1)
		mustCall(t, toolCall, errorValue, "reply", `{"final":true,"goalSatisfied":true,"goalStatus":"satisfied","message":"k1"}`)
	}
	running.mustBeSettled(t)
}

func TestTwoRunsAtOnceAreEachAnsweredFromTheirOwnPlay(t *testing.T) {
	running := startStandIn(t)
	running.mustScript(t, "/script/play", aFilePlay("k1"))
	running.mustScript(t, "/script/play", aFilePlay("k2"))

	toolCall, errorValue := running.act("write the file k1", 0)
	mustCall(t, toolCall, errorValue, "write", `{"content":"k1","path":"rig-k1.txt"}`)
	toolCall, errorValue = running.act("write the file k2", 0)
	mustCall(t, toolCall, errorValue, "write", `{"content":"k2","path":"rig-k2.txt"}`)
	toolCall, errorValue = running.act("write the file k1", 1)
	mustCall(t, toolCall, errorValue, "reply", `{"final":true,"goalSatisfied":true,"goalStatus":"satisfied","message":"k1"}`)
	running.mustBeSettled(t)
}

func TestARequestCarryingAnEarlierKeyIsAnsweredByTheKeyItCarriesLast(t *testing.T) {
	running := startStandIn(t)
	running.mustScript(t, "/script/play", aFilePlay("k1"))
	running.mustScript(t, "/script/play", aFilePlay("k2"))

	toolCall, errorValue := running.act("after k1, write the file k2", 0)
	mustCall(t, toolCall, errorValue, "write", `{"content":"k2","path":"rig-k2.txt"}`)
	if unconsumed := running.server.Leftovers().Unconsumed[unaskedPlaysName]; unconsumed != 1 {
		t.Fatalf("expected the play only quoted to stay unasked, got %d", unconsumed)
	}
}

func TestARunPastItsPlaysLastActionIsRefused(t *testing.T) {
	running := startStandIn(t)
	running.mustScript(t, "/script/play", aFilePlay("k1"))

	if _, errorValue := running.act("write the file k1", 2); errorValue == nil {
		t.Fatal("expected a run past the play's last action to fail")
	}
	running.mustHaveRefused(t, "the play k1 scripts 2 actions and its run has made 2 calls")
}

func TestAPlaysNextToolTheRequestDidNotOfferIsRefused(t *testing.T) {
	running := startStandIn(t)
	play := aFilePlay("k1")
	play["actions"] = []map[string]any{{"toolName": "bash", "arguments": map[string]any{"command": "sleep 1"}}}
	running.mustScript(t, "/script/play", play)

	if _, errorValue := running.act("write the file k1", 0); errorValue == nil {
		t.Fatal("expected a call to a tool nobody offered to fail")
	}
	running.mustHaveRefused(t, "the play k1 calls bash next, which the request did not offer")
}

func TestAStructuredCallAPlayLeavesOutIsAnsweredAsAnyOther(t *testing.T) {
	running := startStandIn(t)
	running.mustScript(t, "/script/play", aFilePlay("k1"))
	running.mustScript(t, "/script/structured", map[string]any{"schemaName": "bluecollar_expected_changes", "document": map[string]any{"expectedChanges": []any{}}})

	response, errorValue := running.languageModel().GenerateStructuredResponse(context.Background(), model.StructuredResponseRequest{
		Messages:               []model.Message{{Role: "user", Content: "write the file k1"}},
		StructuredOutputSchema: model.StructuredOutputSchema{Name: "bluecollar_expected_changes", Document: `{"type":"object"}`},
	})
	if errorValue != nil || response.Content != `{"expectedChanges":[]}` {
		t.Fatalf("expected the queued answer, got %q, %v", response.Content, errorValue)
	}
	running.mustBeSettled(t)
}

func TestAPlayNobodyAskedAboutIsLeftOver(t *testing.T) {
	running := startStandIn(t)
	running.mustScript(t, "/script/play", aFilePlay("k1"))

	if unconsumed := running.server.Leftovers().Unconsumed[unaskedPlaysName]; unconsumed != 1 {
		t.Fatalf("expected one unasked play, got %+v", running.server.Leftovers())
	}
}

func TestAPlayNamingNoKeyIsRejected(t *testing.T) {
	running := startStandIn(t)
	play := aFilePlay("")

	if response := running.script(t, "/script/play", play); response.StatusCode != 400 {
		t.Fatalf("expected a play without a key to be rejected, got %d", response.StatusCode)
	}
}
