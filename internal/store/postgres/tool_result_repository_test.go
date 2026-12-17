package postgres

import (
	"context"
	"encoding/json"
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
	personID := fixture.prefix + "-" + name
	if _, errorValue := fixture.database.SQL.ExecContext(context.Background(), `
INSERT INTO person (person_id, display_name, created_at, updated_at) VALUES ($1, $1, now(), now())`, personID); errorValue != nil {
		fixture.t.Fatal(errorValue)
	}
	return personID
}

func (fixture toolResultFixture) runOf(personID string, name string, toolName string) string {
	taskRunID := fixture.prefix + "-" + name
	if _, errorValue := fixture.database.SQL.ExecContext(context.Background(), `
INSERT INTO task_run (task_run_id, requester_person_id, current_agent_profile_name, status, prompt, created_at, updated_at)
VALUES ($1, $2, 'assistant', 'completed', 'summarize my unread mail', now(), now())`, taskRunID, personID); errorValue != nil {
		fixture.t.Fatal(errorValue)
	}
	events := NewTaskEventRepository(fixture.database)
	answer := "the answer " + name + " heard from " + toolName
	for _, event := range []task.TaskEvent{
		{TaskEventID: taskRunID + "-requested", Name: agentcontract.ToolTaskEventName(toolName, agentcontract.ToolTaskEventRequestedSuffix), Body: `{"input":{}}`},
		{TaskEventID: taskRunID + "-result", Name: agentcontract.ToolTaskEventName(toolName, agentcontract.ToolTaskEventResultSuffix), Body: `{"summary":"` + answer + `"}`},
		{TaskEventID: taskRunID + "-reply", Name: agentcontract.TaskEventAgentReplySent, Body: `{}`},
	} {
		event.TaskRunID, event.CreatedAt = taskRunID, time.Now()
		if errorValue := events.InsertTaskEvent(event); errorValue != nil {
			fixture.t.Fatal(errorValue)
		}
	}
	turnInput := task.TaskEvent{TaskEventID: taskRunID + "-turn-input", TaskRunID: taskRunID, Name: agentcontract.TaskEventTaskTurnInput, CreatedAt: time.Now()}
	if errorValue := events.InsertPartedTaskEvent(turnInput, json.RawMessage(`{"Prompt":"`+answer+`","HostInstruction":"`+strings.Repeat("Answer in Korean. ", 60)+`"}`)); errorValue != nil {
		fixture.t.Fatal(errorValue)
	}
	if errorValue := NewLLMCallRepository(fixture.database).InsertLLMCall(llmCallTestEvent(taskRunID, taskRunID+"-model-call"), llmCallTestRecord(answer)); errorValue != nil {
		fixture.t.Fatal(errorValue)
	}
	return taskRunID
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
	var count int
	if errorValue := fixture.database.SQL.QueryRowContext(context.Background(), `SELECT count(*) FROM ledger_part WHERE strpos(body, $1) > 0`, text).Scan(&count); errorValue != nil {
		fixture.t.Fatal(errorValue)
	}
	return count
}

func TestForgettingAServersResultsLeavesOtherPeopleAndOtherServersAlone(t *testing.T) {
	fixture := newToolResultFixture(t)
	person, colleague := fixture.person("person"), fixture.person("colleague")
	forgottenRun := fixture.runOf(person, "mail", "gmail__search_threads")
	otherServerRun := fixture.runOf(person, "calendar", "calendar__list_events")
	lookalikeServerRun := fixture.runOf(person, "lookalike", "gmailer__search_threads")
	colleagueRun := fixture.runOf(colleague, "colleague-mail", "gmail__search_threads")

	forgotten, errorValue := NewToolResultRepository(fixture.database).ForgetToolResults(context.Background(), person, "gmail__")

	if errorValue != nil || forgotten != (adminapi.ForgottenToolResults{TaskRuns: 1, ToolCalls: 1, ModelExchanges: 2}) {
		t.Fatalf("forgot %+v, error %v", forgotten, errorValue)
	}
	if names := fixture.eventNamesOf(forgottenRun); strings.Join(names, " ") != agentcontract.TaskEventAgentReplySent {
		t.Fatalf("the run that read the mail still holds %v", names)
	}
	if fixture.partsHolding("the answer mail heard") != 0 {
		t.Fatal("a stored part still holds what the mail server answered")
	}
	for _, keptRun := range []string{otherServerRun, lookalikeServerRun, colleagueRun} {
		if names := fixture.eventNamesOf(keptRun); len(names) != 5 {
			t.Fatalf("%s lost its record: %v", keptRun, names)
		}
		if fixture.partsHolding(strings.TrimPrefix(keptRun, fixture.prefix+"-")+" heard") == 0 {
			t.Fatalf("%s lost the parts of its model exchanges", keptRun)
		}
	}
}
