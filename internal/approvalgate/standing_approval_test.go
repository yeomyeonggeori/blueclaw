//go:build !nobundledharness

package approvalgate

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	acp "github.com/coder/acp-go-sdk"

	"github.com/yeomyeonggeori/blueclaw/internal/mcpserver"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func scheduledRunGate(t *testing.T, grantedBy string) (*Gate, *task.TaskRunService, *recordingPoster, mcpserver.ApprovalRequest) {
	t.Helper()
	gate, taskRunService, taskRun, personAsker := gateWithPoster(t)
	if grantedBy != "" {
		GrantStandingApproval(taskRunService, taskRun.TaskRunID, ScheduleStandingApproval(grantedBy, "schedule-weekly"))
	}
	return gate, taskRunService, personAsker, approvalRequestFixture(taskRun.TaskRunID)
}

func ledgerOf(taskRunService *task.TaskRunService, taskRunID string) string {
	ledger := []string{}
	for _, event := range taskRunService.ListTaskEvent(taskRunID) {
		ledger = append(ledger, event.Name+"="+event.Body)
	}
	return strings.Join(ledger, "\n")
}

func TestAStandingApprovalAnswersTheQuestionsItsRunRaises(t *testing.T) {
	gate, taskRunService, personAsker, approvalRequest := scheduledRunGate(t, "person-1")

	outcome, errorValue := gate.AwaitApproval(context.Background(), approvalRequest)

	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if outcome.Decision != mcpserver.ApprovalDecisionApproved || outcome.HoldID == "" {
		t.Fatalf("a run of a schedule came back %+v, expected an approved hold", outcome)
	}
	if len(personAsker.questions) != 0 {
		t.Fatalf("the schedule's run asked a person %+v", personAsker.questions)
	}
	ledger := ledgerOf(taskRunService, approvalRequest.TaskRunID)
	if !strings.Contains(ledger, `"decision":"approve","source":"schedule"`) || strings.Contains(ledger, agentcontract.TaskEventConfirmationRequested) {
		t.Fatalf("the ledger does not say the schedule decided without a question:\n%s", ledger)
	}
}

func TestARunWithoutItsRequestersStandingApprovalStillAsksThem(t *testing.T) {
	for name, grantedBy := range map[string]string{
		"granted by someone else": "person-2",
		"granted by nobody":       "",
	} {
		t.Run(name, func(t *testing.T) {
			gate, _, personAsker, approvalRequest := scheduledRunGate(t, grantedBy)

			outcome, _ := gate.AwaitApproval(context.Background(), approvalRequest)

			if len(personAsker.questions) != 1 || outcome.Decision != mcpserver.ApprovalDecisionHeld {
				t.Fatalf("the run came back %+v without the requester being asked", outcome)
			}
		})
	}
}

func TestAScheduleSessionWithoutAGrantIsNoApproval(t *testing.T) {
	gate, _, personAsker, approvalRequest := scheduledRunGate(t, "")
	approvalRequest.ConversationID = task.ScheduleSessionID("schedule-weekly")

	outcome, _ := gate.AwaitApproval(context.Background(), approvalRequest)

	if len(personAsker.questions) != 1 || outcome.Decision != mcpserver.ApprovalDecisionHeld {
		t.Fatalf("a conversation named like a schedule answered the call %+v, so its name decided an approval", outcome)
	}
}

func TestAStandingApprovalAllowsTheHarnessOnceForItsRun(t *testing.T) {
	gate, _, _, approvalRequest := scheduledRunGate(t, "person-1")
	options := []acp.PermissionOption{
		{OptionId: "allow-always", Kind: acp.PermissionOptionKindAllowAlways},
		{OptionId: "allow-once", Kind: acp.PermissionOptionKindAllowOnce},
		{OptionId: "reject", Kind: acp.PermissionOptionKindRejectOnce},
	}

	outcome, isAnswered := gate.AskHarnessPermission(context.Background(), approvalRequest, HarnessPermissionQuestion{Text: "run the report script", Options: options})

	if !isAnswered || outcome.Selected == nil || outcome.Selected.OptionId != "allow-once" {
		t.Fatalf("the harness was answered %+v (%v), expected allow-once", outcome, isAnswered)
	}
}

func TestAScheduledRunPostingWhereItWasCreatedCarriesItsSchedulesApproval(t *testing.T) {
	gate, taskRunService, personAsker, approvalRequest := scheduledRunGate(t, "person-1")
	turnGate := gate.TurnGate(TurnContext{RequesterPersonID: "person-1", ConversationID: task.ScheduleSessionID("schedule-weekly")})
	messageSend := toolcontract.ToolDefinition{Name: "message_send", RequiresApproval: true, SideEffectClass: toolcontract.ToolSideEffectExternalSend}

	review, errorValue := turnGate.ReviewToolCall(
		toolcontract.WithTaskRunID(context.Background(), approvalRequest.TaskRunID),
		toolcontract.ToolInvocation{ToolName: "message_send", Input: json.RawMessage(`{"targetType":"currentThread","message":"오후 4시 30분 일정이 있습니다"}`)},
		messageSend,
	)

	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if !review.MayProceed || review.HoldID == "" {
		t.Fatalf("the run came back %+v; without a hold capabilityd refuses a scheduled run's send", review)
	}
	if len(personAsker.questions) != 0 {
		t.Fatalf("the schedule's run asked a person %+v", personAsker.questions)
	}
	if !strings.Contains(ledgerOf(taskRunService, approvalRequest.TaskRunID), `"source":"schedule"`) {
		t.Fatal("the ledger does not say the schedule approved the send")
	}
}
