package learning

import (
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

const (
	purposePrefix    = "learning."
	PurposeReview    = purposePrefix + "review"
	PurposeRehearsal = purposePrefix + "rehearsal"
	PurposeJudgment  = purposePrefix + "judgment"
)

func IsLearningPurpose(purpose string) bool {
	return strings.HasPrefix(purpose, purposePrefix)
}

type ModelCallLedger func(taskID string, record agentcontract.LLMCallRecord)

func (ledger ModelCallLedger) record(taskID string, purpose string, records ...agentcontract.LLMCallRecord) {
	if ledger == nil {
		return
	}
	for _, record := range records {
		record.Purpose = purpose
		ledger(taskID, record)
	}
}

func (ledger ModelCallLedger) recording(languageModel model.LanguageModelProvider, taskID string, purpose string) model.LanguageModelProvider {
	if ledger == nil {
		return languageModel
	}
	return agentcontract.ObserveLanguageModel(languageModel, func(record agentcontract.LLMCallRecord) {
		ledger.record(taskID, purpose, record)
	})
}
