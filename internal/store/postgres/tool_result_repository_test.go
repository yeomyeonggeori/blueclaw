package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/adminapi"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

type toolResultFixture struct {
	t        *testing.T
	database Database
	prefix   string
}

func newToolResultFixture(t *testing.T) toolResultFixture {
	database := openLLMCallTestDatabase(t)
	fixture := toolResultFixture{t: t, database: database, prefix: "tool-result-" + time.Now().UTC().Format("20060102150405.000000000")}
	t.Cleanup(func() {
		database.SQL.ExecContext(context.Background(), `DELETE FROM task_run WHERE starts_with(task_run_id, $1)`, fixture.prefix)
		database.SQL.ExecContext(context.Background(), `DELETE FROM person WHERE starts_with(person_id, $1)`, fixture.prefix)
	})
	return fixture
}

func (fixture toolResultFixture) person(name string) string {
	return fixture.prefix + "-" + name
}

func answerHeardIn(runName string) string {
	return "the answer " + runName + " heard"
}

var eventsHoldingWhatAToolAnswered = []string{
	agentcontract.ToolTaskEventName("note_create", agentcontract.ToolTaskEventRequestedSuffix),
	agentcontract.TaskEventAgentContextSummary,
	agentcontract.TaskEventAgentToolResultsPruned,
	agentcontract.TaskEventApprovalHoldOpened,
	"agent.an_event_nobody_has_written_yet",
}

func (fixture toolResultFixture) runOf(personID string, name string, toolName string, status task.TaskStatus) string {
	taskRunID := fixture.prefix + "-" + name
	if _, errorValue := fixture.database.SQL.ExecContext(context.Background(), `
WITH requester AS (
	INSERT INTO person (person_id, display_name, created_at, updated_at) VALUES ($2, $2, now(), now())
	ON CONFLICT (person_id) DO NOTHING
)
INSERT INTO task_run (task_run_id, requester_person_id, current_agent_profile_name, status, prompt, created_at, updated_at)
VALUES ($1, $2, 'assistant', $3, 'summarize my unread mail', now(), now())`, taskRunID, personID, string(status)); errorValue != nil {
		fixture.t.Fatal(errorValue)
	}
	requested := agentcontract.ToolTaskEventName(toolName, agentcontract.ToolTaskEventRequestedSuffix)
	answered := agentcontract.ToolTaskEventName(toolName, agentcontract.ToolTaskEventResultSuffix)
	document := `{"summary":"` + answerHeardIn(name) + `"}`
	for _, name := range append(task.EventsAForgottenRunKeeps(), requested) {
		if name != task.TaskEventToolResultsForgotten {
			fixture.record(taskRunID, `{}`, name)
		}
	}
	fixture.record(taskRunID, document, append([]string{answered}, eventsHoldingWhatAToolAnswered...)...)
	fixture.recordOutsideTheEvents(taskRunID, answered, document)
	return taskRunID
}

func (fixture toolResultFixture) record(taskRunID string, body string, names ...string) {
	for _, name := range names {
		event := task.TaskEvent{TaskEventID: taskRunID + "-" + name, TaskRunID: taskRunID, Name: name, Body: body, CreatedAt: time.Now()}
		if errorValue := NewTaskEventRepository(fixture.database).InsertTaskEvent(event); errorValue != nil {
			fixture.t.Fatal(errorValue)
		}
	}
}

func (fixture toolResultFixture) recordOutsideTheEvents(taskRunID string, answeredEventName string, document string) {
	turnInput := task.TaskEvent{TaskEventID: taskRunID + "-turn-input", TaskRunID: taskRunID, Name: agentcontract.TaskEventTaskTurnInput, CreatedAt: time.Now()}
	artifact := task.TaskArtifact{TaskArtifactID: taskRunID + "-artifact", TaskRunID: taskRunID, Name: answeredEventName, Body: document}
	step := task.TaskStep{TaskStepID: taskRunID + "-step", TaskRunID: taskRunID, AssignedAgentProfileName: "assistant", Instruction: "read the mail", Status: task.TaskStatusCompleted, Output: document}
	for _, errorValue := range []error{
		NewTaskEventRepository(fixture.database).InsertPartedTaskEvent(turnInput, json.RawMessage(`{"Prompt":`+document+`,"HostInstruction":"`+strings.Repeat("Answer in Korean. ", 60)+`"}`)),
		NewLLMCallRepository(fixture.database).InsertLLMCall(llmCallTestEvent(taskRunID, taskRunID+"-model-call"), llmCallTestRecord(document)),
		NewTaskArtifactRepository(fixture.database).InsertTaskArtifact(artifact),
		NewTaskStepRepository(fixture.database).InsertTaskStep(step),
	} {
		if errorValue != nil {
			fixture.t.Fatal(errorValue)
		}
	}
}

