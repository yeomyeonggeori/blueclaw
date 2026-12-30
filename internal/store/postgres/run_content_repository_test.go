package postgres

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/connectors"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func tablesHoldingSpokenWords(t *testing.T, ctx context.Context, database Database) []string {
	t.Helper()
	holding := []string{}
	for _, table := range tablesWithRows(t, ctx, database) {
		var isHolding bool
		failOnError(t, database.SQL.QueryRowContext(ctx, "SELECT coalesce(bool_or(position($1 IN kept::text) > 0 OR position(encode($1::bytea, 'hex') IN kept::text) > 0), false) FROM "+table+" AS kept", spokenWords).Scan(&isHolding))
		if isHolding {
			holding = append(holding, table)
		}
	}
	return holding
}

func spokenLongAgo(t *testing.T, ctx context.Context, database Database, runStatus task.TaskStatus) {
	t.Helper()
	spokenEverywhere(t, database)
	_, runError := database.SQL.ExecContext(ctx, `UPDATE task_run SET status = $1, updated_at = now() - interval '4 days'`, string(runStatus))
	_, messageError := database.SQL.ExecContext(ctx, `UPDATE raw_event SET connector_status = 'succeeded', expires_at = now() - interval '1 hour'`)
	failOnError(t, runError, messageError)
}

func TestWhatACompletedRunReadIsGoneAfterThreeDays(t *testing.T) {
	ctx := context.Background()
	database, _ := isolatedIntegrationDatabase(t, ctx)
	spokenLongAgo(t, ctx, database, task.TaskStatusCompleted)
	repository := NewRunContentRepository(database)

	summarizedCount, errorValue := repository.SummarizeRunsCompletedBefore(time.Now().AddDate(0, 0, -3))
	_, partError := NewLLMCallRepository(database).DeleteUnreferencedLedgerParts()

	failOnError(t, errorValue, partError)
	if summarizedCount != 1 {
		t.Fatalf("summarized %d runs", summarizedCount)
	}
	for _, table := range tablesHoldingSpokenWords(t, ctx, database) {
		if slices.Contains([]string{"ledger_part", "llm_call", "task_artifact", "task_event", "task_step"}, table) {
			t.Errorf("%s still holds what the run read", table)
		}
	}
	if again, errorValue := repository.SummarizeRunsCompletedBefore(time.Now().AddDate(0, 0, -3)); errorValue != nil || again != 0 {
		t.Fatalf("a second pass summarized %d runs again, error %v", again, errorValue)
	}
}

func TestARunThatFailedOrJustEndedKeepsWhatItRead(t *testing.T) {
	ctx := context.Background()
	for name, run := range map[string]struct {
		status task.TaskStatus
		cutoff time.Time
	}{
		"failed":     {task.TaskStatusFailed, time.Now()},
		"cancelled":  {task.TaskStatusCancelled, time.Now()},
		"waiting":    {task.TaskStatusWaitingApproval, time.Now()},
		"just ended": {task.TaskStatusCompleted, time.Now().AddDate(0, 0, -5)},
	} {
		t.Run(name, func(t *testing.T) {
			database, _ := isolatedIntegrationDatabase(t, ctx)
			spokenLongAgo(t, ctx, database, run.status)
			summarizedCount, errorValue := NewRunContentRepository(database).SummarizeRunsCompletedBefore(run.cutoff)
			if errorValue != nil || summarizedCount != 0 {
				t.Fatalf("summarized %d runs, error %v", summarizedCount, errorValue)
			}
			if !slices.Contains(tablesHoldingSpokenWords(t, ctx, database), "task_event") {
				t.Fatal("the run lost what it read")
			}
		})
	}
}

