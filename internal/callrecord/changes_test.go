package callrecord

import (
	"encoding/json"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func eventsOf(ledger *ledgerFake) []agentcontract.TaskEvent {
	events := []agentcontract.TaskEvent{}
	for _, appended := range ledger.events {
		events = append(events, agentcontract.TaskEvent{Name: appended.name, Body: appended.body})
	}
	return events
}

func TestAChangeIsNewsOnlyUntilTheRequesterHearsFromTheRun(t *testing.T) {
	channelAdd := toolcontract.ToolDescriptor{Name: "channel_add", SideEffectClass: toolcontract.ToolSideEffectExternalWrite}
	for _, word := range []string{agentcontract.TaskEventAgentReplySent, agentcontract.TaskEventConfirmationRequested} {
		ledger := &ledgerFake{}
		Start(ledger, "run-1", channelAdd, json.RawMessage(`{}`)).Finish(toolcontract.ToolSuccess("첫 채널"), nil)
		if changes := SucceededChangesSinceLastWord(eventsOf(ledger)); changes != "channel_add succeeded: 첫 채널" {
			t.Fatalf("a run that has said nothing yet has everything left to tell, got %q", changes)
		}
		ledger.AppendTaskEvent("run-1", word, "{}")
		Start(ledger, "run-1", channelAdd, json.RawMessage(`{}`)).Finish(toolcontract.ToolSuccess("둘째 채널"), nil)
		if changes := SucceededChangesSinceLastWord(eventsOf(ledger)); changes != "channel_add succeeded: 둘째 채널" {
			t.Fatalf("after %s only what came later is news, got %q", word, changes)
		}
	}
}

func TestOnlyTheChangesARunCarriedOutAreNamed(t *testing.T) {
	ledger := &ledgerFake{}
	pluginAdd := toolcontract.ToolDescriptor{Name: "plugin_add", SideEffectClass: toolcontract.ToolSideEffectWorkspaceWrite}
	Start(ledger, "run-1", pluginAdd, json.RawMessage(`{}`)).Finish(toolcontract.ToolFailureResult(toolcontract.FailureUnknown, toolcontract.FailureCodes.InteractionRequired, "approval", "추가할까요?"), nil)
	Start(ledger, "run-1", pluginAdd, json.RawMessage(`{}`)).Finish(toolcontract.ToolSuccess("google-workspace 0.1.0"), nil)
	Start(ledger, "run-1", toolcontract.ToolDescriptor{Name: "secret_list", SideEffectClass: toolcontract.ToolSideEffectRead}, nil).Finish(toolcontract.ToolSuccess("없음"), nil)

	if changes := SucceededChanges(eventsOf(ledger)); changes != "plugin_add succeeded: google-workspace 0.1.0" {
		t.Fatalf("a call held for approval, and a read, are not changes; got %q", changes)
	}
}
