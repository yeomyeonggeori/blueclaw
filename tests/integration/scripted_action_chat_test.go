//go:build !nobundledharness

package integration

import (
	"context"

	"github.com/yeomyeonggeori/bluecollar/loop/looptest"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

func (languageModel integrationLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return looptest.AnswerActionChat(ctx, languageModel, request)
}

func (languageModel staticScheduleLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return looptest.AnswerActionChat(ctx, languageModel, request)
}
