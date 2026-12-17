package memory_test

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/memory"
	"github.com/yeomyeonggeori/blueclaw/internal/memory/memorytest"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func TestWhatARunsToolAlreadyAnsweredIsNotRememberedForThePerson(t *testing.T) {
	stores := memorytest.OpenJudgingSame(t)

	remember(t, stores, "run-1", toolAnswered("observation-1", "The weekly review is on Monday at 10:00"))

	if count := memorytest.Count(t, stores, memory.PersonScope("person-1")); count != 0 {
		t.Fatalf("a person's memory took %d copies of what the calendar answered", count)
	}
}

func TestWhatAToolTheRecordDoesNotAnswerTaughtIsRemembered(t *testing.T) {
	stores := memorytest.OpenJudgingSame(t)

	remember(t, stores, "run-1", resultOf("web_search", map[string]any{"observationID": "observation-1", "summary": "The weekly review is on Monday at 10:00"}))

	if count := memorytest.Count(t, stores, memory.PersonScope("person-1")); count != 1 {
		t.Fatalf("a run that learned something from the web left %d memories, so a search would read as a copy of the record", count)
	}
}

func TestARowPastWhereTheSummaryWasCutIsStillKnown(t *testing.T) {
	stores := memorytest.OpenJudgingSame(t)

	remember(t, stores, "run-1", resultOf("calendar_event_list", map[string]any{
		"observationID": "observation-1",
		"summary":       "목록",
		"output": map[string]any{"data": map[string]any{"events": []any{
			map[string]any{"title": "출장"},
			map[string]any{"title": "The weekly review is on Monday at 10:00"},
		}}},
	}))

	if count := memorytest.Count(t, stores, memory.PersonScope("person-1")); count != 0 {
		t.Fatalf("a person's memory took %d copies of a row the calendar returned beyond its summary", count)
	}
}

func TestAFailedToolIsNotTakenAsAnAnswer(t *testing.T) {
	stores := memorytest.OpenJudgingSame(t)

	remember(t, stores, "run-1", toolFailed("observation-1", "The weekly review is on Monday at 10:00"))

	if count := memorytest.Count(t, stores, memory.PersonScope("person-1")); count != 1 {
		t.Fatalf("a run with only a failed tool left %d memories, so a failure would read as an answer", count)
	}
}

func TestARunAnExternalServerAnsweredIsNotRememberedOnItsOwn(t *testing.T) {
	stores := memorytest.OpenJudgingSame(t)
	taskRuns := &recordedRun{events: []agentcontract.TaskEvent{
		requestOf("gmail__search_threads"),
		resultOf("gmail__search_threads", map[string]any{"observationID": "observation-1", "summary": "The weekly review is on Monday at 10:00"}),
	}}

	memory.TaskRunTransitionObserver{Stores: stores, TaskRuns: taskRuns, IsAnsweredByAnExternalServer: answeredByAnExternalServer}.Observe(weeklyReviewRun("run-1"))

	waitFor(t, taskRuns, memory.ExtractionSkippedEventName)
	if count := memorytest.Count(t, stores, memory.PersonScope("person-1")); count != 0 {
		t.Fatalf("a run that read the person's mail left %d memories nobody asked to keep", count)
	}
}

func remember(t *testing.T, stores *memory.Stores, taskRunID string, events ...agentcontract.TaskEvent) {
	t.Helper()
	taskRuns := &recordedRun{events: events}
	memory.TaskRunTransitionObserver{Stores: stores, TaskRuns: taskRuns, IsAnsweredByTheRecord: answeredByTheRecord, IsAnsweredByAnExternalServer: answeredByAnExternalServer}.Observe(weeklyReviewRun(taskRunID))
	waitFor(t, taskRuns, "memory.extraction_completed")
}

func weeklyReviewRun(taskRunID string) agentcontract.TaskRun {
	return agentcontract.TaskRun{
		TaskRunID:         taskRunID,
		RequesterPersonID: "person-1",
		Prompt:            "When is the weekly review?",
		Result:            "The weekly review is on Monday at 10:00",
		Status:            agentcontract.TaskStatusCompleted,
	}
}

func waitFor(t *testing.T, taskRuns *recordedRun, eventName string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !taskRuns.has(eventName) {
		if failure := taskRuns.body("memory.extraction_failed"); failure != "" {
			t.Fatalf("remembering failed: %s", failure)
		}
		if completed := taskRuns.body("memory.extraction_completed"); completed != "" && eventName != "memory.extraction_completed" {
			t.Fatalf("the run was remembered: %s", completed)
		}
		if time.Now().After(deadline) {
			t.Fatalf("the run never recorded %s", eventName)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func answeredByTheRecord(toolName string) bool {
	return toolName == "calendar_event_list"
}

func answeredByAnExternalServer(toolName string) bool {
	return toolName == "gmail__search_threads"
}

func requestOf(toolName string) agentcontract.TaskEvent {
	return agentcontract.TaskEvent{Name: agentcontract.ToolTaskEventName(toolName, agentcontract.ToolTaskEventRequestedSuffix), Body: "{}"}
}

func toolAnswered(observationID string, summary string) agentcontract.TaskEvent {
	return toolResult(map[string]any{"observationID": observationID, "summary": summary})
}

func toolFailed(observationID string, summary string) agentcontract.TaskEvent {
	return toolResult(map[string]any{"observationID": observationID, "summary": summary, "failure": map[string]any{"kind": "unknown"}})
}

func toolResult(observation map[string]any) agentcontract.TaskEvent {
	return resultOf("calendar_event_list", observation)
}

func resultOf(toolName string, observation map[string]any) agentcontract.TaskEvent {
	body, _ := json.Marshal(observation)
	return agentcontract.TaskEvent{Name: agentcontract.ToolTaskEventName(toolName, agentcontract.ToolTaskEventResultSuffix), Body: string(body)}
}

type recordedRun struct {
	mutex  sync.Mutex
	events []agentcontract.TaskEvent
}

func (run *recordedRun) FindTaskRun(string) (agentcontract.TaskRun, bool) {
	return agentcontract.TaskRun{}, false
}

func (run *recordedRun) ListTaskEvent(string) []agentcontract.TaskEvent {
	run.mutex.Lock()
	defer run.mutex.Unlock()
	return append([]agentcontract.TaskEvent{}, run.events...)
}

func (run *recordedRun) AppendTaskEvent(_ string, name string, body string) {
	run.mutex.Lock()
	defer run.mutex.Unlock()
	run.events = append(run.events, agentcontract.TaskEvent{Name: name, Body: body})
}

func (run *recordedRun) has(name string) bool {
	for _, event := range run.ListTaskEvent("") {
		if event.Name == name {
			return true
		}
	}
	return false
}

func (run *recordedRun) body(name string) string {
	for _, event := range run.ListTaskEvent("") {
		if event.Name == name {
			return event.Body
		}
	}
	return ""
}
