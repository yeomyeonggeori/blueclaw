package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/agentruntime"
	"github.com/yeomyeonggeori/blueclaw/internal/approvalgate"
	"github.com/yeomyeonggeori/blueclaw/internal/identity"
	"github.com/yeomyeonggeori/blueclaw/internal/policy"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

type ParkedQuestions interface {
	AnswerParkedQuestionAsOperator(ctx context.Context, taskRunID string, holdID string, signal agentcontract.ApprovalSignal) (approvalgate.AnswerSettlement, error)
}

type TaskApprovalHandler struct {
	ParkedQuestions ParkedQuestions
	TaskLauncher    *agentruntime.TaskLauncher
	TaskRunService  *task.TaskRunService
	IdentityService *identity.IdentityService
}

type taskApprovalRequest struct {
	TaskRunID     string `json:"taskRunID"`
	HoldID        string `json:"holdID"`
	Decision      string `json:"decision"`
	ApproverEmail string `json:"approverEmail"`
}

const resumedRunAnswerWait = 10 * time.Second

var errApproverIsNotTheRequester = errors.New("only the person who asked for this call may approve or reject it")

type taskApprovalResponse struct {
	TaskRunID string `json:"taskRunID"`
	Status    string `json:"status"`
}

func (handler TaskApprovalHandler) HandleApproveTaskRun(responseWriter http.ResponseWriter, request *http.Request) {
	if handler.TaskRunService == nil || handler.TaskLauncher == nil || handler.IdentityService == nil || handler.ParkedQuestions == nil {
		writeApprovalError(responseWriter, http.StatusServiceUnavailable, "task approval is not configured")
		return
	}
	var approvalRequest taskApprovalRequest
	if json.NewDecoder(request.Body).Decode(&approvalRequest) != nil {
		writeApprovalError(responseWriter, http.StatusBadRequest, "invalid task approval request")
		return
	}
	taskRun, approvalSignal, errorValue := handler.resolveApproval(approvalRequest)
	if errors.Is(errorValue, errApproverIsNotTheRequester) {
		writeApprovalError(responseWriter, http.StatusForbidden, errorValue.Error())
		return
	}
	if errorValue != nil {
		writeApprovalError(responseWriter, http.StatusBadRequest, errorValue.Error())
		return
	}
	settlement, errorValue := handler.ParkedQuestions.AnswerParkedQuestionAsOperator(request.Context(), taskRun.TaskRunID, strings.TrimSpace(approvalRequest.HoldID), approvalSignal)
	if errorValue != nil {
		writeApprovalError(responseWriter, http.StatusConflict, errorValue.Error())
		return
	}
	status, errorValue := handler.statusOnceResumed(taskRun, settlement)
	if errorValue != nil {
		writeApprovalError(responseWriter, http.StatusInternalServerError, errorValue.Error())
		return
	}
	writeApprovalResponse(responseWriter, taskApprovalResponse{TaskRunID: taskRun.TaskRunID, Status: string(status)})
}

type resumedRun struct {
	status     task.TaskStatus
	errorValue error
}

func (handler TaskApprovalHandler) statusOnceResumed(taskRun task.TaskRun, settlement approvalgate.AnswerSettlement) (task.TaskStatus, error) {
	resumed := make(chan resumedRun, 1)
	go func() { resumed <- handler.resume(taskRun, settlement) }()
	select {
	case outcome := <-resumed:
		return outcome.status, outcome.errorValue
	case <-time.After(resumedRunAnswerWait):
		current, _ := handler.TaskRunService.FindTaskRun(taskRun.TaskRunID)
		return current.Status, nil
	}
}

func (handler TaskApprovalHandler) resume(taskRun task.TaskRun, settlement approvalgate.AnswerSettlement) resumedRun {
	launchResult, errorValue := handler.TaskLauncher.Launch(context.Background(), agentruntime.TaskLaunchRequest{
		Source:                 agentruntime.TaskLaunchSourceAdmin,
		SourceReference:        "terminal:" + taskRun.TaskRunID,
		RequesterPersonID:      taskRun.RequesterPersonID,
		RequesterEmail:         handler.requesterEmail(taskRun.RequesterPersonID),
		IsRuntimeRestartResume: true,
		ExistingTaskRunID:      taskRun.TaskRunID,
		SettledCalls:           settlement.SettledCalls(),
		ConversationID:         taskRun.OriginConversationID,
		Prompt:                 taskRun.Prompt,
		PersonAccess:           handler.personAccess(taskRun.RequesterPersonID),
	})
	if errorValue != nil {
		slog.Error("approval.run_not_resumed", "taskRunID", taskRun.TaskRunID, "error", errorValue)
	}
	return resumedRun{status: launchResult.TurnResult.TaskRun.Status, errorValue: errorValue}
}

func (handler TaskApprovalHandler) resolveApproval(approvalRequest taskApprovalRequest) (task.TaskRun, agentcontract.ApprovalSignal, error) {
	taskRunID := strings.TrimSpace(approvalRequest.TaskRunID)
	if taskRunID == "" {
		return task.TaskRun{}, "", errors.New("taskRunID is required")
	}
	taskRun, isFound := handler.TaskRunService.FindTaskRun(taskRunID)
	if !isFound {
		return task.TaskRun{}, "", errors.New("task run not found")
	}
	if taskRun.Status != task.TaskStatusWaitingApproval {
		return task.TaskRun{}, "", errors.New("task run is not waiting for approval")
	}
	approvalSignal, errorValue := approvalSignalOf(approvalRequest.Decision)
	if errorValue != nil {
		return task.TaskRun{}, "", errorValue
	}
	if !handler.isTheRequester(approvalRequest.ApproverEmail, taskRun) {
		return task.TaskRun{}, "", errApproverIsNotTheRequester
	}
	return taskRun, approvalSignal, nil
}

func (handler TaskApprovalHandler) isTheRequester(approverEmail string, taskRun task.TaskRun) bool {
	approverPersonID, isKnown := handler.IdentityService.ResolvePersonIDByEmail(approverEmail)
	return isKnown && approverPersonID != "" && approverPersonID == taskRun.RequesterPersonID
}

func approvalSignalOf(decision string) (agentcontract.ApprovalSignal, error) {
	switch strings.TrimSpace(decision) {
	case "approve":
		return agentcontract.ApprovalSignalApprove, nil
	case "reject":
		return agentcontract.ApprovalSignalReject, nil
	default:
		return "", errors.New(`decision must be one of "approve", "reject"`)
	}
}

func (handler TaskApprovalHandler) personAccess(personID string) policy.PersonAccess {
	if handler.IdentityService == nil {
		return policy.PersonAccess{PersonID: personID}
	}
	return handler.IdentityService.ResolvePersonAccess(personID)
}

func (handler TaskApprovalHandler) requesterEmail(personID string) string {
	if handler.IdentityService == nil {
		return ""
	}
	return handler.IdentityService.ResolvePersonPrimaryEmail(personID)
}

func marshalApprovalEventBody(value any) string {
	document, errorValue := json.Marshal(value)
	if errorValue != nil {
		return ""
	}
	return string(document)
}

func writeApprovalError(responseWriter http.ResponseWriter, statusCode int, message string) {
	responseWriter.Header().Set("Content-Type", "application/json")
	responseWriter.WriteHeader(statusCode)
	_ = json.NewEncoder(responseWriter).Encode(map[string]string{"error": message})
}

func writeApprovalResponse(responseWriter http.ResponseWriter, response taskApprovalResponse) {
	responseWriter.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(responseWriter).Encode(response)
}