func (fixture toolResultFixture) end(taskRunID string) {
	if _, errorValue := fixture.database.SQL.ExecContext(context.Background(), `UPDATE task_run SET status = 'completed' WHERE task_run_id = $1`, taskRunID); errorValue != nil {
		fixture.t.Fatal(errorValue)
	}
}

func (fixture toolResultFixture) tablesOfARun() []string {
	rows, errorValue := fixture.database.SQL.QueryContext(context.Background(), `
SELECT DISTINCT table_name FROM information_schema.columns
WHERE table_schema = current_schema() AND column_name = 'task_run_id' ORDER BY table_name`)
	if errorValue != nil {
		fixture.t.Fatal(errorValue)
	}
	defer rows.Close()
	tables := []string{}
	for rows.Next() {
		var table string
		if errorValue := rows.Scan(&table); errorValue != nil {
			fixture.t.Fatal(errorValue)
		}
		tables = append(tables, table)
	}
	return tables
}

func (fixture toolResultFixture) tablesHolding(taskRunID string, text string) []string {
	holding := []string{}
	for _, table := range fixture.tablesOfARun() {
		if strings.Contains(everythingIn(fixture.t, fixture.database, `SELECT * FROM `+table+` WHERE task_run_id = $1`, taskRunID), text) {
			holding = append(holding, table)
		}
	}
	return holding
}

func everythingIn(t *testing.T, database Database, query string, arguments ...any) string {
	t.Helper()
	rows, errorValue := database.SQL.QueryContext(context.Background(), query, arguments...)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	defer rows.Close()
	columns, errorValue := rows.Columns()
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	var everything strings.Builder
	for rows.Next() {
		values, targets := make([]sql.NullString, len(columns)), make([]any, len(columns))
		for index := range values {
			targets[index] = &values[index]
		}
		if errorValue := rows.Scan(targets...); errorValue != nil {
			t.Fatal(errorValue)
		}
		for _, value := range values {
			everything.WriteString(value.String + "\n")
		}
	}
	return everything.String()
}

func (fixture toolResultFixture) expectNoTraceOf(runName string) {
	fixture.t.Helper()
	taskRunID := fixture.prefix + "-" + runName
	if tables := fixture.tablesHolding(taskRunID, answerHeardIn(runName)); len(tables) > 0 {
		fixture.t.Fatalf("%v still hold what the server answered; the run keeps %v", tables, fixture.eventNamesOf(taskRunID))
	}
	if fixture.partsHolding(answerHeardIn(runName)) != 0 {
		fixture.t.Fatal("a stored part still holds what the server answered")
	}
	kept, expected := fixture.eventNamesOf(taskRunID), task.EventsAForgottenRunKeeps()
	slices.Sort(kept)
	slices.Sort(expected)
	if !slices.Equal(kept, expected) {
		fixture.t.Fatalf("the forgotten run keeps %v, want %v", kept, expected)
	}
}

func (fixture toolResultFixture) eventNamesOf(taskRunID string) []string {
	events, errorValue := NewTaskEventRepository(fixture.database).ListTaskEvent(taskRunID)
	if errorValue != nil {
		fixture.t.Fatal(errorValue)
	}
	names := []string{}
	for _, event := range events {
		names = append(names, event.Name)
	}
	return names
}

func (fixture toolResultFixture) partsHolding(text string) int {
	return partsHolding(fixture.t, fixture.database, text)
}

