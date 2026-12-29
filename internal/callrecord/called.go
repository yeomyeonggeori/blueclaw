package callrecord

import (
	"github.com/yeomyeonggeori/blueclaw/internal/capability"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func CalledAnExternalServer(events []agentcontract.TaskEvent) bool {
	for _, event := range events {
		if event.Name == task.TaskEventToolResultsForgotten {
			return true
		}
		toolName, isRequest := agentcontract.ToolTaskEventToolName(event.Name, agentcontract.ToolTaskEventRequestedSuffix)
		if isRequest && capability.IsExternalToolName(toolName) {
			return true
		}
	}
	return false
}
