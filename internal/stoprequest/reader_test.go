package stoprequest

import (
	"context"
	"errors"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/model"
)

type answeringModel struct {
	answers    map[string]model.DecisionAnswer
	errorValue error
	requests   int
}

func (decisionModel *answeringModel) Decide(context.Context, model.DecisionRequest) (model.DecisionResponse, error) {
	decisionModel.requests++
	return model.DecisionResponse{Answers: decisionModel.answers}, decisionModel.errorValue
}

func TestTheWorkStopsOnlyWhenTheModelSaysTheMessageAsksForIt(t *testing.T) {
	for _, testCase := range []struct {
		name       string
		model      answeringModel
		asksToStop bool
		isUnread   bool
	}{
		{name: "yes", model: answeringModel{answers: map[string]model.DecisionAnswer{QuestionName: {Noul: 0.9}}}, asksToStop: true},
		{name: "no", model: answeringModel{answers: map[string]model.DecisionAnswer{QuestionName: {Noul: 0.1}}}},
		{name: "no answer", model: answeringModel{}, isUnread: true},
		{name: "an endpoint that fails", model: answeringModel{errorValue: errors.New("decisions endpoint answered 502")}, isUnread: true},
	} {
		asksToStop, errorValue := NewDecisionModelReader(&testCase.model).AsksToStop(context.Background(), "보고서 작성", "그만해", nil)
		if asksToStop != testCase.asksToStop || (errorValue != nil) != testCase.isUnread {
			t.Errorf("%s: read as %v, %v", testCase.name, asksToStop, errorValue)
		}
	}
}

func TestAMessageWithNoWordsIsNotReadAtAll(t *testing.T) {
	decisionModel := &answeringModel{}
	if asksToStop, errorValue := NewDecisionModelReader(decisionModel).AsksToStop(context.Background(), "보고서 작성", " ", nil); asksToStop || errorValue != nil || decisionModel.requests != 0 {
		t.Fatalf("a message with only a file was read as %v after %d requests: %v", asksToStop, decisionModel.requests, errorValue)
	}
}
