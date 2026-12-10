package app

import (
	"github.com/yeomyeonggeori/blueclaw/internal/agentruntime"
	"github.com/yeomyeonggeori/blueclaw/internal/config"
	"github.com/yeomyeonggeori/blueclaw/internal/harnessdriver"
	"github.com/yeomyeonggeori/blueclaw/internal/harnessselection"
	"github.com/yeomyeonggeori/blueclaw/internal/launchfailure"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
)

func rehearsalStageOf(runtimeConfiguration config.RuntimeConfiguration, harnessFactory harnessdriver.Factory, kernel agentKernel, services taskServices) func() agentruntime.RehearsalStage {
	if kernel.harnessName != harnessselection.BundledACPHarnessName || kernel.harness == nil {
		return nil
	}
	return func() agentruntime.RehearsalStage {
		taskRunService := task.NewTaskRunService(task.NewTaskEventService())
		stageServices := services
		stageServices.taskRunService = taskRunService
		stageServices.repositories.llmCall = nil
		harness, _ := startAgentHarness(runtimeConfiguration, harnessFactory, kernel, stageServices)
		return agentruntime.RehearsalStage{
			Harness:                harness,
			TaskRunService:         taskRunService,
			LaunchFailureCompleter: launchfailure.NewCompleter(taskRunService, kernel.taskTierLanguageModels.High),
		}
	}
}
