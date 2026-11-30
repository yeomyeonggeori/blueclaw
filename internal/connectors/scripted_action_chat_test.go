//go:build !nobundledharness

package connectors

import (
	"context"

	"github.com/yeomyeonggeori/bluecollar/loop/looptest"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

func (languageModel testLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return looptest.AnswerActionChat(ctx, languageModel, request)
}

func (languageModel *blockingTestLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return looptest.AnswerActionChat(ctx, languageModel, request)
}

func (languageModel *recordingLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return looptest.AnswerActionChat(ctx, languageModel, request)
}

func (languageModel staticScopeLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return looptest.AnswerActionChat(ctx, languageModel, request)
}
