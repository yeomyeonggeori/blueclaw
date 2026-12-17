package app

import (
	"log/slog"
	"strings"

	"github.com/yeomyeonggeori/blueclaw/internal/agentruntime"
	"github.com/yeomyeonggeori/blueclaw/internal/config"
	"github.com/yeomyeonggeori/blueclaw/internal/learning"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

func newLearningCoordinator(runtimeConfiguration config.RuntimeConfiguration, store *learning.Store, languageModel model.LanguageModelProvider, logger *slog.Logger) (*learning.Coordinator, error) {
	if store == nil || strings.TrimSpace(runtimeConfiguration.Terminal.WorkspaceRootPath) == "" {
		return nil, nil
	}
	coordinator, errorValue := learning.NewCoordinator(
		runtimeConfiguration.Terminal.WorkspaceRootPath,
		store,
		learning.Reviewer{Model: languageModel},
		nil,
	)
	if coordinator != nil && logger != nil {
		coordinator.Report = func(reviewError error) {
			logger.Error("learning.review_failed", "error", reviewError.Error())
		}
	}
	return coordinator, errorValue
}

func useRehearsedLearning(coordinator *learning.Coordinator, taskLauncher *agentruntime.TaskLauncher, kernel agentKernel) *agentruntime.Rehearser {
	if coordinator == nil || kernel.rehearsalStage == nil {
		return nil
	}
	rehearser := agentruntime.NewRehearser(taskLauncher, kernel.rehearsalStage)
	coordinator.UseRehearsal(rehearser, learning.Judge{Model: kernel.taskTierLanguageModels.High})
	return rehearser
}

func learningTaskObserver(coordinator *learning.Coordinator, taskRunService *task.TaskRunService, isAnsweredByAnExternalServer func(toolName string) bool) func(agentruntime.TaskLaunchRequest) func(agentruntime.TaskLaunchResult, error) {
	if coordinator == nil || taskRunService == nil {
		return func(agentruntime.TaskLaunchRequest) func(agentruntime.TaskLaunchResult, error) {
			return func(agentruntime.TaskLaunchResult, error) {}
		}
	}
	return func(request agentruntime.TaskLaunchRequest) func(agentruntime.TaskLaunchResult, error) {
		if !coordinator.IsEnabled() {
			return func(agentruntime.TaskLaunchResult, error) {}
		}
		finishTask := coordinator.BeginTask()
		return func(result agentruntime.TaskLaunchResult, launchError error) {
			defer finishTask()
			events := taskRunService.ListTaskEvent(result.TurnResult.TaskRun.TaskRunID)
			experience, isComplete := agentruntime.LearningExperienceOf(request, result, events, launchError, isAnsweredByAnExternalServer)
			if !isComplete {
				return
			}
			if errorValue := coordinator.Observe(experience); errorValue != nil && coordinator.Report != nil {
				coordinator.Report(errorValue)
			}
		}
	}
}
