//go:build !nobundledharness

package connectors

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/approvalgate"
)

const expenseCardInput = `{"question":"택시비 48,000원을 승인할까요?","card":"root = Card(Column([title, actions]))"}`

type twoButtonCard struct{}

func (twoButtonCard) CompileCard(context.Context, string, string) (approvalgate.CompiledCard, error) {
	return approvalgate.CompiledCard{Actions: []approvalgate.CardAction{{Key: "approve_expense", Label: "승인"}, {Key: "reject_expense", Label: "반려"}}}, nil
}

func askWithACard(t *testing.T) *askedQuestion {
	t.Helper()
	asked := directMessageQuestion(t, &countingReplyReader{})
	asked.fixture.connectorRuntime.approvalGate.UseCardCompiler(twoButtonCard{})
	asked.callHeldTool(t, "ask_input", expenseCardInput)
	return asked
}

func TestACardQuestionGoesOutWithItsCardAndItsButtonsAsOptions(t *testing.T) {
	interaction := askWithACard(t).postedInteraction()

	if interaction == nil || interaction.Card != "root = Card(Column([title, actions]))" {
		t.Fatalf("the question went out with %+v, expected the card the model wrote for the messenger to draw", interaction)
	}
	if len(interaction.Options) != 2 || interaction.Options[0].Key != "approve_expense" || interaction.Options[1].Label != "반려" {
		t.Fatalf("the question offered %+v, expected each button as an option an app without cards can still answer", interaction.Options)
	}
}

func TestAPressedCardButtonCarriesTheValuesTheCardSent(t *testing.T) {
	asked := askWithACard(t)

	answer := asked.reply("반려", &AnsweredChoice{InteractionID: asked.hold(t).ID, Key: "reject_expense", Values: json.RawMessage(`{"note":"영수증이 없습니다"}`)})

	if !answer.ShouldResume {
		t.Fatalf("the press settled %+v, expected the run to resume", answer)
	}
	result := approvalgate.ChosenAnswerResult(asked.fixture.connectorRuntime.taskRunService.ListTaskEvent(asked.taskRun.TaskRunID), json.RawMessage(expenseCardInput))
	if result.Failure != nil || !strings.Contains(result.ContentText(), "반려") || !strings.Contains(result.ContentText(), "영수증이 없습니다") {
		t.Fatalf("the question returned %+v, expected the pressed button and the note it carried", result)
	}
	asked.expectClosedWith(t, "reject_expense")
}
