package scheduler

import (
	"context"
	"log/slog"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/task"
)

const defaultRetentionDays = 14
const completedRunContentDays = 3
const longestTasklessLLMCallRetentionDays = 14

type LLMCallPruner interface {
	PruneTasklessLLMCallsBefore(time.Time) (int64, error)
	DeleteUnreferencedLedgerParts() (int64, error)
}

type EndedRunForgetter interface {
	ForgetEndedRuns() (int64, error)
}

type CompletedRunSummarizer interface {
	SummarizeRunsCompletedBefore(time.Time) (int, error)
}

type ExpiredMessageForgetter interface {
	ForgetExpiredMessages(time.Time) (int64, error)
}

type TaskRetentionSweeper struct {
	TaskRunService               *task.TaskRunService
	TaskEventService             *task.TaskEventService
	TaskStepService              *task.TaskStepService
	TaskArtifactService          *task.TaskArtifactService
	EndedRunForgetter            EndedRunForgetter
	CompletedRunSummarizer       CompletedRunSummarizer
	ExpiredMessageForgetter      ExpiredMessageForgetter
	LLMCallPruner                LLMCallPruner
	Logger                       *slog.Logger
	RetentionDays                int
	TasklessLLMCallRetentionDays int
}

func (sweeper TaskRetentionSweeper) Start(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 60 * time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		sweeper.SweepOnce(time.Now())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (sweeper TaskRetentionSweeper) SweepOnce(now time.Time) int {
	retentionDays := sweeper.RetentionDays
	if retentionDays <= 0 {
		retentionDays = defaultRetentionDays
	}
	cutoff := now.AddDate(0, 0, -retentionDays)
	prunedIDs := sweeper.TaskRunService.PruneTerminalTaskRunsBefore(cutoff)
	for _, taskRunID := range prunedIDs {
		sweeper.TaskEventService.RemoveTaskRunEvents(taskRunID)
		sweeper.TaskStepService.RemoveTaskRunSteps(taskRunID)
		sweeper.TaskArtifactService.RemoveTaskRunArtifacts(taskRunID)
	}
	if len(prunedIDs) > 0 {
		sweeper.logger().Info("task_retention.swept", "count", len(prunedIDs))
	}
	sweeper.forgetEndedRuns()
	sweeper.summarizeCompletedRuns(now)
	sweeper.forgetExpiredMessages(now)
	sweeper.pruneLLMCalls(now)
	return len(prunedIDs)
}

func (sweeper TaskRetentionSweeper) forgetEndedRuns() {
	if sweeper.EndedRunForgetter == nil {
		return
	}
	forgottenEventCount, errorValue := sweeper.EndedRunForgetter.ForgetEndedRuns()
	if errorValue != nil {
		sweeper.logger().Warn("tool_result_forgetting.sweep_failed", "error", errorValue.Error())
		return
	}
	if forgottenEventCount > 0 {
		sweeper.logger().Info("tool_result_forgetting.swept", "events", forgottenEventCount)
	}
}

func (sweeper TaskRetentionSweeper) summarizeCompletedRuns(now time.Time) {
	if sweeper.CompletedRunSummarizer == nil {
		return
	}
	summarizedCount, errorValue := sweeper.CompletedRunSummarizer.SummarizeRunsCompletedBefore(now.AddDate(0, 0, -completedRunContentDays))
	if errorValue != nil {
		sweeper.logger().Warn("run_content.sweep_failed", "error", errorValue.Error())
	}
	if summarizedCount > 0 {
		sweeper.logger().Info("run_content.swept", "runs", summarizedCount)
	}
}

func (sweeper TaskRetentionSweeper) forgetExpiredMessages(now time.Time) {
	if sweeper.ExpiredMessageForgetter == nil {
		return
	}
	forgottenCount, errorValue := sweeper.ExpiredMessageForgetter.ForgetExpiredMessages(now)
	if errorValue != nil {
		sweeper.logger().Warn("received_message.sweep_failed", "error", errorValue.Error())
		return
	}
	if forgottenCount > 0 {
		sweeper.logger().Info("received_message.swept", "messages", forgottenCount)
	}
}

func (sweeper TaskRetentionSweeper) pruneLLMCalls(now time.Time) {
	if sweeper.LLMCallPruner == nil {
		return
	}
	cutoff := now.AddDate(0, 0, -TasklessLLMCallRetentionDays(sweeper.TasklessLLMCallRetentionDays))
	prunedCallCount, errorValue := sweeper.LLMCallPruner.PruneTasklessLLMCallsBefore(cutoff)
	if errorValue != nil {
		sweeper.logger().Warn("llm_call_retention.prune_failed", "error", errorValue.Error())
		return
	}
	deletedPartCount, errorValue := sweeper.LLMCallPruner.DeleteUnreferencedLedgerParts()
	if errorValue != nil {
		sweeper.logger().Warn("llm_call_retention.part_sweep_failed", "error", errorValue.Error())
		return
	}
	if prunedCallCount > 0 || deletedPartCount > 0 {
		sweeper.logger().Info("llm_call_retention.swept", "tasklessCalls", prunedCallCount, "exchangeParts", deletedPartCount)
	}
}

func TasklessLLMCallRetentionDays(configuredDays int) int {
	if configuredDays <= 0 || configuredDays > longestTasklessLLMCallRetentionDays {
		return longestTasklessLLMCallRetentionDays
	}
	return configuredDays
}

func (sweeper TaskRetentionSweeper) logger() *slog.Logger {
	if sweeper.Logger != nil {
		return sweeper.Logger
	}
	return slog.Default()
}
