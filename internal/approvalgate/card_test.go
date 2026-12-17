//go:build !nobundledharness

package approvalgate

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/mcpserver"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

type scriptedCardCompiler struct {
	compiled CompiledCard
	asked    []string
}

func (compiler *scriptedCardCompiler) CompileCard(_ context.Context, platform string, card string) (CompiledCard, error) {
	compiler.asked = append(compiler.asked, platform+":"+card)
	return compiler.compiled, nil
}

func expenseCardQuestion(taskRunID string) mcpserver.ApprovalRequest {
	return mcpserver.ApprovalRequest{
		RequesterPersonID: "person-1",
		TaskRunID:         taskRunID,
		Platform:          "buzz",
		ToolName:          "ask_input",
		ToolInput:         json.RawMessage(`{"question":"택시비 48,000원을 승인할까요?","card":"root = Card(...)"}`),
	}
}

func approveOrReject() CompiledCard {
	return CompiledCard{Actions: []CardAction{{Key: "approve_expense", Label: "승인"}, {Key: "reject_expense", Label: "반려"}}}
}

func TestACardQuestionIsHeldWithItsButtonsAsTheChoices(t *testing.T) {
	gate, taskRunService, taskRun := gateFixture(t)
	compiler := &scriptedCardCompiler{compiled: approveOrReject()}
	gate.UseCardCompiler(compiler)

	outcome, errorValue := gate.AwaitApproval(context.Background(), expenseCardQuestion(taskRun.TaskRunID))

	if errorValue != nil || outcome.Decision != mcpserver.ApprovalDecisionHeld {
		t.Fatalf("a card with buttons is a question, held until it is answered, got %+v %v", outcome, errorValue)
	}
	if len(compiler.asked) != 1 || compiler.asked[0] != "buzz:root = Card(...)" {
		t.Fatalf("the card is checked by the messenger that draws it, got %v", compiler.asked)
	}
	offered := OfferedChoices(taskRunService.ListTaskEvent(taskRun.TaskRunID))
	if len(offered) != 2 || offered[0].Key != "approve_expense" || offered[1].Label != "반려" {
		t.Fatalf("each button's event is an answer the hold keeps, got %+v", offered)
	}
}

func TestACardTheMessengerRefusesIsReturnedToTheModelUnheld(t *testing.T) {
	gate, taskRunService, taskRun := gateFixture(t)
	gate.UseCardCompiler(&scriptedCardCompiler{compiled: CompiledCard{Refusal: "Function 'Txt' is not defined in the catalog"}})

	outcome, errorValue := gate.AwaitApproval(context.Background(), expenseCardQuestion(taskRun.TaskRunID))

	if errorValue != nil || outcome.Failure.Failure == nil || !strings.Contains(outcome.Failure.ContentText(), "'Txt'") {
		t.Fatalf("the model is told which line to fix, got %+v %v", outcome, errorValue)
	}
	if len(OfferedChoices(taskRunService.ListTaskEvent(taskRun.TaskRunID))) != 0 {
		t.Fatal("a refused card parks nothing")
	}
}

func TestACardIsRefusedWhereNoMessengerDrawsIt(t *testing.T) {
	gate, _, taskRun := gateFixture(t)
	question := expenseCardQuestion(taskRun.TaskRunID)
	question.Platform = ""
	gate.UseCardCompiler(&scriptedCardCompiler{compiled: approveOrReject()})

	outcome, _ := gate.AwaitApproval(context.Background(), question)

	if outcome.Failure.Failure == nil || !strings.Contains(outcome.Failure.ContentText(), "choices instead") {
		t.Fatalf("a conversation outside a messenger asks with choices, got %+v", outcome)
	}
}

func TestAPressedCardButtonAnswersWithTheValuesItSent(t *testing.T) {
	gate, taskRunService, taskRun := gateFixture(t)
	gate.UseCardCompiler(&scriptedCardCompiler{compiled: approveOrReject()})
	question := expenseCardQuestion(taskRun.TaskRunID)
	if _, errorValue := gate.AwaitApproval(context.Background(), question); errorValue != nil {
		t.Fatal(errorValue)
	}

	if _, errorValue := gate.SettlePressedAnswer(context.Background(), question, "reject_expense", json.RawMessage(`{"note":"영수증이 없습니다"}`), "test"); errorValue != nil {
		t.Fatalf("settle answer: %v", errorValue)
	}

	result := ChosenAnswerResult(taskRunService.ListTaskEvent(taskRun.TaskRunID), question.ToolInput)
	if result.Failure != nil || !strings.Contains(result.ContentText(), "반려") || !strings.Contains(result.ContentText(), "영수증이 없습니다") {
		t.Fatalf("the model reads the pressed button and what the card sent with it, got %+v", result)
	}
}

func TestACardQuestionNeedsTheGate(t *testing.T) {
	if !OffersChoices(toolcontract.ToolDefinition{Name: "ask_input"}, json.RawMessage(`{"question":"q","card":"root = Card(...)"}`)) {
		t.Fatal("a card is answered by pressing it, so it is held like a question with choices")
	}
}

func TestACardCannotNameAnEventAfterAnApprovalAnswer(t *testing.T) {
	gate, _, taskRun := gateFixture(t)
	gate.UseCardCompiler(&scriptedCardCompiler{compiled: CompiledCard{Actions: []CardAction{{Key: "approve", Label: "승인"}, {Key: "reject", Label: "반려"}}}})

	outcome, _ := gate.AwaitApproval(context.Background(), expenseCardQuestion(taskRun.TaskRunID))

	if outcome.Failure.Failure == nil || !strings.Contains(outcome.Failure.ContentText(), "approve, reject") {
		t.Fatalf("a button named reject would decline the question instead of answering it, so the model renames it, got %+v", outcome)
	}
}