func TestASealedRunIsSummarizedWithItsCostIntact(t *testing.T) {
	ctx := context.Background()
	database, _ := sealedDatabase(t, ctx)
	spokenLongAgo(t, ctx, database, task.TaskStatusCompleted)
	priced := llmCallTestEvent("run-1", "call-2")
	failOnError(t, NewLLMCallRepository(database).InsertLLMCall(priced, llmCallTestRecord(spokenWords)))

	_, errorValue := NewRunContentRepository(database).SummarizeRunsCompletedBefore(time.Now().AddDate(0, 0, -3))
	calls, listError := NewTaskEventRepository(database).ListTaskEventByNameForTaskRuns([]string{"run-1"}, agentcontract.TaskEventLLMCall)
	_, hasExchange, exchangeError := NewLLMCallRepository(database).FindLLMCallExchange("call-2")

	failOnError(t, errorValue, listError, exchangeError)
	if hasExchange || len(calls) != 2 || !slices.ContainsFunc(calls, func(call task.TaskEvent) bool {
		return call.TaskEventID == "call-2" && call.Body == `{"kind":"chat","latencyMs":0,"promptBytes":0,"contentBytes":0,"costUSD":0.01,"attachmentsDescribed":false}`
	}) {
		t.Fatalf("the model calls became %+v, exchange kept %v", calls, hasExchange)
	}
}

func TestAReceivedMessageIsForgottenOnceItExpires(t *testing.T) {
	ctx := context.Background()
	database, _ := isolatedIntegrationDatabase(t, ctx)
	spokenLongAgo(t, ctx, database, task.TaskStatusCompleted)
	messages := NewRawEventRepository(database)

	forgottenCount, errorValue := messages.ForgetExpiredMessages(time.Now())

	if errorValue != nil || forgottenCount != 2 {
		t.Fatalf("forgot %d messages, error %v", forgottenCount, errorValue)
	}
	for _, table := range tablesHoldingSpokenWords(t, ctx, database) {
		if table == "raw_event" || table == "connector_outbox" {
			t.Errorf("%s still holds the message", table)
		}
	}
	isDuplicate, _, enqueueError := messages.TryEnqueueConnectorEvent(connectors.PlatformInboundEvent{Platform: "test", ConversationID: "room", MessageID: "message-1", ReplyTargetID: "room", Prompt: spokenWords})
	if enqueueError != nil || !isDuplicate {
		t.Fatalf("a forgotten message delivered again counted as new: duplicate %v, error %v", isDuplicate, enqueueError)
	}
	if claimed, claimError := messages.ClaimPendingConnectorEvents(10, time.Minute); claimError != nil || len(claimed) != 0 {
		t.Fatalf("a forgotten message was handled again: %+v, error %v", claimed, claimError)
	}
}

func TestAMessageStillWaitingForItsAnswerOutlivesItsExpiry(t *testing.T) {
	ctx := context.Background()
	for name, waiting := range map[string]string{
		"message": `UPDATE raw_event SET connector_status = 'pending'`,
		"reply":   `UPDATE connector_outbox SET status = 'pending'`,
	} {
		t.Run(name, func(t *testing.T) {
			database, _ := isolatedIntegrationDatabase(t, ctx)
			spokenLongAgo(t, ctx, database, task.TaskStatusCompleted)
			_, waitingError := database.SQL.ExecContext(ctx, waiting)
			_, errorValue := NewRawEventRepository(database).ForgetExpiredMessages(time.Now())
			failOnError(t, errors.Join(waitingError, errorValue))
			if holding := tablesHoldingSpokenWords(t, ctx, database); !slices.Contains(holding, "raw_event") || !slices.Contains(holding, "connector_outbox") {
				t.Fatalf("only %v still hold the message", holding)
			}
		})
	}
}

func TestAReceivedMessageExpiresAfterTwoWeeks(t *testing.T) {
	ctx := context.Background()
	database, _ := isolatedIntegrationDatabase(t, ctx)
	spokenEverywhere(t, database)
	var outlivingCount int
	failOnError(t, database.SQL.QueryRowContext(ctx, `SELECT count(*) FROM raw_event WHERE expires_at > ingested_at + interval '14 days 1 minute' OR expires_at < ingested_at + interval '13 days'`).Scan(&outlivingCount))
	if outlivingCount != 0 {
		t.Fatalf("%d messages expire at another time", outlivingCount)
	}
}
