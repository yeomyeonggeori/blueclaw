package task

import (
	"errors"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func TestAnEndedRunLeavesNothingOfItsLedgerInMemory(t *testing.T) {
	taskRunService, taskEventService := newForgettingTaskRunService()
	taskRun := taskRunService.CreateTaskRun("person-1", "dm:channel-1", "render the deck")
	taskEventService.AppendTaskEvent(taskRun.TaskRunID, "tool.file_read.completed", "{}")

	if _, errorValue := taskRunService.CompleteTaskRun(taskRun.TaskRunID, "done"); errorValue != nil {
		t.Fatalf("complete: %v", errorValue)
	}

	if held := taskEventService.ListTaskEvent(taskRun.TaskRunID); len(held) != 0 {
		t.Fatalf("an ended run still holds %d events in memory", len(held))
	}
}

func TestARunWaitingOnAnAnswerKeepsItsLedgerInMemory(t *testing.T) {
	taskRunService, taskEventService := newForgettingTaskRunService()
	taskRun := taskRunService.CreateTaskRun("person-1", "dm:channel-1", "render the deck")
	taskEventService.AppendTaskEvent(taskRun.TaskRunID, "tool.file_read.completed", "{}")

	if _, errorValue := taskRunService.AdvanceTaskRun(taskRun.TaskRunID, "default"); errorValue != nil {
		t.Fatalf("advance: %v", errorValue)
	}
	if _, errorValue := taskRunService.PauseTaskRun(taskRun.TaskRunID, TaskStatusWaitingUserInput, "which deck"); errorValue != nil {
		t.Fatalf("pause: %v", errorValue)
	}

	if held := ledgerEventNamed(taskEventService.ListTaskEvent(taskRun.TaskRunID), "tool.file_read.completed"); !held {
		t.Fatal("a run still waiting on its requester lost its ledger from memory")
	}
}

func newForgettingTaskRunService() (*TaskRunService, *TaskEventService) {
	taskEventService := NewTaskEventService()
	taskEventService.UseRepository(unreadableLedger{})
	taskRunService := NewTaskRunService(taskEventService)
	taskRunService.RegisterTaskRunTransitionObserver(ForgetEndedTaskRunEvents(taskEventService))
	return taskRunService, taskEventService
}

func ledgerEventNamed(taskEvents []agentcontract.TaskEvent, name string) bool {
	for _, taskEvent := range taskEvents {
		if taskEvent.Name == name {
			return true
		}
	}
	return false
}

// unreadableLedger accepts every write and refuses every read, so what a list
// returns is the copy the event service keeps in memory.
type unreadableLedger struct{}

func (unreadableLedger) InsertTaskEvent(agentcontract.TaskEvent) error { return nil }

func (unreadableLedger) ListTaskEvent(string) ([]agentcontract.TaskEvent, error) {
	return nil, errors.New("the ledger cannot be read")
}

func (unreadableLedger) ListTaskEventByNameForTaskRuns([]string, string) ([]agentcontract.TaskEvent, error) {
	return nil, errors.New("the ledger cannot be read")
}
