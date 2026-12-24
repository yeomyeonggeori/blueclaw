package callrecord

import (
	"github.com/yeomyeonggeori/blueclaw/internal/capability"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func CalledAnExternalServer(events []agentcontract.TaskEvent) bool {
	for _, event := range events {
		toolName, isRequest := agentcontract.ToolTaskEventToolName(event.Name, agentcontract.ToolTaskEventRequestedSuffix)
		if isRequest && capability.IsExternalToolName(toolName) {
			return true
		}
	}
	return false
}
