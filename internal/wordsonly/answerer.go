package wordsonly

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

const (
	noticeSource           = "words_only"
	longestWait            = 90 * time.Second
	longestAnswerTokens    = 700
	longestSortingTokens   = 90
	earlierTurnsShown      = 6
	earlierCharactersShown = 2000
)

type LanguageModel interface {
	GenerateStructuredResponse(context.Context, model.StructuredResponseRequest) (model.StructuredResponse, error)
	GenerateChatCompletion(context.Context, model.ChatCompletionRequest) (model.ChatCompletionResponse, error)
}

type Answerer struct {
	languageModel LanguageModel
}

type Outcome struct {
	Wants  string `json:"wants,omitempty"`
	Where  string `json:"where,omitempty"`
	Answer string `json:"answer,omitempty"`
	Error  string `json:"error,omitempty"`
}

func NewAnswerer(languageModel LanguageModel) *Answerer {
	return &Answerer{languageModel: languageModel}
}

func Takes(request agentcontract.AgentTurnRequest) bool {
	continuesARun := strings.TrimSpace(request.ExistingTaskRunID) != "" && !request.IsTaskRunOpenedForThisTurn
	continuesAGoal := strings.TrimSpace(request.ActiveGoal.GoalID) != "" || strings.TrimSpace(request.ActiveGoal.TaskRunID) != ""
	answersAQuestion := strings.TrimSpace(request.PendingInput.TaskRunID) != ""
	return strings.TrimSpace(request.Prompt) != "" &&
		!request.IsRuntimeRestartResume && !continuesARun && !continuesAGoal && !answersAQuestion &&
		request.ScheduledRun.IsEmpty() &&
		len(request.VisibleContext.CurrentMaterials) == 0
}

func (answerer *Answerer) Answer(ctx context.Context, request agentcontract.AgentTurnRequest) Outcome {
	waiting, stopWaiting := context.WithTimeout(ctx, longestWait)
	defer stopWaiting()
	outcome, errorValue := answerer.sort(waiting, request)
	if errorValue != nil {
		return Outcome{Error: errorValue.Error()}
	}
	if outcome.Where != whereReply {
		return outcome
	}
	outcome.Answer, errorValue = answerer.write(waiting, request)
	if errorValue != nil {
		outcome.Error = errorValue.Error()
	}
	return outcome
}

func (answerer *Answerer) sort(ctx context.Context, request agentcontract.AgentTurnRequest) (Outcome, error) {
	response, errorValue := answerer.languageModel.GenerateStructuredResponse(ctx, model.StructuredResponseRequest{
		Messages: []model.Message{
			{Role: "system", Content: sortingInstruction(request.AgentIdentity.DisplayName())},
			{Role: "user", Content: conversationToSort(request)},
		},
		StructuredOutputSchema: model.StructuredOutputSchema{Name: "words_only_sorting", Document: sortingSchema, IsStrictlyEnforced: true},
		GenerationOptions:      generationOptions(longestSortingTokens),
	})
	if errorValue != nil {
		return Outcome{}, fmt.Errorf("sort the request: %w", errorValue)
	}
	outcome := Outcome{}
	if errorValue := json.Unmarshal([]byte(response.Content), &outcome); errorValue != nil {
		return Outcome{}, fmt.Errorf("read how the request was sorted: %w", errorValue)
	}
	return Outcome{Wants: outcome.Wants, Where: outcome.Where}, nil
}

func (answerer *Answerer) write(ctx context.Context, request agentcontract.AgentTurnRequest) (string, error) {
	messages := []model.ChatCompletionMessage{{Role: "system", Content: answeringInstruction(request.AgentIdentity.DisplayName())}}
	for _, turn := range earlierTurns(request) {
		messages = append(messages, model.ChatCompletionMessage{Role: roleOf(turn), Content: turn.Text})
	}
	messages = append(messages, model.ChatCompletionMessage{Role: "user", Content: request.Prompt})
	response, errorValue := answerer.languageModel.GenerateChatCompletion(ctx, model.ChatCompletionRequest{
		SchemaName:        "words_only_answer",
		Messages:          messages,
		GenerationOptions: generationOptions(longestAnswerTokens),
	})
	if errorValue != nil {
		return "", fmt.Errorf("write the answer: %w", errorValue)
	}
	if response.FinishReason == string(model.StructuredOutputDiagnosticFinishLength) {
		return "", errors.New("write the answer: it was cut off at the longest a reply may be")
	}
	return model.ChatCompletionText(response)
}

func generationOptions(longestTokens int) model.GenerationOptions {
	coldest := 0.0
	return model.GenerationOptions{Temperature: &coldest, MaxTokens: &longestTokens}
}

func earlierTurns(request agentcontract.AgentTurnRequest) []agentcontract.ExchangeTurn {
	turns := request.VisibleContext.ExchangeTurns()
	remaining := earlierCharactersShown
	first := len(turns)
	for first > 0 && len(turns)-first < earlierTurnsShown {
		remaining -= len([]rune(turns[first-1].Text))
		if remaining < 0 {
			break
		}
		first--
	}
	return turns[first:]
}

func roleOf(turn agentcontract.ExchangeTurn) string {
	if turn.IsFromTheAgent {
		return "assistant"
	}
	return "user"
}

func Notice(answer string, report agentcontract.FailureReport) agentcontract.FailureNotice {
	return agentcontract.FailureNotice{
		Message:           strings.TrimSpace(answer),
		Source:            noticeSource,
		Language:          strings.TrimSpace(report.ResponseLanguage),
		DiagnosticEventID: strings.TrimSpace(report.DiagnosticEventID),
		IsSendable:        true,
		Cause:             report.Cause,
	}
}

func IsAnswer(notice agentcontract.FailureNotice) bool {
	return notice.IsSendable && notice.Source == noticeSource
}
