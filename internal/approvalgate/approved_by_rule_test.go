//go:build !nobundledharness

package approvalgate

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func assertRedeemsOnce(t *testing.T, taskRunService *task.TaskRunService, taskRunID string, holdID string, toolName string, toolInput json.RawMessage) {
	t.Helper()
	if holdID == "" {
		t.Fatal("the gate let the call through without a hold, so capabilityd has no evidence of who approved it")
	}
	redemption := HeldCallRedemption{TaskRunID: taskRunID, HoldID: holdID, RequesterPersonID: "person-1", ToolName: toolName, ToolInput: toolInput}
	if errorValue := RedeemHeldCall(taskRunService, redemption); errorValue != nil {
		t.Fatalf("the hold the gate named does not redeem: %v", errorValue)
	}
	if errorValue := RedeemHeldCall(taskRunService, redemption); !errors.Is(errorValue, ErrHoldWasRedeemedAlready) {
		t.Fatalf("the hold redeemed twice: %v", errorValue)
	}
}

func TestASendIntoTheConversationBeingAnsweredCarriesAHoldTheConversationDecided(t *testing.T) {
	gate, taskRunService, taskRun := gateFixture(t)
	turnGate := gate.TurnGate(TurnContext{RequesterPersonID: "person-1", ConversationID: "conversation-1", ConversationType: "direct", ChannelID: "channel-2"})
	messageSend := toolcontract.ToolDefinition{Name: "message_send", RequiresApproval: true, SideEffectClass: toolcontract.ToolSideEffectExternalSend}
	input := json.RawMessage(`{"targetType":"currentThread","message":"안내"}`)

	review, errorValue := turnGate.ReviewToolCall(toolcontract.WithTaskRunID(context.Background(), taskRun.TaskRunID), toolcontract.ToolInvocation{ToolName: "message_send", Input: input}, messageSend)

	if errorValue != nil || !review.MayProceed {
		t.Fatalf("a reply into the conversation being answered is the requester's own ask, got %+v %v", review, errorValue)
	}
	if hasTaskEventNamed(taskRunService, taskRun.TaskRunID, agentcontract.TaskEventConfirmationRequested) {
		t.Fatalf("the reply asked the requester, got %+v", taskEventNames(taskRunService, taskRun.TaskRunID))
	}
	assertRedeemsOnce(t, taskRunService, taskRun.TaskRunID, review.HoldID, "message_send", input)
}
