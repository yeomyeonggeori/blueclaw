package adminapi

import (
	"encoding/json"

	"github.com/yeomyeonggeori/blueclaw/internal/approvalgate"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/holdrecord"
)

type heldCallView struct {
	HoldID          string          `json:"holdID"`
	ToolName        string          `json:"toolName"`
	SideEffectClass string          `json:"sideEffectClass"`
	Question        string          `json:"question"`
	Input           json.RawMessage `json:"input,omitempty"`
	OffersChoices   bool            `json:"offersChoices"`
}

type awaitedAnswer struct {
	isUndelivered bool
	heldCall      *heldCallView
}

func (taskMonitorHandler TaskMonitorHandler) awaitedAnswerOf(taskRun task.TaskRun) awaitedAnswer {
	if taskMonitorHandler.TaskEventService == nil || !taskRun.Status.IsAwaitingAnAnswer() {
		return awaitedAnswer{}
	}
	taskEvents := taskMonitorHandler.TaskEventService.ListTaskEvent(taskRun.TaskRunID)
	return awaitedAnswer{isUndelivered: taskRunHasUndeliveredQuestion(taskEvents), heldCall: heldCallOf(taskRun, taskEvents)}
}

func heldCallOf(taskRun task.TaskRun, taskEvents []task.TaskEvent) *heldCallView {
	if taskRun.Status != task.TaskStatusWaitingApproval {
		return nil
	}
	hold, isPending := holdrecord.LatestHold(holdrecord.Holds(taskEvents), holdrecord.StatePending)
	if !isPending {
		return nil
	}
	return &heldCallView{
		HoldID:          hold.ID,
		ToolName:        hold.Call.ToolName,
		SideEffectClass: approvalgate.AwaitedCallOf(taskEvents, hold).SideEffectClass,
		Question:        hold.Call.Confirmation,
		Input:           hold.Call.ApprovedInput(),
		OffersChoices:   len(hold.Choices) > 0,
	}
}
