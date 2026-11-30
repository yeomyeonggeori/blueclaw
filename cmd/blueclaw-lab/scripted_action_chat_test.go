//go:build !nobundledharness

package main

import (
	"context"

	"github.com/yeomyeonggeori/bluecollar/loop/looptest"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

func (languageModel virtualTierTestProvider) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return looptest.AnswerActionChat(ctx, languageModel, request)
}
