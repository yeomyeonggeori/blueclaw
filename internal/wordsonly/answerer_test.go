package wordsonly

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

type scriptedModel struct {
	sorted      string
	sortError   error
	answer      model.ChatCompletionResponse
	sortedAbout []model.Message
	askedToSay  []model.ChatCompletionMessage
}

func (scripted *scriptedModel) GenerateStructuredResponse(_ context.Context, request model.StructuredResponseRequest) (model.StructuredResponse, error) {
	scripted.sortedAbout = request.Messages
	return model.StructuredResponse{Content: scripted.sorted}, scripted.sortError
}

func (scripted *scriptedModel) GenerateChatCompletion(_ context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	scripted.askedToSay = request.Messages
	return scripted.answer, nil
}

func answering(text string) model.ChatCompletionResponse {
	return model.ChatCompletionResponse{FinishReason: "stop", Message: model.ChatCompletionMessage{Role: "assistant", Content: text}}
}

func aMessage(prompt string) agentcontract.AgentTurnRequest {
	return agentcontract.AgentTurnRequest{Prompt: prompt, ExistingTaskRunID: "run-1", IsTaskRunOpenedForThisTurn: true}
}

func TestARequestThatOnlyTakesWordsIsAnswered(t *testing.T) {
	scripted := &scriptedModel{sorted: `{"wants":"번역문","where":"reply"}`, answer: answering("Thank you.")}

	outcome := NewAnswerer(scripted).Answer(context.Background(), aMessage("영어로: 감사합니다"))

	if outcome.Answer != "Thank you." || outcome.Error != "" {
		t.Fatalf("expected the translation, got %+v", outcome)
	}
}

func TestARequestThatTakesMoreThanWordsIsNeverPutToTheModelForAnAnswer(t *testing.T) {
	scripted := &scriptedModel{sorted: `{"wants":"메일 발송","where":"outside"}`, answer: answering("보냈습니다.")}

	outcome := NewAnswerer(scripted).Answer(context.Background(), aMessage("박예시님한테 메일 보내줘"))

	if outcome.Answer != "" || scripted.askedToSay != nil {
		t.Fatalf("a small model was asked to answer for work nobody did: %+v", outcome)
	}
}

func TestAnAnswerIsOnlyWrittenWhenTheSortingSaysSo(t *testing.T) {
	for name, scripted := range map[string]*scriptedModel{
		"the model is out of reach": {sortError: errors.New("503")},
		"the sorting is not JSON":   {sorted: "reply"},
		"the sorting names no side": {sorted: `{"wants":"인사"}`},
	} {
		scripted.answer = answering("보냈습니다.")
		if outcome := NewAnswerer(scripted).Answer(context.Background(), aMessage("안녕")); outcome.Answer != "" || scripted.askedToSay != nil {
			t.Errorf("%s: answered %+v", name, outcome)
		}
	}
}

func TestAnAnswerCutOffPartwayIsNotSent(t *testing.T) {
	scripted := &scriptedModel{sorted: `{"wants":"목차","where":"reply"}`, answer: answering("1. 서론")}
	scripted.answer.FinishReason = "length"

	if outcome := NewAnswerer(scripted).Answer(context.Background(), aMessage("목차 짜줘")); outcome.Answer != "" || outcome.Error == "" {
		t.Fatalf("half an answer was sent as a whole one: %+v", outcome)
	}
}

func TestTheModelSeesTheLatestTurnsOfThisExchangeAndNoMore(t *testing.T) {
	scripted := &scriptedModel{sorted: `{"wants":"영문","where":"reply"}`, answer: answering("Notice")}
	request := aMessage("영어로도 써줘")
	request.VisibleContext.MessagesContinueThisExchange = true
	request.VisibleContext.Messages = []agentcontract.VisibleContextMessage{
		{Speaker: "이샘플", Text: strings.Repeat("오래된 긴 글 ", 400)},
		{Speaker: "이샘플", Text: "안내문 써줘"},
		{Text: "1월 20일에 행사가 열립니다.", IsFromTheAgent: true},
	}

	NewAnswerer(scripted).Answer(context.Background(), request)

	roles := []string{}
	for _, message := range scripted.askedToSay {
		roles = append(roles, message.Role)
	}
	if strings.Join(roles, " ") != "system user assistant user" {
		t.Fatalf("the model was shown %v", roles)
	}
	if sortedAbout := scripted.sortedAbout[1].Content; !strings.Contains(sortedAbout, "1월 20일에 행사가 열립니다.") || strings.Contains(sortedAbout, "오래된 긴 글") {
		t.Fatalf("the sorting was shown %q", sortedAbout)
	}
}

func TestOnlyAFreshMessageOfWordsIsTaken(t *testing.T) {
	if !Takes(aMessage("안녕")) {
		t.Fatal("a new message was refused")
	}
	for name, change := range map[string]func(*agentcontract.AgentTurnRequest){
		"it carries on a run":        func(request *agentcontract.AgentTurnRequest) { request.IsTaskRunOpenedForThisTurn = false },
		"it resumes after a restart": func(request *agentcontract.AgentTurnRequest) { request.IsRuntimeRestartResume = true },
		"it carries on a goal":       func(request *agentcontract.AgentTurnRequest) { request.ActiveGoal.TaskRunID = "run-0" },
		"it answers a question":      func(request *agentcontract.AgentTurnRequest) { request.PendingInput.TaskRunID = "run-0" },
		"a schedule started it":      func(request *agentcontract.AgentTurnRequest) { request.ScheduledRun.ScheduleID = "schedule-1" },
		"it comes with a file": func(request *agentcontract.AgentTurnRequest) {
			request.VisibleContext.CurrentMaterials = []agentcontract.VisibleContextMaterial{{Filename: "receipt.png"}}
		},
		"it says nothing": func(request *agentcontract.AgentTurnRequest) { request.Prompt = " " },
	} {
		request := aMessage("확인해줘")
		change(&request)
		if Takes(request) {
			t.Errorf("taken although %s", name)
		}
	}
}
