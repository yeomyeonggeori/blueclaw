package runsharing

import (
	"context"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/model"
)

type repeatingModel struct {
	model.LanguageModelProvider
	answer string
	asked  *model.StructuredResponseRequest
}

func (repeating repeatingModel) GenerateStructuredResponse(_ context.Context, request model.StructuredResponseRequest) (model.StructuredResponse, error) {
	*repeating.asked = request
	return model.StructuredResponse{Content: repeating.answer}, nil
}

func TestTheModelIsHandedTheFactsAndTheLanguageOfTheCompany(t *testing.T) {
	var asked model.StructuredResponseRequest
	message, errorValue := WordMessage(context.Background(), repeatingModel{answer: `{"message":" 보여 줄까요? "}`, asked: &asked}, MessageFacts{Situation: StateRequested, Administrator: "이샘플", Requester: "박예시", Request: "회의록 정리", ResponseLanguage: "ko"})
	if errorValue != nil || message != "보여 줄까요?" {
		t.Fatalf("worded %q, %v", message, errorValue)
	}
	prompt := ""
	for _, part := range asked.Messages {
		prompt += part.Content + "\n"
	}
	for _, fact := range []string{"이샘플", "박예시", "회의록 정리", `"situation":"requested"`, "Korean"} {
		if !strings.Contains(prompt, fact) {
			t.Errorf("the model was not told %s", fact)
		}
	}
}

func TestNothingIsSentWhenNothingWasWorded(t *testing.T) {
	var asked model.StructuredResponseRequest
	for _, answer := range []string{`{"message":" "}`, `not a document`} {
		if message, errorValue := WordMessage(context.Background(), repeatingModel{answer: answer, asked: &asked}, MessageFacts{}); errorValue == nil {
			t.Errorf("%s became the message %q", answer, message)
		}
	}
	if _, errorValue := WordMessage(context.Background(), nil, MessageFacts{}); errorValue == nil {
		t.Error("a message was worded without a model")
	}
}
