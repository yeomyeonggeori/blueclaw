package approvalgate

import (
	"encoding/json"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/holdrecord"
)

type AwaitedCall struct {
	ToolName        string `json:"toolName"`
	SideEffectClass string `json:"sideEffectClass"`
}

func AwaitedCallOf(taskEvents []agentcontract.TaskEvent, hold holdrecord.Hold) AwaitedCall {
	return AwaitedCall{ToolName: hold.Call.ToolName, SideEffectClass: sideEffectClassOfHold(taskEvents, hold.ID)}
}

func sideEffectClassOfHold(taskEvents []agentcontract.TaskEvent, holdID string) string {
	for _, taskEvent := range taskEvents {
		if taskEvent.Name != agentcontract.TaskEventConfirmationRequested {
			continue
		}
		var requested struct {
			HoldID     string `json:"holdID"`
			ReasonCode string `json:"reasonCode"`
		}
		if json.Unmarshal([]byte(taskEvent.Body), &requested) == nil && requested.HoldID == holdID {
			return requested.ReasonCode
		}
	}
	return ""
}
