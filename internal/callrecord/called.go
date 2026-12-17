package callrecord

import "github.com/yeomyeonggeori/blueprotocol/agentcontract"

func CalledAny(events []agentcontract.TaskEvent, matches func(toolName string) bool) bool {
	if matches == nil {
		return false
	}
	for _, event := range events {
		toolName, isRequest := agentcontract.ToolTaskEventToolName(event.Name, agentcontract.ToolTaskEventRequestedSuffix)
		if isRequest && matches(toolName) {
			return true
		}
	}
	return false
}
