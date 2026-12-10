//go:build !nobundledharness

package e2e

import (
	"github.com/yeomyeonggeori/blueclaw/internal/agentruntime"
	"github.com/yeomyeonggeori/blueclaw/internal/harnessdriver"
	"github.com/yeomyeonggeori/blueclaw/internal/launchfailure"
	"github.com/yeomyeonggeori/blueclaw/internal/learning"
	"github.com/yeomyeonggeori/blueclaw/internal/llm"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func virtualRehearsalStage(dependencies harnessdriver.Dependencies, failureLanguageModel llm.LanguageModelProvider) func() agentruntime.RehearsalStage {
	return func() agentruntime.RehearsalStage {
		stageRuns := task.NewTaskRunService(task.NewTaskEventService())
		stageDependencies := dependencies
		stageDependencies.TaskRunStore = stageRuns
		stageHarness, _ := virtualSessionAgentHarnessFactory(stageDependencies)
		return agentruntime.RehearsalStage{Harness: stageHarness, TaskRunService: stageRuns, LaunchFailureCompleter: launchfailure.NewCompleter(stageRuns, failureLanguageModel)}
	}
}

func (harness *VirtualSessionHarness) Rehearser() *agentruntime.Rehearser {
	return harness.rehearser
}

func (harness *VirtualSessionHarness) ObserveTasks(observer func(agentruntime.TaskLaunchRequest) func(agentruntime.TaskLaunchResult, error)) {
	harness.taskLauncher.UseTaskObserver(observer)
}

func (harness *VirtualSessionHarness) UseLearnedSkills(loader func(audience string) []learning.Skill) {
	harness.toolCatalogBuilder.UseLearnedSkillLoader(loader)
}

func (harness *VirtualSessionHarness) TaskEvents(taskRunID string) []agentcontract.TaskEvent {
	return harness.taskRunService.ListTaskEvent(taskRunID)
}

func (harness *VirtualSessionHarness) RecordedWriteCount() int {
	if harness.capabilityService == nil {
		return 0
	}
	harness.capabilityService.mutex.Lock()
	defer harness.capabilityService.mutex.Unlock()
	return len(harness.capabilityService.tasks) + len(harness.capabilityService.events) + len(harness.capabilityService.schedules)
}
