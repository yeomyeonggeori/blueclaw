//go:build !nobundledharness

package agentruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/approvalgate"
	"github.com/yeomyeonggeori/blueclaw/internal/capability"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/holdrecord"
)

const (
	aPageNobodyHasHadYet = `{"provider":"connection","selectedBackend":"device","toolName":"connection_request","outcome":"denied","status":"denied","isError":true,"errorCode":"approval_required","failureStage":"authorization","result":{"errorCode":"approval_required","approvalTarget":{"inputField":"handoff","id":"handoff-2","handoffID":"handoff-2"}}}`
	aConnectionKept      = `{"provider":"connection","selectedBackend":"device","toolName":"connection_request","outcome":"succeeded","status":"ok","content":"connected","result":{"ended":"done"}}`
)

type pagesHandedOver struct {
	calls []capabilityCall
}

type capabilityCall struct {
	Input   json.RawMessage `json:"input"`
	Context struct {
		HoldID string `json:"holdID"`
	} `json:"context"`
}

func (pages *pagesHandedOver) Do(request *http.Request) (*http.Response, error) {
	var call capabilityCall
	if errorValue := json.NewDecoder(request.Body).Decode(&call); errorValue != nil {
		return nil, errorValue
	}
	pages.calls = append(pages.calls, call)
	answer := aPageNobodyHasHadYet
	if call.Context.HoldID != "" {
		answer = aConnectionKept
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewBufferString(answer))}, nil
}

func TestAnApprovedCallIsCarriedOutOnceAndUnderItsApproval(t *testing.T) {
	taskRunService := task.NewTaskRunService(task.NewTaskEventService())
	taskRun := taskRunService.CreateTaskRun("person-1", "conversation-1", "캘린더 연결해줘")
	hold := holdrecord.Open(taskRunService, taskRun.TaskRunID, agentcontract.HeldCall{
		ToolName:          "connection_request",
		ToolInput:         json.RawMessage(`{"serverHint":"calendar"}`),
		ApprovedToolInput: json.RawMessage(`{"serverHint":"calendar","handoff":"handoff-1"}`),
		HandoffID:         "handoff-1",
	}, nil)
	holdrecord.Decide(taskRunService, taskRun.TaskRunID, hold.ID, holdrecord.DecisionApprove, "browser_handoff")
	pages := &pagesHandedOver{}
	toolCatalogBuilder := NewToolCatalogBuilder()
	toolCatalogBuilder.UseTaskRunService(taskRunService)
	toolCatalogBuilder.UseTestCapabilityToolDescriptors(capability.Client{Endpoint: "http://capability.local", HTTPClient: pages}, []CapabilityToolDescriptor{{
		Name:           "connection_request",
		InputSchema:    json.RawMessage(`{"type":"object","properties":{"serverHint":{"type":"string"},"handoff":{"type":"string"}},"required":["serverHint"],"additionalProperties":false}`),
		ResultContract: &CapabilityToolResultContract{Schema: json.RawMessage(`{"type":"object","properties":{"ended":{"type":"string"}},"required":["ended"],"additionalProperties":false}`)},
	}})
	toolCatalogBuilder.UseAllowedToolNamesByProfile(nil, []string{"connection_request"})
	toolSet := toolCatalogBuilder.BuildToolSet(ToolCatalogRequest{
		ProfileName:  "default",
		ToolCallGate: approvalgate.New(taskRunService).TurnGate(approvalgate.TurnContext{RequesterPersonID: "person-1"}),
	})
	execution := &taskLaunchExecution{Launcher: &TaskLauncher{taskRunService: taskRunService}, Request: TaskLaunchRequest{ExistingTaskRunID: taskRun.TaskRunID}}

	carriedOut, errorValue := carryOutApprovedCallLaunchStep{ToolSet: toolSet}.Run(context.Background(), execution)

	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if len(pages.calls) != 1 || pages.calls[0].Context.HoldID != hold.ID || agentcontract.CanonicalToolInput(pages.calls[0].Input) != `{"handoff":"handoff-1","serverHint":"calendar"}` {
		t.Fatalf("the tool was called with %+v, expected one call for the page the requester finished", pages.calls)
	}
	if len(carriedOut) != 1 || carriedOut[0].Result.Failed() {
		t.Fatalf("carried out %+v", carriedOut)
	}
	if spent := holdrecord.Holds(taskRunService.ListTaskEvent(taskRun.TaskRunID))[0]; spent.State != holdrecord.StateSpent {
		t.Fatalf("the approval is %s after its call ran, expected it spent", spent.State)
	}
}
