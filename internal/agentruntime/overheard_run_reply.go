package agentruntime

import (
	"github.com/yeomyeonggeori/blueclaw/internal/mcpserver"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const overheardRunChangedNothing = "overheard_duty_run_changed_nothing"

func (taskLauncher *TaskLauncher) withOverheardRunQuietWhenNothingChanged(request TaskLaunchRequest, toolSet *toolcontract.ToolSet, turnResult agentcontract.AgentTurnResult) agentcontract.AgentTurnResult {
	if !request.AmbientDuty.IsMatch || !endedWithoutFailing(turnResult.TaskRun.Status) {
		return turnResult
	}
	return quietWhenNothingChanged(toolSet, taskLauncher.taskRunService.ListTaskEvent(turnResult.TaskRun.TaskRunID), turnResult)
}

func endedWithoutFailing(status agentcontract.TaskStatus) bool {
	return status == agentcontract.TaskStatusCompleted || status == agentcontract.TaskStatusBlocked
}

func quietWhenNothingChanged(toolSet *toolcontract.ToolSet, events []agentcontract.TaskEvent, turnResult agentcontract.AgentTurnResult) agentcontract.AgentTurnResult {
	if hasChangedAnything(toolSet, events) {
		return turnResult
	}
	turnResult.ReplySuppressed = true
	turnResult.ReplySuppressionReason = overheardRunChangedNothing
	return turnResult
}

func hasChangedAnything(toolSet *toolcontract.ToolSet, events []agentcontract.TaskEvent) bool {
	for _, event := range events {
		toolName, isResult := agentcontract.ToolTaskEventToolName(event.Name, agentcontract.ToolTaskEventResultSuffix)
		if isResult && agentcontract.ToolCallRecordOf[agentcontract.ToolCallResult](event.Body).Succeeded() && changesEnvironment(toolSet, toolName) {
			return true
		}
	}
	return false
}

func changesEnvironment(toolSet *toolcontract.ToolSet, toolName string) bool {
	definition, isKnown := toolSet.ToolDefinition(toolName)
	if !isKnown {
		return true
	}
	return !mcpserver.LeavesEnvironmentUnchanged(toolcontract.ToolDefinitionSideEffectClass(definition))
}
