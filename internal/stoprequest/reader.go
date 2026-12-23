package stoprequest

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

const QuestionName = "asksToStop"

const (
	instructions   = "The state holds the work an assistant is doing right now (work) and what the person who asked for it just wrote to the assistant (message). Does the message only tell the assistant to stop that work? Read what the person means, in any language and any script."
	stopMeaning    = "the person wants the assistant to drop the work it is doing and asks for nothing in its place: stop, cancel it, don't do it, never mind, no need any more, however briefly or informally, alone or with a reason, thanks or an apology. This holds whatever the work is, also when the work itself is to cancel, delete or send something"
	keepingMeaning = "anything else: a correction, an addition, a question, a remark or thanks; a request to do something else instead; dropping one part while the rest goes on; waiting for a moment and then going on; or a request to end something other than the assistant's own work, such as a meeting, a subscription or messages that keep coming, which is one more thing for it to do"
)

type Reader interface {
	AsksToStop(ctx context.Context, work string, message string, observe agentcontract.LLMCallObserver) (bool, error)
}

type DecisionModelReader struct {
	decisionModel model.DecisionModel
}

func NewDecisionModelReader(decisionModel model.DecisionModel) DecisionModelReader {
	return DecisionModelReader{decisionModel: decisionModel}
}

type readState struct {
	Work    string `json:"work"`
	Message string `json:"message"`
}

func (reader DecisionModelReader) AsksToStop(ctx context.Context, work string, message string, observe agentcontract.LLMCallObserver) (bool, error) {
	if strings.TrimSpace(message) == "" {
		return false, nil
	}
	if reader.decisionModel == nil {
		return false, errors.New("reading whether a message stops the work needs a decision model and none is configured")
	}
	request := readRequest(work, message)
	startedAt := time.Now()
	response, errorValue := reader.decisionModel.Decide(ctx, request)
	if observe != nil {
		observe(agentcontract.DecisionCallRecord(request, response, time.Since(startedAt), errorValue))
	}
	if errorValue != nil {
		return false, errorValue
	}
	answer, isAnswered := response.Answers[QuestionName]
	if !isAnswered {
		return false, errors.New("the decision model did not say whether the message stops the work")
	}
	return answer.IsYes(), nil
}

func readRequest(work string, message string) model.DecisionRequest {
	return model.DecisionRequest{
		State: readState{Work: strings.TrimSpace(work), Message: strings.TrimSpace(message)},
		Questions: map[string]model.DecisionQuestion{QuestionName: model.NoulQuestion{
			Instructions:     instructions,
			TrueDescription:  stopMeaning,
			FalseDescription: keepingMeaning,
		}.Question()},
	}
}
