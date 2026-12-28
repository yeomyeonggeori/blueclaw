package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/connectors"
	"github.com/yeomyeonggeori/blueclaw/internal/store/sealing"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

const (
	spokenWords    = "confidential quotation for the example company"
	testContentKey = "a content key only the tests use, long enough"
)

func sealedDatabase(t *testing.T, ctx context.Context) (Database, string) {
	t.Helper()
	unsealed, _ := isolatedIntegrationDatabase(t, ctx)
	database, errorValue := OpenProtectedDatabase(ctx, unsealed.ConnectionString, 4, Protection{ContentKey: contentKeyForTest(t, testContentKey)})
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	t.Cleanup(func() { database.Close() })
	return database, unsealed.ConnectionString
}

func TestNothingAPersonSaidCanBeReadInTheDatabase(t *testing.T) {
	ctx := context.Background()
	database, connectionString := sealedDatabase(t, ctx)
	spokenEverywhere(t, database)

	reader, errorValue := OpenDatabase(ctx, connectionString, 1)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	defer reader.Close()
	digest := sha256.Sum256([]byte(spokenWords))
	for _, trace := range []string{spokenWords, hex.EncodeToString([]byte(spokenWords)), hex.EncodeToString(digest[:])} {
		for _, table := range tablesWithRows(t, ctx, reader) {
			var count int
			if errorValue := reader.SQL.QueryRowContext(ctx, "SELECT count(*) FROM "+table+" AS kept WHERE position($1 IN kept::text) > 0", trace).Scan(&count); errorValue != nil {
				t.Fatal(errorValue)
			}
			if count > 0 {
				t.Errorf("%s keeps %q readable in %d rows", table, trace, count)
			}
		}
	}
}

func spokenEverywhere(t *testing.T, database Database) {
	t.Helper()
	now := time.Now().UTC()
	events := NewRawEventRepository(database)
	runs := NewTaskRunRepository(database)
	inbound := connectors.PlatformInboundEvent{Platform: "test", ConversationID: "room", MessageID: "message-1", ReplyTargetID: "room", Prompt: spokenWords}
	inbound.Context.Messages = []connectors.VisibleContextMessage{{Text: spokenWords}}
	inbound.Context.Sender.Name = "이샘플"
	run := task.TaskRun{TaskRunID: "run-1", CurrentAgentProfileName: "assistant", Status: task.TaskStatusRunning, Prompt: spokenWords, Result: spokenWords, FailureReason: spokenWords, CreatedAt: now, UpdatedAt: now}
	attempt := task.TaskAttempt{TaskAttemptID: "attempt-1", TaskRunID: "run-1", RunnerID: "runner", Status: task.TaskAttemptStatusRunning, StartedAt: now, FailureReason: spokenWords}
	schedule := task.Schedule{ScheduleID: "schedule-1", CreatorPersonID: "person-1", Name: spokenWords, Prompt: spokenWords, LastError: spokenWords, Kind: task.ScheduleKindOnce, RunAt: &now, NextRunAt: &now, Platform: "test", ConversationID: "room", ReplyTargetID: "room", TimeZone: "Asia/Seoul", CreatedAt: now, UpdatedAt: now,
		ApprovedCall: &task.ScheduleApprovedCall{ToolName: "message_send", ToolInput: json.RawMessage(`{"text":"` + spokenWords + `"}`)}}
	reply := connectors.OutboundReply{Message: spokenWords, TaskRunID: "run-1", ReplyKind: "success"}
	record := llmCallTestRecord(spokenWords)
	record.Input = json.RawMessage(`{"prompt":"` + spokenWords + strings.Repeat(" and more", 60) + `"}`)
	callEvent := llmCallTestEvent("run-1", "call-1")
	callEvent.Body = `{"kind":"chat","error":"` + spokenWords + `"}`

	_, personError := database.SQL.Exec(`INSERT INTO person (person_id, display_name, created_at, updated_at) VALUES ('person-1', '이샘플', now(), now())`)
	_, _, enqueueError := events.TryEnqueueConnectorEvent(inbound)
	unqueued := inbound
	unqueued.MessageID = "message-2"
	_, _, insertError := events.TryInsertConnectorEvent(unqueued)
	outboxID, replyError := events.EnqueueConnectorReply(inbound, connectors.ReplyTarget{ReplyTargetID: "room"}, reply)
	failOnError(t, personError, enqueueError, insertError, replyError,
		events.MarkConnectorEventFailed(connectors.QueuedConnectorEvent{Event: inbound}, errors.New(spokenWords), time.Time{}),
		events.MarkConnectorReplyFailed(connectors.QueuedConnectorReply{OutboxID: outboxID}, errors.New(spokenWords), time.Time{}),
		runs.StartTaskRunAttempt(run, attempt),
		NewTaskEventRepository(database).InsertTaskEvent(task.TaskEvent{TaskEventID: "event-1", TaskRunID: "run-1", Name: "tool.requested", Body: spokenWords, CreatedAt: now}),
		NewTaskEventRepository(database).InsertPartedTaskEvent(task.TaskEvent{TaskEventID: "event-2", TaskRunID: "run-1", Name: agentcontract.TaskEventTaskTurnInput, CreatedAt: now}, record.Input),
		NewTaskStepRepository(database).InsertTaskStep(task.TaskStep{TaskStepID: "step-1", TaskRunID: "run-1", Instruction: spokenWords, Output: spokenWords}),
		NewTaskArtifactRepository(database).InsertTaskArtifact(task.TaskArtifact{TaskArtifactID: "artifact-1", TaskRunID: "run-1", Name: spokenWords, Body: spokenWords}),
		NewLLMCallRepository(database).InsertLLMCall(callEvent, record),
		NewScheduleRepository(database).UpsertSchedule(schedule))
}

