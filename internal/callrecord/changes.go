package callrecord

import (
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const changeSummaryCharacterLimit = 300

func SucceededChanges(events []agentcontract.TaskEvent) string {
	changingToolNameByObservation := map[string]string{}
	lines := []string{}
	for _, event := range events {
		if toolName, isRequest := agentcontract.ToolTaskEventToolName(event.Name, agentcontract.ToolTaskEventRequestedSuffix); isRequest {
			requested := agentcontract.ToolCallRecordOf[agentcontract.ToolCallRequested](event.Body)
			if changesSomething(requested.SideEffectClass) {
				changingToolNameByObservation[requested.ObservationID] = toolName
			}
			continue
		}
		if _, isResult := agentcontract.ToolTaskEventToolName(event.Name, agentcontract.ToolTaskEventResultSuffix); !isResult {
			continue
		}
		result := agentcontract.ToolCallRecordOf[agentcontract.ToolCallResult](event.Body)
		if toolName := changingToolNameByObservation[result.ObservationID]; toolName != "" && result.Succeeded() {
			lines = append(lines, toolName+" succeeded: "+shortened(result.Summary, changeSummaryCharacterLimit))
		}
	}
	return strings.Join(lines, "\n")
}

func SucceededChangesSinceLastWord(events []agentcontract.TaskEvent) string {
	for index := len(events) - 1; index >= 0; index-- {
		if toldTheRequester(events[index].Name) {
			return SucceededChanges(events[index+1:])
		}
	}
	return SucceededChanges(events)
}

func toldTheRequester(eventName string) bool {
	return eventName == agentcontract.TaskEventAgentReplySent || eventName == agentcontract.TaskEventConfirmationRequested
}

func changesSomething(sideEffectClass string) bool {
	switch sideEffectClass {
	case "", toolcontract.ToolSideEffectNone, toolcontract.ToolSideEffectRead, toolcontract.ToolSideEffectComputation, toolcontract.ToolSideEffectApproval:
		return false
	}
	return true
}
