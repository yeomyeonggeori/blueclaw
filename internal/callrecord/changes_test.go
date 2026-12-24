package callrecord

import (
	"encoding/json"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func TestOnlyTheChangesARunCarriedOutAreNamed(t *testing.T) {
	ledger := &ledgerFake{}
	pluginAdd := toolcontract.ToolDescriptor{Name: "plugin_add", SideEffectClass: toolcontract.ToolSideEffectWorkspaceWrite}
	Start(ledger, "run-1", pluginAdd, json.RawMessage(`{}`)).Finish(toolcontract.ToolFailureResult(toolcontract.FailureUnknown, toolcontract.FailureCodes.InteractionRequired, "approval", "추가할까요?"), nil)
	Start(ledger, "run-1", pluginAdd, json.RawMessage(`{}`)).Finish(toolcontract.ToolSuccess("google-workspace 0.1.0"), nil)
	Start(ledger, "run-1", toolcontract.ToolDescriptor{Name: "secret_list", SideEffectClass: toolcontract.ToolSideEffectRead}, nil).Finish(toolcontract.ToolSuccess("없음"), nil)
	events := []agentcontract.TaskEvent{}
	for _, appended := range ledger.events {
		events = append(events, agentcontract.TaskEvent{Name: appended.name, Body: appended.body})
	}

	if changes := SucceededChanges(events); changes != "plugin_add succeeded: google-workspace 0.1.0" {
		t.Fatalf("a call held for approval, and a read, are not changes; got %q", changes)
	}
}