func TestForgettingAServersResultsLeavesOtherPeopleAndOtherServersAlone(t *testing.T) {
	fixture := newToolResultFixture(t)
	person, colleague := fixture.person("person"), fixture.person("colleague")
	fixture.runOf(person, "mail", "gmail__search_threads", task.TaskStatusCompleted)
	untouched := map[string]string{
		"calendar":       fixture.runOf(person, "calendar", "calendar__list_events", task.TaskStatusCompleted),
		"lookalike":      fixture.runOf(person, "lookalike", "gmailer__search_threads", task.TaskStatusCompleted),
		"colleague-mail": fixture.runOf(colleague, "colleague-mail", "gmail__search_threads", task.TaskStatusCompleted),
	}
	recorded := map[string][]string{}
	for name, taskRunID := range untouched {
		recorded[name] = append(fixture.eventNamesOf(taskRunID), fixture.tablesHolding(taskRunID, answerHeardIn(name))...)
	}

	forgotten, errorValue := NewToolResultRepository(fixture.database).ForgetToolResults(context.Background(), person, "gmail__")

	if errorValue != nil || forgotten != (adminapi.ForgottenToolResults{TaskRuns: 1, ToolCalls: 1, ModelExchanges: 2}) {
		t.Fatalf("forgot %+v, error %v", forgotten, errorValue)
	}
	fixture.expectNoTraceOf("mail")
	for name, taskRunID := range untouched {
		if kept := append(fixture.eventNamesOf(taskRunID), fixture.tablesHolding(taskRunID, answerHeardIn(name))...); !slices.Equal(kept, recorded[name]) {
			t.Fatalf("%s lost part of its record: %v became %v", name, recorded[name], kept)
		}
		if fixture.partsHolding(answerHeardIn(name)) == 0 {
			t.Fatalf("%s lost the parts of its model exchanges", name)
		}
	}
}

func TestARunUnderWayKeepsWhatItNeedsToGoOnAndIsForgottenOnceItEnds(t *testing.T) {
	fixture := newToolResultFixture(t)
	person := fixture.person("person")
	taskRunID := fixture.runOf(person, "waiting", "gmail__search_threads", task.TaskStatusWaitingApproval)
	repository := NewToolResultRepository(fixture.database)

	if _, errorValue := repository.ForgetToolResults(context.Background(), person, "gmail__"); errorValue != nil {
		t.Fatal(errorValue)
	}
	if _, errorValue := repository.ForgetEndedRuns(); errorValue != nil {
		t.Fatal(errorValue)
	}
	kept := fixture.eventNamesOf(taskRunID)
	for _, needed := range eventsHoldingWhatAToolAnswered {
		if !slices.Contains(kept, needed) {
			t.Fatalf("the run is waiting for an answer and lost %s; it keeps %v", needed, kept)
		}
	}
	for _, forgotten := range []string{agentcontract.ToolTaskEventName("gmail__search_threads", agentcontract.ToolTaskEventResultSuffix), agentcontract.TaskEventTaskTurnInput, agentcontract.TaskEventLLMCall} {
		if slices.Contains(kept, forgotten) {
			t.Fatalf("the run still holds %s", forgotten)
		}
	}
	if tables := fixture.tablesHolding(taskRunID, answerHeardIn("waiting")); slices.Contains(tables, "task_artifact") {
		t.Fatal("the full answer of the server is still stored beside the run")
	}

	fixture.end(taskRunID)
	if _, errorValue := repository.ForgetEndedRuns(); errorValue != nil {
		t.Fatal(errorValue)
	}
	if _, errorValue := NewLLMCallRepository(fixture.database).DeleteUnreferencedLedgerParts(); errorValue != nil {
		t.Fatal(errorValue)
	}
	fixture.expectNoTraceOf("waiting")
}

func TestEveryTableOfARunIsOneForgettingKnows(t *testing.T) {
	forgottenOrHoldingNoAnswer := []string{"live_reply_post", "llm_call", "task_artifact", "task_attempt", "task_event", "task_run", "task_step", "task_wait_token"}
	if tables := newToolResultFixture(t).tablesOfARun(); !slices.Equal(tables, forgottenOrHoldingNoAnswer) {
		t.Fatalf("a run is stored in %v, and forgetting was written for %v; say in ToolResultRepository what happens to the new one", tables, forgottenOrHoldingNoAnswer)
	}
}
