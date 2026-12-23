package approvalgate

import (
	"encoding/json"
	"strings"

	acp "github.com/coder/acp-go-sdk"

	"github.com/yeomyeonggeori/blueclaw/internal/mcpserver"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/taskstate"
)

const TaskEventApprovalStandingGranted = "approval.standing_granted"

type StandingApproval struct {
	GrantedBy string `json:"grantedBy"`
	Source    string `json:"source"`
	Reference string `json:"reference"`
}

func ScheduleStandingApproval(creatorPersonID string, scheduleID string) StandingApproval {
	return StandingApproval{GrantedBy: strings.TrimSpace(creatorPersonID), Source: scheduleApprovalSource, Reference: strings.TrimSpace(scheduleID)}
}

func GrantStandingApproval(taskRunStore taskstate.TaskRunStore, taskRunID string, standingApproval StandingApproval) {
	taskRunStore.AppendTaskEvent(taskRunID, TaskEventApprovalStandingGranted, marshalEventBody(standingApproval))
}

func (gate *Gate) standingApprovalFor(approvalRequest mcpserver.ApprovalRequest) (StandingApproval, bool) {
	taskRunID := strings.TrimSpace(approvalRequest.TaskRunID)
	if taskRunID == "" {
		return StandingApproval{}, false
	}
	standingApproval, isGranted := latestStandingApproval(gate.taskRunService.ListTaskEvent(taskRunID))
	return standingApproval, isGranted && standingApproval.GrantedBy == strings.TrimSpace(approvalRequest.RequesterPersonID)
}

func latestStandingApproval(taskEvents []agentcontract.TaskEvent) (StandingApproval, bool) {
	for index := len(taskEvents) - 1; index >= 0; index-- {
		if taskEvents[index].Name != TaskEventApprovalStandingGranted {
			continue
		}
		var standingApproval StandingApproval
		return standingApproval, json.Unmarshal([]byte(taskEvents[index].Body), &standingApproval) == nil && standingApproval.GrantedBy != ""
	}
	return StandingApproval{}, false
}

func (gate *Gate) harnessAllowedByStandingApproval(taskRunID string, standingApproval StandingApproval, heldCall agentcontract.HeldCall, options []acp.PermissionOption) (acp.RequestPermissionOutcome, bool) {
	allowOnce, isOffered := optionOfKind(options, acp.PermissionOptionKindAllowOnce)
	if !isOffered {
		return acp.RequestPermissionOutcome{}, false
	}
	gate.openDecidedHold(standingApproval.Source, taskRunID, heldCall)
	return acp.RequestPermissionOutcome{Selected: &acp.RequestPermissionOutcomeSelected{Outcome: "selected", OptionId: allowOnce.OptionId}}, true
}
