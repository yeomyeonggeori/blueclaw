package app

import (
	"context"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

func TestLearningCallsAreLeftForLearningToRecordOnTheirTask(t *testing.T) {
	tasklessCalls, learningCalls := 0, 0
	languageModels := recordLanguageModels(agentcontract.TaskTierLanguageModels{High: namedLanguageModel{name: "high"}}, nil, func(agentcontract.LLMCallRecord) { tasklessCalls++ })
	learningModel := agentcontract.ObserveLanguageModel(languageModels.learning, func(agentcontract.LLMCallRecord) { learningCalls++ })

	if _, errorValue := learningModel.GenerateStructuredResponse(context.Background(), model.StructuredResponseRequest{}); errorValue != nil {
		t.Fatal(errorValue)
	}

	if learningCalls != 1 || tasklessCalls != 0 {
		t.Fatalf("learning recorded %d, taskless recorded %d", learningCalls, tasklessCalls)
	}
}
