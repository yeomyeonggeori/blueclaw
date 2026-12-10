package learning

import (
	"context"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

const (
	PurposeReview    = "learning.review"
	PurposeRehearsal = "learning.rehearsal"
	PurposeJudgment  = "learning.judgment"
)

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

func (ledger ModelCallLedger) on(ctx context.Context, taskID string, purpose string) context.Context {
	if ledger == nil {
		return ctx
	}
	return agentcontract.WithLLMCallObserver(ctx, func(record agentcontract.LLMCallRecord) {
		ledger.record(taskID, purpose, record)
	})
}