func failOnError(t *testing.T, errorValues ...error) {
	t.Helper()
	if errorValue := errors.Join(errorValues...); errorValue != nil {
		t.Fatal(errorValue)
	}
}

func tablesWithRows(t *testing.T, ctx context.Context, database Database) []string {
	t.Helper()
	return textColumn(t, ctx, database, `SELECT quote_ident(tablename) FROM pg_tables WHERE schemaname = current_schema() ORDER BY 1`)
}

func textColumn(t *testing.T, ctx context.Context, database Database, query string) []string {
	t.Helper()
	rows, errorValue := database.SQL.QueryContext(ctx, query)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	defer rows.Close()
	values := []string{}
	for rows.Next() {
		var value string
		if errorValue := rows.Scan(&value); errorValue != nil {
			t.Fatal(errorValue)
		}
		values = append(values, value)
	}
	failOnError(t, rows.Err())
	return values
}

func TestWhatWasSealedReadsBackWhole(t *testing.T) {
	ctx := context.Background()
	database, _ := sealedDatabase(t, ctx)
	spokenEverywhere(t, database)

	run, isFound, runError := NewTaskRunRepository(database).FindTaskRun("run-1")
	taskEvents, eventError := NewTaskEventRepository(database).ListTaskEvent("run-1")
	document, isParted, documentError := NewTaskEventRepository(database).FindPartedTaskEventDocument("event-2")
	exchange, hasExchange, exchangeError := NewLLMCallRepository(database).FindLLMCallExchange("call-1")
	diagnostics, diagnosticError := NewRawEventRepository(database).ListConnectorEventDiagnostics(ctx, connectors.EventDiagnosticFilter{MessageID: "message-1"})
	failOnError(t, runError, eventError, documentError, exchangeError, diagnosticError)
	if !isFound || run.Prompt != spokenWords || run.Result != spokenWords || run.FailureReason != spokenWords {
		t.Errorf("task run %+v", run)
	}
	if len(taskEvents) != 3 || !strings.Contains(taskEvents[len(taskEvents)-1].Body, spokenWords) && !strings.Contains(taskEvents[0].Body, spokenWords) {
		t.Errorf("task events %+v", taskEvents)
	}
	if !isParted || !strings.Contains(document, spokenWords) {
		t.Errorf("turn input %q", document)
	}
	if !hasExchange || !strings.Contains(exchange.Request, spokenWords) || !strings.Contains(exchange.Input, spokenWords) {
		t.Errorf("model exchange %+v", exchange)
	}
	if len(diagnostics) != 1 || diagnostics[0].PromptPreview != spokenWords || diagnostics[0].SenderName != "이샘플" || diagnostics[0].ConnectorError != spokenWords {
		t.Errorf("diagnostics %+v", diagnostics)
	}
}

func TestAnotherKeyOpensNothing(t *testing.T) {
	ctx := context.Background()
	database, connectionString := sealedDatabase(t, ctx)
	spokenEverywhere(t, database)
	stranger, errorValue := OpenProtectedDatabase(ctx, connectionString, 1, Protection{ContentKey: contentKeyForTest(t, strings.ToUpper(testContentKey))})
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	defer stranger.Close()
	if _, _, errorValue := NewTaskRunRepository(stranger).FindTaskRun("run-1"); !errors.Is(errorValue, sealing.ErrSealedWithAnotherKey) {
		t.Fatalf("reading with another key answered %v", errorValue)
	}
}

const readableColumnsPath = "testdata/columns-kept-readable.txt"

func TestEveryColumnThatCanHoldWordsIsSealedOrDeclaredReadable(t *testing.T) {
	ctx := context.Background()
	database, connectionString := sealedDatabase(t, ctx)
	spokenEverywhere(t, database)
	reader, errorValue := OpenDatabase(ctx, connectionString, 1)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	defer reader.Close()
	readable := []string{}
	for _, column := range textColumn(t, ctx, reader, `
SELECT table_name || '.' || column_name FROM information_schema.columns
WHERE table_schema = current_schema() AND (data_type IN ('text', 'jsonb', 'json', 'bytea', 'ARRAY') OR udt_name = 'citext')
ORDER BY 1`) {
		table, name, _ := strings.Cut(column, ".")
		var isSealed bool
		query := "SELECT coalesce(bool_or(kept." + name + "::text LIKE '%sealed.v1.%' OR position($1 IN kept." + name + "::text) > 0), false) FROM " + table + " kept"
		failOnError(t, reader.SQL.QueryRowContext(ctx, query, hex.EncodeToString([]byte("sealed.v1."))).Scan(&isSealed))
		if !isSealed {
			readable = append(readable, column)
		}
	}
	declared, errorValue := os.ReadFile(readableColumnsPath)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if found := strings.Join(readable, "\n") + "\n"; found != string(declared) {
		t.Fatalf("%s no longer lists the columns stored as they are. Seal a new column that holds what people say, or list it.\n%s", readableColumnsPath, found)
	}
}
