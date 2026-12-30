package scheduler

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/task"
)

func TestTaskRetentionSweeperSweepOnceRemovesCompletedAndKeepsRunning(t *testing.T) {
	taskEventService := task.NewTaskEventService()
	taskStepService := task.NewTaskStepService()
	taskArtifactService := task.NewTaskArtifactService()
	taskRunService := task.NewTaskRunService(taskEventService)

	completedRun := taskRunService.CreateTaskRun("person-1", "direct-1", "completed task")
	if _, errorValue := taskRunService.AdvanceTaskRun(completedRun.TaskRunID, "assistant"); errorValue != nil {
		t.Fatal(errorValue)
	}
	if _, errorValue := taskRunService.CompleteTaskRun(completedRun.TaskRunID, "done"); errorValue != nil {
		t.Fatal(errorValue)
	}

	runningRun := taskRunService.CreateTaskRun("person-1", "direct-2", "still running")
	if _, errorValue := taskRunService.AdvanceTaskRun(runningRun.TaskRunID, "assistant"); errorValue != nil {
		t.Fatal(errorValue)
	}

	sweeper := TaskRetentionSweeper{
		TaskRunService:      taskRunService,
		TaskEventService:    taskEventService,
		TaskStepService:     taskStepService,
		TaskArtifactService: taskArtifactService,
		RetentionDays:       0,
	}

	count := sweeper.SweepOnce(time.Now().Add(15 * 24 * time.Hour))

	if count != 1 {
		t.Fatalf("sweep count = %d, want 1", count)
	}
	if _, isFound := taskRunService.FindTaskRun(runningRun.TaskRunID); !isFound {
		t.Error("expected running run to survive sweep")
	}
	if _, isFound := taskRunService.FindTaskRun(completedRun.TaskRunID); isFound {
		t.Error("expected completed run to be removed by sweep")
	}
}

type endedRunForgetterFake struct {
	sweeps int
}

func (forgetter *endedRunForgetterFake) ForgetEndedRuns() (int64, error) {
	forgetter.sweeps++
	return 0, nil
}

func TestTaskRetentionSweeperForgetsTheRunsThatEndedSinceTheirToolWasDisconnected(t *testing.T) {
	forgetter := &endedRunForgetterFake{}
	sweeper := TaskRetentionSweeper{TaskRunService: task.NewTaskRunService(task.NewTaskEventService()), EndedRunForgetter: forgetter}

	sweeper.SweepOnce(time.Now())

	if forgetter.sweeps != 1 {
		t.Fatalf("one sweep asked %d times", forgetter.sweeps)
	}
}

type contentSweepFake struct {
	completedBefore time.Time
	expiredAt       time.Time
	callsBefore     time.Time
	order           []string
}

func (sweep *contentSweepFake) SummarizeRunsCompletedBefore(cutoff time.Time) (int, error) {
	sweep.completedBefore = cutoff
	sweep.order = append(sweep.order, "runs")
	return 0, errors.New("one run could not be read")
}

func (sweep *contentSweepFake) ForgetExpiredMessages(now time.Time) (int64, error) {
	sweep.expiredAt = now
	sweep.order = append(sweep.order, "messages")
	return 0, nil
}

func (sweep *contentSweepFake) PruneTasklessLLMCallsBefore(cutoff time.Time) (int64, error) {
	sweep.callsBefore = cutoff
	return 0, nil
}

func (sweep *contentSweepFake) DeleteUnreferencedLedgerParts() (int64, error) {
	sweep.order = append(sweep.order, "parts")
	return 0, nil
}

func TestTaskRetentionSweeperKeepsContentThreeDaysAndMessagesUntilTheyExpire(t *testing.T) {
	sweep := &contentSweepFake{}
	sweeper := TaskRetentionSweeper{
		TaskRunService:          task.NewTaskRunService(task.NewTaskEventService()),
		CompletedRunSummarizer:  sweep,
		ExpiredMessageForgetter: sweep,
		LLMCallPruner:           sweep,
	}
	now := time.Date(2026, time.December, 30, 3, 0, 0, 0, time.UTC)

	sweeper.SweepOnce(now)

	if !sweep.completedBefore.Equal(now.AddDate(0, 0, -3)) || !sweep.expiredAt.Equal(now) || !sweep.callsBefore.Equal(now.AddDate(0, 0, -14)) {
		t.Fatalf("the sweep asked for %+v", sweep)
	}
	if !slices.Equal(sweep.order, []string{"runs", "messages", "parts"}) {
		t.Fatalf("the parts are collected after what refers to them is gone, got %v", sweep.order)
	}
}
