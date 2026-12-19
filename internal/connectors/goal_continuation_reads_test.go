package connectors

import (
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/task"
)

func TestOnlyABlockedRunHasItsEventsReadToDecideWhetherItContinues(t *testing.T) {
	for _, status := range []task.TaskStatus{
		task.TaskStatusCompleted,
		task.TaskStatusFailed,
		task.TaskStatusCancelled,
		task.TaskStatusWaitingUserInput,
		task.TaskStatusWaitingApproval,
	} {
		reads := 0
		taskRunCanContinueGoal(task.TaskRun{Status: status}, func() []task.TaskEvent {
			reads++
			return nil
		})
		if reads != 0 {
			t.Fatalf("a %s run had its events read %d times to decide whether it continues", status, reads)
		}
	}
	reads := 0
	taskRunCanContinueGoal(task.TaskRun{Status: task.TaskStatusBlocked}, func() []task.TaskEvent {
		reads++
		return nil
	})
	if reads != 1 {
		t.Fatalf("a blocked run had its events read %d times, want once", reads)
	}
}
