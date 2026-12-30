package task

import (
	"context"
	"log/slog"
	"slices"

	"github.com/yeomyeonggeori/blueclaw/internal/security"
)

type TaskTemporaryDirectoryReclaimer struct {
	cleaner security.TaskTemporaryDirectoryCleaner
	logger  *slog.Logger
}

func NewTaskTemporaryDirectoryReclaimer(workspaceRootPath string, actors security.WorkspaceActorFactory, logger *slog.Logger) TaskTemporaryDirectoryReclaimer {
	return TaskTemporaryDirectoryReclaimer{
		cleaner: security.TaskTemporaryDirectoryCleaner{WorkspaceRootPath: workspaceRootPath, Actors: actors},
		logger:  logger,
	}
}

func (reclaimer TaskTemporaryDirectoryReclaimer) Observe(taskRun TaskRun) {
	if !taskRunHasEnded(taskRun.Status) {
		return
	}
	errorValue := reclaimer.cleaner.RemoveTaskTemporaryDirectory(context.Background(), taskRun.RequesterPersonID, taskRun.TaskRunID)
	if errorValue == nil {
		return
	}
	reclaimer.activeLogger().Warn("task_temporary_directory.remove_failed",
		"taskRunID", taskRun.TaskRunID,
		"status", string(taskRun.Status),
		"error", errorValue)
}

func EndedStatuses() []string {
	return []string{string(TaskStatusCompleted), string(TaskStatusFailed), string(TaskStatusCancelled)}
}

func taskRunHasEnded(status TaskStatus) bool {
	return slices.Contains(EndedStatuses(), string(status))
}

func (reclaimer TaskTemporaryDirectoryReclaimer) activeLogger() *slog.Logger {
	if reclaimer.logger != nil {
		return reclaimer.logger
	}
	return slog.Default()
}
